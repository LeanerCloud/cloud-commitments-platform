package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/api"
	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
)

// StartLambdaHandler starts the AWS Lambda handler.
func StartLambdaHandler(app *Application) {
	logging.Infof("Starting Lambda handler mode...")
	lambda.Start(func(ctx context.Context, rawEvent json.RawMessage) (any, error) {
		return app.HandleLambdaEvent(ctx, rawEvent)
	})
}

// HandleLambdaEvent processes any Lambda event type.
func (app *Application) HandleLambdaEvent(ctx context.Context, rawEvent json.RawMessage) (any, error) {
	eventType := detectLambdaEventType(rawEvent)
	logging.Infof("Received %s event (size: %d bytes)", eventType, len(rawEvent))

	// The migrate event must not touch ensureDB: its lazy path runs the
	// app-start migrations and the runner needs its own bounded connection.
	if eventType == "migrate" {
		return app.handleLambdaMigrateEvent(ctx, rawEvent)
	}

	// Ensure database connection is established (lazy initialization)
	// Safe to call on every request - mutex guards connection and allows retry on transient failures
	if err := app.ensureDB(ctx); err != nil {
		logging.Errorf("Failed to establish database connection: %v", err)
		return nil, fmt.Errorf("database connection failed: %w", err)
	}

	switch eventType {
	case "http":
		return app.handleLambdaHTTPEvent(ctx, rawEvent)
	case "scheduled":
		return app.handleLambdaScheduledEvent(ctx, rawEvent)
	default:
		// Return a distinct error instead of silently treating an unrecognized
		// payload as a scheduled event. Masking the event shape as "unknown
		// scheduled task action" makes the real cause hard to diagnose (04-N4).
		return nil, fmt.Errorf("unrecognized Lambda event shape (size %d bytes); not an HTTP/scheduled event", len(rawEvent))
	}
}

// detectLambdaEventType determines the type of Lambda event.
func detectLambdaEventType(rawEvent json.RawMessage) string {
	// Check for Lambda Function URL / API Gateway event
	var httpEvent struct {
		RequestContext struct {
			HTTP struct {
				Method string `json:"method"`
			} `json:"http"`
		} `json:"requestContext"`
		HTTPMethod string `json:"httpMethod"`
	}
	if err := json.Unmarshal(rawEvent, &httpEvent); err == nil {
		if httpEvent.RequestContext.HTTP.Method != "" || httpEvent.HTTPMethod != "" {
			return "http"
		}
	}

	// Check for EventBridge scheduled event
	var scheduledEvent struct {
		Source     string `json:"source"`
		DetailType string `json:"detail-type"`
		Action     string `json:"action"`
	}
	if err := json.Unmarshal(rawEvent, &scheduledEvent); err == nil {
		// Before the scheduled branch, which claims every non-empty action.
		// Not a security boundary: a static-input EventBridge target is
		// indistinguishable, and its authors can already invoke the function.
		if scheduledEvent.Action == "migrate" && scheduledEvent.Source != "aws.events" {
			return "migrate"
		}
		if scheduledEvent.Source == "aws.events" || scheduledEvent.Action != "" {
			return "scheduled"
		}
	}

	return "unknown"
}

// maxLambdaMigrateSeconds is the Lambda function timeout ceiling.
const maxLambdaMigrateSeconds = 900

// runDeployMigrationsFn is the migrate event's runner; tests replace it.
var runDeployMigrationsFn = RunDeployMigrations

type lambdaMigrateEvent struct {
	ForceVersion   *int `json:"force_version"`
	TimeoutSeconds *int `json:"timeout_seconds"`
}

// parseLambdaMigrateEvent validates the payload; unknown fields are ignored.
func parseLambdaMigrateEvent(ctx context.Context, rawEvent json.RawMessage) (MigrateOptions, error) {
	var ev lambdaMigrateEvent
	if err := json.Unmarshal(rawEvent, &ev); err != nil {
		return MigrateOptions{}, fmt.Errorf("invalid migrate event: %w", err)
	}
	opts := MigrateOptions{ForceVersion: ev.ForceVersion}
	if ev.ForceVersion != nil && *ev.ForceVersion < 0 {
		return MigrateOptions{}, fmt.Errorf("invalid migrate event: force_version must be >= 0, got %d", *ev.ForceVersion)
	}
	if ev.TimeoutSeconds == nil {
		return opts, nil
	}
	limit := int64(maxLambdaMigrateSeconds)
	if deadline, ok := ctx.Deadline(); ok {
		limit = min(limit, int64(time.Until(deadline)/time.Second))
	}
	if limit < 1 {
		return MigrateOptions{}, errors.New("invalid migrate event: too little invocation time remaining to set timeout_seconds")
	}
	if *ev.TimeoutSeconds <= 0 || int64(*ev.TimeoutSeconds) > limit {
		return MigrateOptions{}, fmt.Errorf("invalid migrate event: timeout_seconds must be in 1..%d, got %d", limit, *ev.TimeoutSeconds)
	}
	opts.Timeout = time.Duration(*ev.TimeoutSeconds) * time.Second
	return opts, nil
}

// handleLambdaMigrateEvent runs the deploy-time migrator on the app's own DB
// config. Errors are returned so Lambda reports a FunctionError.
func (app *Application) handleLambdaMigrateEvent(ctx context.Context, rawEvent json.RawMessage) (any, error) {
	opts, err := parseLambdaMigrateEvent(ctx, rawEvent)
	if err != nil {
		return nil, err
	}
	report, err := runDeployMigrationsFn(ctx, app.dbConfig, app.secretResolver, opts)
	if err != nil {
		return nil, fmt.Errorf("migrate failed: %w", err)
	}
	return map[string]any{"status": "ok", "from": report.From, "to": report.To}, nil
}

// handleLambdaHTTPEvent processes HTTP requests from Lambda Function URL.
// When STATIC_DIR is set, serves static files for non-API paths directly
// from the container filesystem, enabling Lambda Function URL to serve
// the full frontend without S3/CloudFront.
func (app *Application) handleLambdaHTTPEvent(ctx context.Context, rawEvent json.RawMessage) (*events.LambdaFunctionURLResponse, error) {
	var request events.LambdaFunctionURLRequest
	if err := json.Unmarshal(rawEvent, &request); err != nil {
		logging.Errorf("Failed to parse HTTP event: %v", err)
		headers := lambdaSecurityHeaders()
		headers["Content-Type"] = "application/json"
		return &events.LambdaFunctionURLResponse{
			StatusCode: 400,
			Body:       `{"error": "Invalid request format"}`,
			Headers:    headers,
		}, nil
	}

	// Lambda Function URL base64-encodes the request body whenever its
	// Content-Type isn't recognized as text (the inbound mirror of the
	// isTextContentType decision this file already makes for outbound
	// responses). Decode it here, once, before anything downstream (OIDC,
	// static files, the API router) reads request.Body -- otherwise handlers
	// that parse JSON or form-urlencoded bodies (e.g. resolveApprovalToken)
	// see a base64 blob instead of plaintext.
	if request.IsBase64Encoded {
		decoded, err := base64.StdEncoding.DecodeString(request.Body)
		if err != nil {
			logging.Errorf("Failed to base64-decode request body: %v", err)
			headers := lambdaSecurityHeaders()
			headers["Content-Type"] = "application/json"
			return &events.LambdaFunctionURLResponse{
				StatusCode: 400,
				Body:       `{"error": "Invalid request format"}`,
				Headers:    headers,
			}, nil
		}
		request.Body = string(decoded)
		request.IsBase64Encoded = false
	}

	request.RequestContext.HTTP.SourceIP = lambdaRequestSourceIP(&request, app.appConfig.TrustedProxyHops)

	// Intercept OIDC issuer endpoints (discovery + JWKS, served under
	// /oidc/) before both the static-file fallback and the main API
	// router. api.HandleOIDC does its own auth-less dispatch so the
	// issuer paths don't leak into the API router tables or the
	// security middleware.
	if resp, handled := app.API.HandleOIDC(ctx, &request); handled {
		return resp, nil
	}

	// Serve static files for non-API paths when STATIC_DIR is configured
	reqPath := request.RawPath
	if app.staticDir != "" && isStaticPath(reqPath) {
		return app.serveLambdaStatic(reqPath)
	}

	resp, err := app.API.HandleRequest(ctx, &request)
	if err == nil {
		compressLambdaResponse(&request, resp)
	}
	return resp, err
}

// lambdaSecurityHeaders returns the standard security headers for Lambda responses.
// These match the securityHeaders() middleware used in HTTP mode. The
// Content-Security-Policy is what actually enforces frame-ancestors 'none'
// against clickjacking — browsers ignore frame-ancestors in a <meta> tag,
// so relying on the frontend's meta CSP alone would leave Lambda deploys
// unprotected.
func lambdaSecurityHeaders() map[string]string {
	return map[string]string{
		"Strict-Transport-Security": api.HSTSHeaderValue,
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "strict-origin-when-cross-origin",
		"Permissions-Policy":        "camera=(), microphone=(), geolocation=()",
		"Content-Security-Policy":   htmlCSP,
	}
}

// serveLambdaStatic serves a static file as a Lambda Function URL response.
func (app *Application) serveLambdaStatic(urlPath string) (*events.LambdaFunctionURLResponse, error) {
	content, contentType, cacheControl, found := serveStaticForLambda(app.staticDir, urlPath)
	if !found {
		headers := lambdaSecurityHeaders()
		headers["Content-Type"] = "text/plain"
		return &events.LambdaFunctionURLResponse{
			StatusCode: 404,
			Body:       "Not Found",
			Headers:    headers,
		}, nil
	}

	headers := lambdaSecurityHeaders()
	headers["Content-Type"] = contentType
	headers["Cache-Control"] = cacheControl

	// Text-based content types can be sent as plain body
	if isTextContentType(contentType) {
		return &events.LambdaFunctionURLResponse{
			StatusCode:      200,
			Body:            string(content),
			IsBase64Encoded: false,
			Headers:         headers,
		}, nil
	}

	// Binary content must be base64-encoded
	return &events.LambdaFunctionURLResponse{
		StatusCode:      200,
		Body:            base64.StdEncoding.EncodeToString(content),
		IsBase64Encoded: true,
		Headers:         headers,
	}, nil
}

// isTextContentType returns true for content types that can be sent as plain text
// in Lambda Function URL responses (not base64-encoded).
func isTextContentType(ct string) bool {
	if strings.HasPrefix(ct, "text/") {
		return true
	}
	textTypes := []string{
		"application/json",
		"application/javascript",
		"application/xml",
		"image/svg+xml",
	}
	for _, t := range textTypes {
		if strings.HasPrefix(ct, t) {
			return true
		}
	}
	return false
}

// handleLambdaScheduledEvent processes scheduled/cron events.
func (app *Application) handleLambdaScheduledEvent(ctx context.Context, rawEvent json.RawMessage) (any, error) {
	taskType, params, err := ParseScheduledEvent(rawEvent)
	if err != nil {
		return nil, fmt.Errorf("failed to parse scheduled event: %w", err)
	}

	return app.HandleScheduledTask(ctx, taskType, params)
}

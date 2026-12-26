package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/email"
	"github.com/aws/aws-lambda-go/events"
)

// RegistrationRequest is the JSON body for POST /api/register.
type RegistrationRequest struct {
	Provider            string `json:"provider"`
	ExternalID          string `json:"external_id"`
	AccountName         string `json:"account_name"`
	ContactEmail        string `json:"contact_email"`
	Description         string `json:"description"`
	SourceProvider      string `json:"source_provider"`
	AWSRoleARN          string `json:"aws_role_arn"`
	AWSAuthMode         string `json:"aws_auth_mode"`
	AWSExternalID       string `json:"aws_external_id"`
	AzureSubscriptionID string `json:"azure_subscription_id"`
	AzureTenantID       string `json:"azure_tenant_id"`
	AzureClientID       string `json:"azure_client_id"`
	AzureAuthMode       string `json:"azure_auth_mode"`
	GCPProjectID        string `json:"gcp_project_id"`
	GCPClientEmail      string `json:"gcp_client_email"`
	GCPAuthMode         string `json:"gcp_auth_mode"`
	GCPWIFAudience      string `json:"gcp_wif_audience"`
	CredentialType      string `json:"credential_type"`
	CredentialPayload   string `json:"credential_payload"`
}

// RegistrationStatusResponse is the limited public response for GET /api/register/:token.
type RegistrationStatusResponse struct {
	Status          string `json:"status"`
	CreatedAt       string `json:"created_at"`
	RejectionReason string `json:"rejection_reason,omitempty"`
}

// RejectRequest is the JSON body for POST /api/registrations/:id/reject.
type RejectRequest struct {
	Reason string `json:"reason"`
}

// registrationFromRequest maps a validated RegistrationRequest to a pending
// config.AccountRegistration. The credential fields are not mapped here: they
// are encrypted and attached by submitRegistration.
func registrationFromRequest(req RegistrationRequest, token string) *config.AccountRegistration {
	return &config.AccountRegistration{
		ReferenceToken:      token,
		Status:              "pending",
		Provider:            req.Provider,
		ExternalID:          req.ExternalID,
		AccountName:         req.AccountName,
		ContactEmail:        req.ContactEmail,
		Description:         req.Description,
		SourceProvider:      req.SourceProvider,
		AWSRoleARN:          req.AWSRoleARN,
		AWSAuthMode:         req.AWSAuthMode,
		AWSExternalID:       req.AWSExternalID,
		AzureSubscriptionID: req.AzureSubscriptionID,
		AzureTenantID:       req.AzureTenantID,
		AzureClientID:       req.AzureClientID,
		AzureAuthMode:       req.AzureAuthMode,
		GCPProjectID:        req.GCPProjectID,
		GCPClientEmail:      req.GCPClientEmail,
		GCPAuthMode:         req.GCPAuthMode,
		GCPWIFAudience:      req.GCPWIFAudience,
	}
}

// submitRegistration handles POST /api/register.
func (h *Handler) submitRegistration(ctx context.Context, req *events.LambdaFunctionURLRequest) (any, error) {
	if err := h.checkRateLimit(ctx, req, "register"); err != nil {
		return nil, err
	}

	var body RegistrationRequest
	if err := json.Unmarshal([]byte(req.Body), &body); err != nil {
		return nil, NewClientError(400, "invalid request body")
	}

	if err := validateRegistrationRequest(&body); err != nil {
		return nil, err
	}

	token, err := generateReferenceToken()
	if err != nil {
		return nil, fmt.Errorf("registrations: generate token: %w", err)
	}

	reg := registrationFromRequest(body, token)

	encrypted, encErr := h.encryptRegistrationCredential(body.CredentialPayload)
	if encErr != nil {
		return nil, fmt.Errorf("registrations: encrypt credential: %w", encErr)
	}
	if encrypted != "" {
		// Without a credential store nothing is kept, so record no type either.
		reg.RegCredentialType = body.CredentialType
		reg.RegCredentialPayload = encrypted
	}

	if err := h.insertRegistration(ctx, reg); err != nil {
		return nil, err
	}

	// Notify admins (synchronous, errors logged but not propagated).
	if h.emailNotifier != nil {
		to, cc, approvers := h.resolveRegistrationRecipients(ctx)
		notifyCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if notifyErr := h.emailNotifier.SendRegistrationReceivedNotification(notifyCtx, email.RegistrationNotificationData{
			AccountName:    body.AccountName,
			Provider:       body.Provider,
			ExternalID:     body.ExternalID,
			ContactEmail:   body.ContactEmail,
			DashboardURL:   h.dashboardURL,
			RecipientEmail: to,
			CCEmails:       cc,
			AdminApprovers: approvers,
		}); notifyErr != nil {
			logging.Warnf("failed to send registration notification: %v", notifyErr)
		}
	}

	return map[string]string{
		"reference_token": reg.ReferenceToken,
		"status":          "pending",
	}, nil
}

// maxReferenceTokenAttempts bounds how often insertRegistration regenerates a
// colliding reference token before giving up.
const maxReferenceTokenAttempts = 3

// insertRegistration stores reg, mapping a duplicate pending registration to
// 409 and regenerating reg.ReferenceToken on a token collision. Any other
// store error is returned wrapped, so it surfaces as a generic 500.
func (h *Handler) insertRegistration(ctx context.Context, reg *config.AccountRegistration) error {
	for attempt := 1; ; attempt++ {
		err := h.config.CreateAccountRegistration(ctx, reg)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, config.ErrDuplicatePendingRegistration):
			return NewClientError(409, "a pending registration already exists for this account")
		case !errors.Is(err, config.ErrReferenceTokenCollision) || attempt >= maxReferenceTokenAttempts:
			return fmt.Errorf("registrations: %w", err)
		}
		token, tokErr := generateReferenceToken()
		if tokErr != nil {
			return fmt.Errorf("registrations: generate token: %w", tokErr)
		}
		reg.ReferenceToken = token
	}
}

// getRegistrationStatus handles GET /api/register/:token.
func (h *Handler) getRegistrationStatus(ctx context.Context, token string) (any, error) {
	reg, err := h.config.GetAccountRegistrationByToken(ctx, token)
	if err != nil {
		return nil, fmt.Errorf("registrations: %w", err)
	}
	if reg == nil {
		return nil, NewClientError(404, "registration not found")
	}

	return RegistrationStatusResponse{
		Status:          reg.Status,
		CreatedAt:       reg.CreatedAt.Format(time.RFC3339),
		RejectionReason: reg.RejectionReason,
	}, nil
}

// listRegistrations handles GET /api/registrations.
func (h *Handler) listRegistrations(ctx context.Context, req *events.LambdaFunctionURLRequest) (any, error) {
	filter := buildRegistrationFilter(req.QueryStringParameters)
	limit, offset, err := parseRegistrationsPage(req.QueryStringParameters)
	if err != nil {
		return nil, err
	}
	filter.Limit, filter.Offset = limit, offset

	regs, err := h.config.ListAccountRegistrations(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("registrations: %w", err)
	}
	if regs == nil {
		regs = []config.AccountRegistration{}
	}
	return regs, nil
}

// getRegistration handles GET /api/registrations/:id.
func (h *Handler) getRegistration(ctx context.Context, id string) (any, error) {
	if err := validateUUID(id); err != nil {
		return nil, err
	}

	reg, err := h.config.GetAccountRegistration(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("registrations: %w", err)
	}
	if reg == nil {
		return nil, NewClientError(404, "registration not found")
	}
	return reg, nil
}

// getPendingRegistration fetches a registration by ID and verifies it is pending.
func (h *Handler) getPendingRegistration(ctx context.Context, id string) (*config.AccountRegistration, error) {
	if err := validateUUID(id); err != nil {
		return nil, err
	}
	reg, err := h.config.GetAccountRegistration(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("registrations: %w", err)
	}
	if reg == nil {
		return nil, NewClientError(404, "registration not found")
	}
	if reg.Status != "pending" {
		return nil, NewClientError(409, fmt.Sprintf("registration is already %s", reg.Status))
	}
	return reg, nil
}

// setReviewMetadata populates reviewer info from the current admin session.
// reviewed_by is a UUID foreign key to users, so only a real user ID is
// stored. The admin API key session carries the non-UUID sentinel
// apiKeyAdminUserID; writing it would fail the UPDATE with SQLSTATE 22P02
// (issue #1234), so reviewed_by stays NULL and the log line below keeps
// the audit trail.
func (h *Handler) setReviewMetadata(ctx context.Context, reg *config.AccountRegistration, httpReq *events.LambdaFunctionURLRequest) {
	reviewedAt := time.Now()
	reg.ReviewedAt = &reviewedAt
	session, err := h.requireAdmin(ctx, httpReq)
	if err != nil {
		logging.Warnf("setReviewMetadata: could not resolve admin session, reviewer ID will be unset: %v", err)
	}
	if session == nil {
		return
	}
	reg.ReviewedBy = validUUIDPtrOrNil(&session.UserID)
	if reg.ReviewedBy == nil {
		logging.Infof("registration %s: %s by non-user principal %q; reviewed_by left NULL", reg.ID, reg.Status, session.UserID)
	}
}

// rejectRegistration handles POST /api/registrations/:id/reject.
func (h *Handler) rejectRegistration(ctx context.Context, httpReq *events.LambdaFunctionURLRequest, id string) (any, error) {
	reg, err := h.getPendingRegistration(ctx, id)
	if err != nil {
		return nil, err
	}

	var body RejectRequest
	if httpReq.Body != "" {
		if err := json.Unmarshal([]byte(httpReq.Body), &body); err != nil {
			return nil, NewClientError(400, "invalid request body")
		}
	}

	if utf8.RuneCountInString(body.Reason) > config.MaxRegistrationDescriptionLen {
		return nil, NewClientError(400, fmt.Sprintf("reason must be at most %d characters", config.MaxRegistrationDescriptionLen))
	}
	reg.Status = "rejected"
	reg.RejectionReason = body.Reason
	h.setReviewMetadata(ctx, reg, httpReq)
	// reviewed_by may be "admin-api-key" (not a UUID FK); validate before passing as actor.
	if err := h.config.TransitionRegistrationStatus(ctx, reg, "pending", validUUIDPtrOrNil(reg.ReviewedBy)); err != nil {
		if errors.Is(err, config.ErrRegistrationConflict) {
			return nil, NewClientError(409, "registration was already processed by another request")
		}
		return nil, fmt.Errorf("registrations: transition: %w", err)
	}

	h.notifyRegistrant(reg, email.RegistrationDecisionData{
		AccountName: reg.AccountName, Provider: reg.Provider,
		ExternalID: reg.ExternalID, Decision: "rejected",
		RejectionReason: body.Reason,
	})

	// Return a filtered view — don't expose reference_token to admin.
	return map[string]any{
		"id":               reg.ID,
		"status":           reg.Status,
		"provider":         reg.Provider,
		"external_id":      reg.ExternalID,
		"account_name":     reg.AccountName,
		"rejection_reason": reg.RejectionReason,
	}, nil
}

// deleteRegistration handles DELETE /api/registrations/:id.
func (h *Handler) deleteRegistration(ctx context.Context, id string) (any, error) {
	if err := validateUUID(id); err != nil {
		return nil, err
	}
	reg, err := h.config.GetAccountRegistration(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("registrations: %w", err)
	}
	if reg == nil {
		return nil, NewClientError(404, "registration not found")
	}
	if err := h.config.DeleteAccountRegistration(ctx, id); err != nil {
		return nil, fmt.Errorf("registrations: delete: %w", err)
	}
	return map[string]string{"status": "deleted"}, nil
}

// maxAccountNameLen caps the persisted/displayed account name length as a
// defense-in-depth measure against abuse of the unauthenticated registration
// endpoint (#544 / #401).
const maxAccountNameLen = 255 // account_registrations.account_name is VARCHAR(255)

// validateRegistrationRequest checks required fields for a registration
// submission, and the optional credential with parseRegistrationCredential,
// replacing credential_payload in place with the checked encoding. It also
// normalizes account_name in place: CR/LF characters are
// stripped (defense-in-depth against email header injection at the data
// source, complementing sanitizeHeader on the email subject path) and the
// result is length-capped.
func validateRegistrationRequest(req *RegistrationRequest) error {
	req.AccountName = strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(req.AccountName))
	if r := []rune(req.AccountName); len(r) > maxAccountNameLen {
		req.AccountName = string(r[:maxAccountNameLen])
	}
	if !validAccountProviders[req.Provider] {
		return NewClientError(400, "provider must be one of: aws, azure, gcp")
	}
	if err := validateRegistrationFieldLengths(req); err != nil {
		return err
	}
	if req.ExternalID == "" {
		return NewClientError(400, "external_id is required")
	}
	if req.AccountName == "" {
		return NewClientError(400, "account_name is required")
	}
	// Approval re-validates through validateCloudAccountRequest, which rejects
	// control characters; reject the rest here so a submission that could
	// never be approved fails at submit time instead (#970).
	if err := validateNoControlChars(
		namedField{"account_name", req.AccountName}, namedField{"external_id", req.ExternalID},
	); err != nil {
		return err
	}
	if req.ContactEmail == "" {
		return NewClientError(400, "contact_email is required")
	}
	contactEmail, err := registrationContactEmail(req.ContactEmail)
	if err != nil {
		return err
	}
	req.ContactEmail = contactEmail
	credential, err := parseRegistrationCredential(req.Provider, req.CredentialType, req.CredentialPayload)
	if err != nil {
		return err
	}
	req.CredentialPayload = string(credential)
	return nil
}

func buildRegistrationFilter(params map[string]string) config.AccountRegistrationFilter {
	var filter config.AccountRegistrationFilter
	if s, ok := params["status"]; ok && s != "" {
		filter.Status = &s
	}
	if p, ok := params["provider"]; ok && p != "" {
		filter.Provider = &p
	}
	if s, ok := params["search"]; ok {
		filter.Search = s
	}
	return filter
}

func generateReferenceToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

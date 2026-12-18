package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/insurance"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/aws/aws-lambda-go/events"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
)

// insuranceComparisonTimeout bounds secret resolution, Comparison(), and Plan()
// together so sequential vendor calls share one 20s deadline. A var so tests
// can shorten it.
var insuranceComparisonTimeout = 20 * time.Second

// insuranceTimeoutMessage is the 504 text for a request whose deadline ended.
const insuranceTimeoutMessage = "Archera comparison timed out"

// maxComparisonResponseBytes bounds the JSON returned to the browser. A larger
// comparison fails loudly rather than dropping rows.
const maxComparisonResponseBytes = 5 << 20

const (
	maxComparisonLineItemIDs    = 200
	maxComparisonContractTerms  = 74
	maxComparisonPaymentOptions = 3
)

var validArcheraContractTerms = func() map[string]struct{} {
	terms := insurance.ContractTerms()
	m := make(map[string]struct{}, len(terms))
	for _, t := range terms {
		m[t] = struct{}{}
	}
	return m
}()

// getInsuranceComparison runs the explicit, read-only Archera comparison for
// the configured plan. Same gate as the status route. Only mapped, fixed-text
// errors leave this function; vendor text and the key never reach the response
// or the log.
//
// Both Comparison() and Plan() are fetched and fail loud under the same error
// contract so is_calculating is never silently omitted when Archera is still
// recomputing the plan.
func (h *Handler) getInsuranceComparison(ctx context.Context, req *events.LambdaFunctionURLRequest) (*archera.ComparisonDTO, error) {
	if err := h.requireInsuranceAccess(ctx, req); err != nil {
		return nil, err
	}
	cmpReq, err := parseComparisonFilters(req)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, insuranceComparisonTimeout)
	defer cancel()
	client, err := h.insuranceClient(cctx)
	if err != nil {
		return nil, err
	}
	planID := h.insurance.PlanID()
	cmpReq.PlanID = planID
	cmp, err := client.Comparison(cctx, cmpReq)
	if err != nil {
		return nil, mapInsuranceCallError(cctx, err)
	}
	plan, err := client.Plan(cctx, planID)
	if err != nil {
		return nil, mapInsuranceCallError(cctx, err)
	}
	dto, err := archera.BuildComparisonWithPlan(cmp, plan)
	if err != nil {
		logging.Warnf("archera comparison: a vendor value has no exact decimal form")
		return nil, NewClientError(502, "Archera returned a value that cannot be shown exactly")
	}
	raw, err := json.Marshal(dto)
	if err != nil || len(raw) > maxComparisonResponseBytes {
		return nil, NewClientError(502, "comparison too large to return")
	}
	return dto, nil
}

func parseComparisonFilters(req *events.LambdaFunctionURLRequest) (insurance.ComparisonRequest, error) {
	lineItemIDs, err := parseLineItemIDFilters(req)
	if err != nil {
		return insurance.ComparisonRequest{}, err
	}
	contractTerms, err := parseContractTermFilters(req)
	if err != nil {
		return insurance.ComparisonRequest{}, err
	}
	paymentOptions, err := parsePaymentOptionFilters(req)
	if err != nil {
		return insurance.ComparisonRequest{}, err
	}
	return insurance.ComparisonRequest{
		LineItemIDs:    lineItemIDs,
		ContractTerms:  contractTerms,
		PaymentOptions: paymentOptions,
	}, nil
}

func parseLineItemIDFilters(req *events.LambdaFunctionURLRequest) ([]string, error) {
	vals, ok, err := queryFilterValues(req, "line_item_ids")
	if err != nil || !ok {
		return nil, err
	}
	if len(vals) > maxComparisonLineItemIDs {
		return nil, NewClientError(400, fmt.Sprintf("line_item_ids must contain at most %d values", maxComparisonLineItemIDs))
	}
	for _, id := range vals {
		if err := validateUUID(id); err != nil {
			return nil, NewClientError(400, "invalid line_item_ids: every value must be a valid UUID")
		}
	}
	return vals, nil
}

func parseContractTermFilters(req *events.LambdaFunctionURLRequest) ([]string, error) {
	vals, ok, err := queryFilterValues(req, "contract_terms")
	if err != nil || !ok {
		return nil, err
	}
	if len(vals) > maxComparisonContractTerms {
		return nil, NewClientError(400, fmt.Sprintf("contract_terms must contain at most %d values", maxComparisonContractTerms))
	}
	for _, term := range vals {
		if _, valid := validArcheraContractTerms[term]; !valid {
			return nil, NewClientError(400, "invalid contract_terms: unsupported contract term")
		}
	}
	return vals, nil
}

func parsePaymentOptionFilters(req *events.LambdaFunctionURLRequest) ([]insurance.PaymentOption, error) {
	vals, ok, err := queryFilterValues(req, "payment_options")
	if err != nil || !ok {
		return nil, err
	}
	if len(vals) > maxComparisonPaymentOptions {
		return nil, NewClientError(400, fmt.Sprintf("payment_options must contain at most %d values", maxComparisonPaymentOptions))
	}
	out := make([]insurance.PaymentOption, 0, len(vals))
	for _, v := range vals {
		opt := insurance.PaymentOption(v)
		switch opt {
		case insurance.PaymentNoUpfront, insurance.PaymentPartialUpfront, insurance.PaymentAllUpfront:
			out = append(out, opt)
		default:
			return nil, NewClientError(400, "invalid payment_options: must be no_upfront, partial_upfront, or all_upfront")
		}
	}
	return out, nil
}

// queryFilterValues reads repeated or comma-separated values for key from
// RawQueryString (falling back to QueryStringParameters when RawQueryString is
// empty, e.g. direct unit-test requests). An empty element (e.g.
// "?contract_terms=" or "a,,b") is rejected with 400 rather than silently
// ignored.
func queryFilterValues(req *events.LambdaFunctionURLRequest, key string) (vals []string, present bool, err error) {
	rawVals, ok, err := rawQueryKeyValues(req, key)
	if err != nil || !ok {
		return nil, ok, err
	}
	var out []string
	for _, rv := range rawVals {
		for _, part := range strings.Split(rv, ",") {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				return nil, false, NewClientError(400, fmt.Sprintf("invalid %s: empty value is not allowed", key))
			}
			out = append(out, trimmed)
		}
	}
	return out, true, nil
}

func rawQueryKeyValues(req *events.LambdaFunctionURLRequest, key string) (vals []string, present bool, err error) {
	if req == nil {
		return nil, false, nil
	}
	if req.RawQueryString != "" {
		parsed, err := url.ParseQuery(req.RawQueryString)
		if err != nil {
			return nil, false, NewClientError(400, "invalid query string")
		}
		vals, ok := parsed[key]
		return vals, ok, nil
	}
	if v, ok := req.QueryStringParameters[key]; ok {
		return []string{v}, true, nil
	}
	return nil, false, nil
}

// insuranceClient resolves the Archera client, or a fixed client error. The raw
// client lives in the caller's local only.
func (h *Handler) insuranceClient(ctx context.Context) (insurance.QuoteClient, error) {
	if h.insurance == nil {
		return nil, notConfiguredError(archera.Settings{}.Missing())
	}
	if st := h.insurance.Status(); !st.Configured {
		return nil, notConfiguredError(st.Missing)
	}
	client, err := h.insurance.Client(ctx)
	if err != nil {
		if errors.Is(err, archera.ErrNotConfigured) {
			return nil, notConfiguredError(h.insurance.Status().Missing)
		}
		if isContextEnded(err) {
			return nil, NewClientError(504, insuranceTimeoutMessage)
		}
		return nil, NewClientError(503, "Archera API key could not be resolved from "+archera.EnvKeySecret)
	}
	return client, nil
}

func mapInsuranceCallError(ctx context.Context, err error) error {
	if ctx.Err() != nil || isContextEnded(err) {
		return NewClientError(504, insuranceTimeoutMessage)
	}
	return mapInsuranceError(err)
}

// isContextEnded reports whether err carries a context deadline or
// cancellation. It is answered with the 504 timeout status, not as a vendor or
// credential failure, whether it ends the key build or the vendor call (issue
// #1498).
func isContextEnded(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// archeraOrgOrPlanNotFound is the fixed 502 text for a vendor 404.
const archeraOrgOrPlanNotFound = "Archera organization or plan was not found"

func notConfiguredError(missing []string) error {
	return NewClientError(503, "Archera comparison is not configured; missing settings: "+strings.Join(missing, ", "))
}

// mapInsuranceError converts a pkg/insurance error to a fixed client error.
// Only the status code and Retry-After are logged; HTTPError.Message is vendor
// text and is never returned or logged.
func mapInsuranceError(err error) error {
	var he *insurance.HTTPError
	if !errors.As(err, &he) {
		logging.Warnf("archera comparison failed: non-HTTP error")
		return NewClientError(502, "Archera comparison failed")
	}
	logging.Warnf("archera comparison failed: http_status=%d retry_after=%s", he.StatusCode, he.RetryAfter)
	switch {
	case he.StatusCode == 401 || he.StatusCode == 403:
		return NewClientError(502, "Archera rejected the configured credentials")
	case he.StatusCode == 404:
		return NewClientError(502, archeraOrgOrPlanNotFound)
	case he.StatusCode == 429:
		if he.RetryAfter <= 0 {
			return NewClientError(429, "Archera rate limit reached; retry-after not given")
		}
		secs := int((he.RetryAfter + time.Second - 1) / time.Second)
		return NewClientErrorWithHeaders(429, "Archera rate limit reached",
			map[string]any{"retry_after_seconds": secs},
			map[string]string{"Retry-After": strconv.Itoa(secs)})
	case he.StatusCode >= 500:
		return NewClientError(502, "Archera service error")
	}
	return NewClientError(502, fmt.Sprintf("Archera request failed with HTTP %d", he.StatusCode))
}

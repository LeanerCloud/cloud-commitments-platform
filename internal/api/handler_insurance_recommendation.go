package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/insurance"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/aws/aws-lambda-go/events"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// insuranceRecommendationTimeout bounds secret resolution and the vendor reads. A var so tests can shorten it.
var insuranceRecommendationTimeout = 20 * time.Second

const (
	quoteBuildStage            = "build"
	insuranceQuoteRateLimitKey = "insurance_quote"
)

// checkInsuranceQuoteRateLimit spends one of the user's insurance_quote requests: a quote is a vendor call (one
// per paged line-item read plus one comparison). Fails open when the limiter errors, as plan_preview does.
func (h *Handler) checkInsuranceQuoteRateLimit(ctx context.Context, userID string) error {
	if h.rateLimiter == nil {
		return nil
	}
	allowed, err := h.rateLimiter.AllowWithUser(ctx, userID, insuranceQuoteRateLimitKey)
	if err != nil {
		logging.Warnf("rate limiter error on insurance quote (user %s): %v", userID, err)
		return nil
	}
	if !allowed {
		return NewClientErrorWithHeaders(http.StatusTooManyRequests, "too many requests, please try again later", nil,
			map[string]string{"Retry-After": strconv.Itoa(getDefaultRateLimits()[insuranceQuoteRateLimitKey].WindowSecs)})
	}
	return nil
}

// getInsuranceRecommendation returns the Archera quote for one stored
// recommendation. Same gate as the plan-wide comparison (view:recommendations,
// unrestricted account scope: the Archera plan is deployment-global, so a
// scoped caller gets 404 before any lookup or vendor call). A recommendation
// with no exact vendor line item is a 200 with status "unavailable" and no
// figures; an ambiguous match is a 409 rather than a guess.
func (h *Handler) getInsuranceRecommendation(ctx context.Context, req *events.LambdaFunctionURLRequest, id string) (*archera.RecommendationComparisonDTO, error) {
	session, err := h.insuranceSession(ctx, req)
	if err != nil {
		return nil, err
	}
	err = h.checkInsuranceQuoteRateLimit(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	err = validateUUID(id)
	if err != nil {
		return nil, err
	}
	stored, _, err := h.scheduler.GetRecommendationByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch recommendation: %w", err)
	}
	if stored == nil {
		return nil, errNotFound
	}
	return h.quoteStoredRecommendation(ctx, stored)
}

// quoteStoredRecommendation quotes the recommendation as persisted (a stored row or an execution's sized copy),
// with the 422 eligibility check ahead of any key read or vendor call.
func (h *Handler) quoteStoredRecommendation(ctx context.Context, rec *config.RecommendationRecord) (*archera.RecommendationComparisonDTO, error) {
	identity, err := archera.ProjectRecommendation(rec)
	if err != nil {
		return nil, errRecommendationNotEligible
	}
	quote, err := h.quoteRecommendation(ctx, rec.ID, identity)
	if err != nil {
		return nil, err
	}
	return h.quoteResponse(rec.ID, identity, quote)
}

func (h *Handler) quoteResponse(id string, identity *archera.RecommendationIdentity, quote *insurance.RecommendationQuote) (*archera.RecommendationComparisonDTO, error) {
	switch quote.Status {
	case insurance.QuoteStatusQuote:
		return quote.Comparison, nil
	case insurance.QuoteStatusAmbiguous:
		return nil, NewClientError(409, "more than one Archera line item matches this recommendation")
	case insurance.QuoteStatusIneligible:
		return nil, errRecommendationNotEligible
	}
	return h.unavailableQuote(id, identity, quote.Reason)
}

// unavailableQuote renders the figure-free 200 body: the library returns only the reason, so the empty DTO
// (disclosures, fetched_at) is built from an empty comparison and given that reason.
func (h *Handler) unavailableQuote(id string, identity *archera.RecommendationIdentity, reason archera.Reason) (*archera.RecommendationComparisonDTO, error) {
	dto, err := archera.BuildRecommendationComparison(id, h.insurance.PlanID(), identity, &insurance.Comparison{FetchedAt: time.Now()}, nil)
	if err != nil {
		return nil, NewClientError(502, "Archera returned data that does not match its line items")
	}
	dto.Reason = reason
	return dto, nil
}

var errRecommendationNotEligible = NewClientError(422, "recommendation is not eligible for an Archera quote")

func (h *Handler) quoteRecommendation(ctx context.Context, id string, identity *archera.RecommendationIdentity) (*insurance.RecommendationQuote, error) {
	cctx, cancel := context.WithTimeout(ctx, insuranceRecommendationTimeout)
	defer cancel()
	client, err := h.insuranceClient(cctx)
	if err == nil {
		rq, ok := client.(insurance.RecommendationQuoteClient)
		if !ok {
			return nil, quoteFailureError(cctx, NewClientError(503, "Archera recommendation comparison is not supported"))
		}
		var quote *insurance.RecommendationQuote
		if quote, err = insurance.QuoteRecommendation(cctx, rq, h.insurance.PlanID(), id, identity); err == nil {
			return quote, nil
		}
	}
	return nil, quoteFailureError(cctx, err)
}

// quoteFailureError maps a failed quote to the route's fixed client errors. The library drops the vendor
// cause, so a vendor HTTP status is rebuilt from the QuoteError for mapInsuranceError.
func quoteFailureError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return NewClientError(504, insuranceTimeoutMessage)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return NewClientError(504, insuranceTimeoutMessage)
	}
	if ce, ok := IsClientError(err); ok {
		return ce
	}
	var qe *insurance.QuoteError
	if !errors.As(err, &qe) {
		return mapInsuranceError(err)
	}
	switch {
	case qe.Kind == insurance.QuoteErrUnrepresentable:
		return NewClientError(502, "Archera returned a value that cannot be shown exactly")
	case qe.Kind == insurance.QuoteErrInvalidResponse && qe.Stage == quoteBuildStage:
		return NewClientError(502, "Archera returned data that does not match its line items")
	case qe.Status != 0:
		return mapInsuranceError(&insurance.HTTPError{StatusCode: qe.Status, RetryAfter: qe.RetryAfter})
	}
	return mapInsuranceError(errors.New(qe.Error()))
}

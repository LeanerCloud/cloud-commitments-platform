package api

import (
	"context"
	"strings"

	"github.com/aws/aws-lambda-go/events"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
)

// getInsuranceExecutionRecommendation quotes one selected recommendation of a purchase execution as persisted
// (its sized hourly commitment), not the live row. Insurance access, the shared insurance_quote rate limit and the
// purchase-details access (view:purchases, execution in account scope) all run before the execution's
// recommendations are read. path is "{executionId}/recommendations/{recId}".
func (h *Handler) getInsuranceExecutionRecommendation(ctx context.Context, req *events.LambdaFunctionURLRequest, path string) (*archera.RecommendationComparisonDTO, error) {
	executionID, recID, ok := splitExecutionRecommendationPath(path)
	if !ok {
		return nil, errNotFound
	}
	session, err := h.insuranceSession(ctx, req)
	if err != nil {
		return nil, err
	}
	err = h.checkInsuranceQuoteRateLimit(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	err = validateUUID(executionID)
	if err != nil {
		return nil, err
	}
	err = validateUUID(recID)
	if err != nil {
		return nil, err
	}
	execution, err := h.loadViewableExecution(ctx, req, executionID)
	if err != nil {
		return nil, err
	}
	for i := range execution.Recommendations {
		if rec := &execution.Recommendations[i]; rec.ID == recID && rec.Selected {
			return h.quoteStoredRecommendation(ctx, rec)
		}
	}
	return nil, errNotFound
}

func splitExecutionRecommendationPath(path string) (executionID, recID string, ok bool) {
	parts := strings.Split(path, "/")
	if len(parts) != 3 || parts[1] != "recommendations" {
		return "", "", false
	}
	return parts[0], parts[2], true
}

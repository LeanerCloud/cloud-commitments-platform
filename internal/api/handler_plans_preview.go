package api

import (
	"context"
	"fmt"
	"net/http"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/aws/aws-lambda-go/events"
)

// previewPlan prices a plan from the create body without storing anything. The
// amounts are recommendation data, so the caller needs view:recommendations,
// access to every target account and a view:recommendations grant whose own
// constraints (also an API key's) cover the plan's accounts, providers and
// services. The plan is built disarmed: the arm rules do not apply to a preview.
func (h *Handler) previewPlan(ctx context.Context, httpReq *events.LambdaFunctionURLRequest) (any, error) {
	session, err := h.requirePermission(ctx, httpReq, auth.ActionView, auth.ResourceRecommendations)
	if err != nil {
		return nil, err
	}
	req, err := decodePlanRequest(httpReq.Body)
	if err != nil {
		return nil, err
	}
	err = validateTargetAccounts(req.TargetAccounts)
	if err != nil {
		return nil, err
	}
	err = h.requireAccountsAccess(ctx, session, req.TargetAccounts)
	if err != nil {
		return nil, err
	}
	req.Enabled, req.AutoPurchase = false, false
	plan := req.toPurchasePlan()
	err = h.bindPlanGroups(ctx, req, plan)
	if err != nil {
		return nil, err
	}
	err = plan.RampSchedule.Validate()
	if err != nil {
		return nil, NewClientError(http.StatusBadRequest, fmt.Sprintf("validation error: %s", err))
	}
	err = plan.CheckBoundKeys()
	if err != nil {
		return nil, NewClientError(http.StatusConflict, err.Error())
	}
	providers, err := config.DerivePlanProviders(plan)
	if err != nil {
		return nil, fmt.Errorf("plan preview: derive providers: %w", err)
	}
	err = h.requirePermissionConstraints(ctx, session, auth.ActionView, auth.ResourceRecommendations,
		[]auth.PermissionConstraints{{AccountIDs: req.TargetAccounts, Providers: providers, Services: config.DerivePlanServices(plan), StrictScope: true}})
	if err != nil {
		return nil, err
	}
	return buildPlanPreview(ctx, h.scheduler, h.config, plan, req.TargetAccounts, plan.CreatedAt)
}

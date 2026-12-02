package api

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/aws/aws-lambda-go/events"
)

const (
	maxPreviewTargetAccounts = maxPlanGroups
	planPreviewRateLimitKey  = "plan_preview"
)

// previewConstraints is the scope of a request before groups are bound, so the
// constraint check does not depend on recommendation lookups: a group names its
// provider and service itself.
func previewConstraints(req *PlanRequest, plan *config.PurchasePlan) ([]auth.PermissionConstraints, error) {
	scope := &config.PurchasePlan{Services: plan.Services}
	if len(req.Groups) > 0 {
		scope.Services = make(map[string]config.ServiceConfig, len(req.Groups))
		for _, g := range req.Groups {
			scope.Services[g.Provider+"/"+g.Service] = config.ServiceConfig{Provider: g.Provider, Service: g.Service}
		}
	}
	providers, err := config.DerivePlanProviders(scope)
	if err != nil {
		return nil, fmt.Errorf("plan preview: derive providers: %w", err)
	}
	return []auth.PermissionConstraints{{AccountIDs: req.TargetAccounts, Providers: providers, Services: config.DerivePlanServices(scope), StrictScope: true}}, nil
}

// checkPlanPreviewRateLimit spends one of the user's plan_preview requests. Like
// the admin bucket it fails open when the limiter errors: a preview is read-only.
func (h *Handler) checkPlanPreviewRateLimit(ctx context.Context, userID string) error {
	if h.rateLimiter == nil {
		return nil
	}
	allowed, err := h.rateLimiter.AllowWithUser(ctx, userID, planPreviewRateLimitKey)
	if err != nil {
		logging.Warnf("rate limiter error on plan preview (user %s): %v", userID, err)
		return nil
	}
	if !allowed {
		return NewClientErrorWithHeaders(http.StatusTooManyRequests, "too many requests, please try again later", nil,
			map[string]string{"Retry-After": strconv.Itoa(getDefaultRateLimits()[planPreviewRateLimitKey].WindowSecs)})
	}
	return nil
}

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
	err = h.checkPlanPreviewRateLimit(ctx, session.UserID)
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
	if len(req.TargetAccounts) > maxPreviewTargetAccounts {
		return nil, NewClientError(http.StatusBadRequest, fmt.Sprintf("target_accounts: at most %d accounts", maxPreviewTargetAccounts))
	}
	err = h.requireAccountsAccess(ctx, session, req.TargetAccounts)
	if err != nil {
		return nil, err
	}
	req.Enabled, req.AutoPurchase = false, false
	req.MaxStepCommitment = nil
	plan := req.toPurchasePlan()
	constraints, err := previewConstraints(req, plan)
	if err != nil {
		return nil, err
	}
	err = h.requirePermissionConstraints(ctx, session, auth.ActionView, auth.ResourceRecommendations, constraints)
	if err != nil {
		return nil, err
	}
	err = h.bindPreviewPlan(ctx, req, plan)
	if err != nil {
		return nil, err
	}
	return buildPlanPreview(ctx, h.scheduler, h.config, plan, req.TargetAccounts, plan.CreatedAt)
}

func (h *Handler) bindPreviewPlan(ctx context.Context, req *PlanRequest, plan *config.PurchasePlan) error {
	err := h.bindPlanGroups(ctx, req, plan)
	if err != nil {
		return err
	}
	// The name is ignored; Validate needs one.
	plan.Name = "preview"
	err = plan.Validate()
	if err != nil {
		return NewClientError(http.StatusBadRequest, fmt.Sprintf("validation error: %s", err))
	}
	err = plan.CheckBoundKeys()
	if err != nil {
		return NewClientError(http.StatusConflict, err.Error())
	}
	return nil
}

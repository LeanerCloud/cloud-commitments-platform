package api

import (
	"context"
	"encoding/json"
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
	// The mode makes DerivePlanServices cut the "#<group_id>" suffix of a bound key.
	scope := &config.PurchasePlan{Services: plan.Services, RampSchedule: config.RampSchedule{AllocationMode: plan.RampSchedule.AllocationMode}}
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
	planID, err := previewPlanID(httpReq.Body, req)
	if err != nil {
		return nil, err
	}
	err = h.requirePreviewTargets(ctx, session, req.TargetAccounts)
	if err != nil {
		return nil, err
	}
	req.Enabled, req.AutoPurchase = false, false
	req.MaxStepCommitment = nil
	plan := req.toPurchasePlan()
	err = h.overlayStoredBoundPlan(ctx, httpReq, session, planID, plan)
	if err != nil {
		return nil, err
	}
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

// requirePreviewTargets validates the target accounts and the caller's access to each.
func (h *Handler) requirePreviewTargets(ctx context.Context, session *Session, accounts []string) error {
	err := validateTargetAccounts(accounts)
	if err != nil {
		return err
	}
	if len(accounts) > maxPreviewTargetAccounts {
		return NewClientError(http.StatusBadRequest, fmt.Sprintf("target_accounts: at most %d accounts", maxPreviewTargetAccounts))
	}
	return h.requireAccountsAccess(ctx, session, accounts)
}

// previewPlanID reads the optional plan_id, which PlanRequest does not carry so
// create and update are unaffected. It is refused next to the fields it replaces.
func previewPlanID(body string, req *PlanRequest) (string, error) {
	var idField struct {
		PlanID *string `json:"plan_id"`
	}
	if err := json.Unmarshal([]byte(body), &idField); err != nil {
		return "", NewClientError(http.StatusBadRequest, "invalid request body")
	}
	if idField.PlanID == nil {
		return "", nil
	}
	if err := validateUUID(*idField.PlanID); err != nil {
		return "", err
	}
	if len(req.Groups) > 0 || req.hasFlatServiceFields() {
		return "", NewClientError(http.StatusBadRequest, "plan_id cannot be combined with groups, provider, service, term, payment or target_coverage")
	}
	return *idField.PlanID, nil
}

// overlayStoredBoundPlan gives the preview plan the stored services and progress
// of a bound ladder, whose services the Edit form cannot describe. Ramp,
// notification days and target accounts stay the request's. The gate is the one
// getPlan applies, so a plan outside the caller's scope is as missing as an
// unknown id.
func (h *Handler) overlayStoredBoundPlan(ctx context.Context, httpReq *events.LambdaFunctionURLRequest, session *Session, planID string, plan *config.PurchasePlan) error {
	if planID == "" {
		return nil
	}
	if _, err := h.requirePermission(ctx, httpReq, auth.ActionView, auth.ResourcePlans); err != nil {
		return err
	}
	if err := h.requirePlanAccess(ctx, session, planID); err != nil {
		return err
	}
	stored, err := h.config.GetPurchasePlan(ctx, planID)
	if err != nil {
		return mapCreatePlanStorageError(err, "ladder not found", "failed to load ladder", "previewPlan: GetPurchasePlan failed")
	}
	if stored.RampSchedule.AllocationMode != config.RampAllocationBoundGroups {
		return NewClientError(http.StatusBadRequest, "plan_id previews only a ladder built from selected recommendations")
	}
	plan.Services = stored.Services
	plan.RampSchedule.AllocationMode = config.RampAllocationBoundGroups
	plan.RampSchedule.CurrentStep = stored.RampSchedule.CurrentStep
	// Before any scope is derived from the stored keys.
	if err = plan.CheckBoundKeys(); err != nil {
		return NewClientError(http.StatusConflict, err.Error())
	}
	return nil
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

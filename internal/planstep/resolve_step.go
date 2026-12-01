package planstep

import (
	"context"
	"errors"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// Resolver resolves one step; the scheduler and the plan preview each supply
// their own read path behind it.
type Resolver interface {
	Resolve(ctx context.Context, plan *config.PurchasePlan, accountIDs []string, step int,
		baseline config.PlanRampBaseline, committed map[string]config.PlanRampQuantity) (Result, error)
}

// ResolveStep is the one step-1 rule. At step 1 with no frozen baseline it
// freezes the baseline the step saw, including when nothing sized to a
// purchase: a base whose target floors to 0 still has to be frozen or step 2
// would find no baseline and strand. A step that matched nothing is then
// judged again against the frozen baseline, so "target met" and "hidden" are
// told apart exactly as at any later step. freeze reports whether it stored the
// baseline; false means the ramp ledger cannot be trusted.
func ResolveStep(ctx context.Context, r Resolver, plan *config.PurchasePlan, accountIDs []string, step int,
	baseline config.PlanRampBaseline, committed map[string]config.PlanRampQuantity,
	freeze func(config.PlanRampBaseline) (bool, error)) (Result, error) {
	res, err := r.Resolve(ctx, plan, accountIDs, step, baseline, committed)
	if step != 1 || baseline != nil || len(res.Baseline) == 0 {
		return res, err
	}
	wrote, setErr := freeze(res.Baseline)
	if setErr != nil {
		return Result{}, setErr
	}
	if !wrote {
		return Result{}, config.ErrRampLedgerUntrusted
	}
	if errors.Is(err, ErrNoMatch) {
		return r.Resolve(ctx, plan, accountIDs, step, res.Baseline, committed)
	}
	return res, err
}

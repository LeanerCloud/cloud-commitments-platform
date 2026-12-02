package api

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/planstep"
)

var errPlanPreviewInProgress = errors.New("plan preview simulates a plan from step 1; this plan has already started")

type simOutcome int

const (
	simBuy simOutcome = iota
	simTargetMet
	simNoMatch
)

// simStep is what the scheduler would do at one step. simTargetMet and
// simNoMatch carry no Recs: no purchase, told apart from an error.
type simStep struct {
	Recs      []config.RecommendationRecord
	Skipped   []string
	Step      int
	Outcome   simOutcome
	Target    int
	Committed int
	// Baselined: the ramp has count identities, so a step with nothing else to buy is target-met.
	Baselined bool
}

// planPreviewMemo is built per request and caches the three reads Resolve
// repeats every step. The key is provider/service (accounts are fixed per
// request, and the filter holds a slice so it cannot be a map key).
type planPreviewMemo struct {
	src    planstep.Source
	store  planstep.Store
	strict map[string][]config.RecommendationRecord
	stored map[string][]config.RecommendationRecord
	global *config.GlobalConfig
}

func newPlanPreviewMemo(src planstep.Source, store planstep.Store) *planPreviewMemo {
	return &planPreviewMemo{src: src, store: store,
		strict: map[string][]config.RecommendationRecord{}, stored: map[string][]config.RecommendationRecord{}}
}

func memoKey(f config.RecommendationFilter) string { return f.Provider + "/" + f.Service }

func (m *planPreviewMemo) ListRecommendationsStrict(ctx context.Context, f config.RecommendationFilter) ([]config.RecommendationRecord, error) {
	return memoRead(m.strict, memoKey(f), func() ([]config.RecommendationRecord, error) { return m.src.ListRecommendationsStrict(ctx, f) })
}

func (m *planPreviewMemo) ListStoredRecommendations(ctx context.Context, f config.RecommendationFilter) ([]config.RecommendationRecord, error) {
	return memoRead(m.stored, memoKey(f), func() ([]config.RecommendationRecord, error) { return m.store.ListStoredRecommendations(ctx, f) })
}

func (m *planPreviewMemo) GetGlobalConfig(ctx context.Context) (*config.GlobalConfig, error) {
	if m.global == nil {
		g, err := m.store.GetGlobalConfig(ctx)
		if err != nil {
			return nil, err
		}
		m.global = g
	}
	return m.global, nil
}

// memoRead caches successes only; a failed read is returned and retried.
func memoRead(cache map[string][]config.RecommendationRecord, key string, read func() ([]config.RecommendationRecord, error)) ([]config.RecommendationRecord, error) {
	if rows, ok := cache[key]; ok {
		return slices.Clone(rows), nil
	}
	rows, err := read()
	if err != nil {
		return nil, err
	}
	cache[key] = rows
	return slices.Clone(rows), nil
}

type memoResolver struct{ memo *planPreviewMemo }

func (r memoResolver) Resolve(ctx context.Context, plan *config.PurchasePlan, accountIDs []string, step int,
	baseline config.PlanRampBaseline, committed map[string]config.PlanRampQuantity) (planstep.Result, error) {
	return planstep.Resolve(ctx, r.memo, r.memo, plan, accountIDs, step, baseline, committed)
}

// previewFreeze writes nothing: the baseline lives in the loop below, so the
// ledger is always trusted.
func previewFreeze(config.PlanRampBaseline) (bool, error) { return true, nil }

// simulatePlanPreview sizes steps 1..TotalSteps of a hypothetical plan through
// the scheduler's own planstep.ResolveStep with a fresh per-request memo. The
// plan is previewed disarmed, so the Savings Plans multi-step precheck does
// not depend on flags the preview ignores.
func simulatePlanPreview(ctx context.Context, src planstep.Source, store planstep.Store, plan *config.PurchasePlan, accountIDs []string) ([]simStep, error) {
	return runPlanSim(ctx, newPlanPreviewMemo(src, store), plan, accountIDs, previewFreeze)
}

func runPlanSim(ctx context.Context, memo *planPreviewMemo, plan *config.PurchasePlan, accountIDs []string,
	freeze func(config.PlanRampBaseline) (bool, error)) ([]simStep, error) {
	if plan.RampSchedule.CurrentStep > 0 {
		return nil, errPlanPreviewInProgress
	}
	disarmed := *plan
	disarmed.Enabled, disarmed.AutoPurchase = false, false
	var baseline config.PlanRampBaseline
	committed := map[string]config.PlanRampQuantity{}
	steps := make([]simStep, 0, plan.RampSchedule.TotalSteps)
	for n := 1; n <= plan.RampSchedule.TotalSteps; n++ {
		res, err := planstep.ResolveStep(ctx, memoResolver{memo}, &disarmed, accountIDs, n, baseline, committed, freeze)
		step := simStep{Step: n, Skipped: res.Skipped, Target: res.Target, Committed: res.Committed,
			Baselined: len(baseline) > 0 || len(res.Baseline) > 0}
		switch {
		case errors.Is(err, planstep.ErrTargetMet):
			step.Outcome = simTargetMet
		case errors.Is(err, planstep.ErrNoMatch):
			step.Outcome = simNoMatch
		case err != nil:
			return nil, fmt.Errorf("plan preview step %d: %w", n, err)
		default:
			step.Recs = res.Recs
		}
		if n == 1 && len(res.Baseline) > 0 {
			baseline = res.Baseline
		}
		if err := addCommitted(committed, step.Recs); err != nil {
			return nil, fmt.Errorf("plan preview step %d: %w", n, err)
		}
		steps = append(steps, step)
	}
	return steps, nil
}

// addCommitted mirrors the Count the scheduler's ledger reads back
// (sumPlanCommitted counts Savings Plans recs too; Resolve ignores it for them).
func addCommitted(committed map[string]config.PlanRampQuantity, recs []config.RecommendationRecord) error {
	for i := range recs {
		key, err := config.RecIdentityKey(&recs[i])
		if err != nil {
			return err
		}
		q := committed[key]
		q.Count += recs[i].Count
		committed[key] = q
	}
	return nil
}

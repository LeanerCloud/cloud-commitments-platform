package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/planstep"
)

const planPreviewDateLayout = "2006-01-02"

// PlanPreviewStep is the state after one step of the previewed plan. Money is
// null unless the response's amount_status is "ok".
type PlanPreviewStep struct {
	AchievedPercent     *float64 `json:"achieved_percent"`
	MonthlySavings      *float64 `json:"monthly_savings"`
	OnDemandMonthly     *float64 `json:"on_demand_monthly"`
	CommitmentMonthly   *float64 `json:"commitment_monthly"`
	Upfront             *float64 `json:"upfront"`
	StepCommitmentTotal *float64 `json:"step_commitment_total"`
	RecurringMonthly    *float64 `json:"recurring_monthly"`
	NoPurchaseReason    *string  `json:"no_purchase_reason"`
	HiddenUntil         *string  `json:"hidden_until"`
	FirstExpiry         *string  `json:"first_expiry"`
	Date                string   `json:"date"`
	CumPercent          float64  `json:"cum_percent"`
	Step                int      `json:"step"`
	Delayed             bool     `json:"delayed"`
	HeldSPSkipped       bool     `json:"held_sp_skipped"`
}

// PlanPreviewResponse is the body of POST /api/plans/preview.
type PlanPreviewResponse struct {
	BaselineOnDemandMonthly *float64          `json:"baseline_on_demand_monthly"`
	BreakEvenDate           *string           `json:"break_even_date"`
	FirstExpiry             *string           `json:"first_expiry"`
	AmountStatus            planAmountStatus  `json:"amount_status"`
	Currency                string            `json:"currency"`
	Note                    string            `json:"note"`
	Steps                   []PlanPreviewStep `json:"steps"`
}

var previewStatusNotes = map[planAmountStatus]string{
	amountNoRecommendations: "No current recommendations match this provider, service, term, payment and these accounts.",
	amountIncompletePricing: "Some matching recommendations have no on-demand price.",
	amountMixedCurrency:     "The matching recommendations are priced in more than one currency.",
	amountUnknownCurrency:   "Some matching recommendations have no known currency.",
	amountUnsupported:       "This plan's settings cannot be priced from recommendations.",
	amountNothingToBuy:      "At this coverage target every recommendation rounds to zero units, so no step buys anything.",
}

// buildPlanPreview sizes the hypothetical plan step by step and dates, sums and
// cash-flows it. It never writes: the simulator's freeze is in memory. Plans the
// preview cannot price come back as status "unsupported" with no steps.
func buildPlanPreview(ctx context.Context, src planstep.Source, store planstep.Store, plan *config.PurchasePlan,
	accountIDs []string, now time.Time) (*PlanPreviewResponse, error) {
	memo := newPlanPreviewMemo(src, store)
	sim, err := runPlanSim(ctx, memo, plan, accountIDs, previewFreeze)
	if err != nil {
		return previewRefusal(err)
	}
	global, err := memo.GetGlobalConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("plan preview: %w", err)
	}
	sums, err := previewSums(sim, plan, now, global)
	if err != nil {
		return previewRefusal(err)
	}
	base, err := matchedOnDemand(ctx, memo, plan, accountIDs)
	if err != nil {
		return nil, fmt.Errorf("plan preview baseline: %w", err)
	}
	sums.settle(base)
	cash := cashFlowFor(sums)
	return newPlanPreviewResponse(&sums, &cash, base), nil
}

// previewRefusal turns the refusals the preview prices as "unsupported" into a
// 200; any other error is the caller's 500/503, never a zero.
func previewRefusal(err error) (*PlanPreviewResponse, error) {
	st, ok := planAmountStatusFor(err)
	if !ok {
		return nil, fmt.Errorf("plan preview: %w", err)
	}
	note := previewStatusNotes[st]
	switch {
	case errors.Is(err, errPlanPreviewInProgress):
		note = "Amounts are not shown for a plan already in progress."
	case errors.Is(err, config.ErrNoVetoWindow):
		note = "Set notification days to at least 1 to date the steps."
	}
	return &PlanPreviewResponse{AmountStatus: st, Note: note, Steps: []PlanPreviewStep{}}, nil
}

type matchedBaseline struct {
	currencies map[string]bool
	total      float64
	priced     bool
}

// matchedOnDemand is the monthly on-demand cost of every matching rec at 100%
// of what is shown: the same Resolve, sized as a one-step full-coverage plan.
func matchedOnDemand(ctx context.Context, memo *planPreviewMemo, plan *config.PurchasePlan, accountIDs []string) (matchedBaseline, error) {
	full := *plan
	full.Enabled, full.AutoPurchase = false, false
	full.RampSchedule = config.RampSchedule{Type: "immediate", PercentPerStep: 100, TotalSteps: 1,
		StartDate: plan.RampSchedule.StartDate, AllocationMode: plan.RampSchedule.AllocationMode}
	full.Services = make(map[string]config.ServiceConfig, len(plan.Services))
	for k := range plan.Services {
		svc := plan.Services[k]
		svc.Coverage = 100
		full.Services[k] = svc
	}
	out := matchedBaseline{currencies: map[string]bool{}, priced: true}
	res, err := planstep.Resolve(ctx, memo, memo, &full, accountIDs, 1, nil, map[string]config.PlanRampQuantity{})
	if errors.Is(err, planstep.ErrNoMatch) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	for i := range res.Recs {
		od, ok := res.Recs[i].OnDemandBaseline()
		out.priced = out.priced && ok
		out.total += od
		out.currencies[normalizedCurrency(&res.Recs[i])] = true
	}
	return out, nil
}

// settle folds the matched recs' pricing and currency into the sums' status and
// maps a plan that buys nothing to nothing_to_buy; any status but ok drops money.
func (p *planPreviewSums) settle(base matchedBaseline) {
	if p.Status == amountOK {
		if !base.priced {
			p.Status = worseStatus(p.Status, amountIncompletePricing)
		}
		codes := map[string]bool{}
		if p.Currency != "" {
			codes[p.Currency] = true
		}
		for c := range base.currencies {
			codes[c] = true
		}
		p.Status = worseStatus(p.Status, currencyStatus(codes))
	}
	if p.Status == amountOK && !p.buysAnything() {
		p.Status = amountNothingToBuy
	}
	if p.Status != amountOK {
		p.dropMoney()
	}
}

func (p *planPreviewSums) buysAnything() bool {
	for i := range p.Steps {
		if len(p.Steps[i].Bought) > 0 {
			return true
		}
	}
	return false
}

func newPlanPreviewResponse(sums *planPreviewSums, cash *planCashFlow, base matchedBaseline) *PlanPreviewResponse {
	out := &PlanPreviewResponse{AmountStatus: sums.Status, Steps: make([]PlanPreviewStep, len(sums.Steps)),
		BreakEvenDate: dateString(cash.BreakEven), FirstExpiry: dateString(cash.FirstExpiry),
		Note: previewStatusNotes[sums.Status]}
	var baseline *float64
	if sums.Status == amountOK {
		out.Currency = sums.Currency
		out.Note = fmt.Sprintf("Savings and on-demand amounts are assumed to be in %s, the commitment currency.", sums.Currency)
		if base.total > 0 {
			baseline = cents(base.total)
			out.BaselineOnDemandMonthly = baseline
		}
	}
	for i := range sums.Steps {
		s := &sums.Steps[i]
		step := PlanPreviewStep{Step: s.Step, Date: s.Date.UTC().Format(planPreviewDateLayout), CumPercent: s.CumPercent,
			MonthlySavings: s.MonthlySavings, OnDemandMonthly: s.OnDemandMonthly, CommitmentMonthly: s.CommitmentMonthly,
			Upfront: s.Upfront, StepCommitmentTotal: s.StepCommitmentTotal, HiddenUntil: dateString(s.HiddenUntil),
			Delayed: s.Delayed, HeldSPSkipped: s.HeldSPSkipped, RecurringMonthly: cash.Steps[i].RecurringMonthly,
			FirstExpiry: dateString(cash.Steps[i].FirstExpiry)}
		if s.NoPurchase != reasonNone && sums.Status != amountNoRecommendations {
			reason := string(s.NoPurchase)
			step.NoPurchaseReason = &reason
		}
		if baseline != nil && s.OnDemandMonthly != nil {
			step.AchievedPercent = cents(100 * *s.OnDemandMonthly / *baseline)
		}
		out.Steps[i] = step
	}
	return out
}

func dateString(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(planPreviewDateLayout)
	return &s
}

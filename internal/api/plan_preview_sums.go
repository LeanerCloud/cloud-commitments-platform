package api

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/planstep"
)

type planAmountStatus string

const (
	amountOK                planAmountStatus = "ok"
	amountNoRecommendations planAmountStatus = "no_recommendations"
	amountMixedCurrency     planAmountStatus = "mixed_currency"
	amountUnknownCurrency   planAmountStatus = "unknown_currency"
	amountUnsupported       planAmountStatus = "unsupported"
	amountIncompletePricing planAmountStatus = "incomplete_pricing"
	// amountNothingToBuy: the plan sized fine but no step buys anything (every rec rounds to zero units).
	amountNothingToBuy planAmountStatus = "nothing_to_buy"
)

type noPurchaseReason string

const (
	reasonNone      noPurchaseReason = ""
	reasonTargetMet noPurchaseReason = "target_met"
	// reasonGraceDeadline is a Savings Plans step whose hold outlasts the scheduler's retry deadline: it fails, and every later step stalls behind it.
	reasonGraceDeadline noPurchaseReason = "grace_deadline"
	reasonStalled       noPurchaseReason = "stalled_after_failure"
)

// planPreviewStepSums is the state after one step. Money fields are
// cumulative cents, except StepCommitmentTotal (this step's own), and nil unless
// the response status is ok. Bought is this step's recs, for the cash-flow metrics.
type planPreviewStepSums struct {
	Date                time.Time
	MonthlySavings      *float64
	OnDemandMonthly     *float64
	CommitmentMonthly   *float64
	Upfront             *float64
	StepCommitmentTotal *float64
	HiddenUntil         *time.Time
	NoPurchase          noPurchaseReason
	Bought              []config.RecommendationRecord
	Step                int
	CumPercent          float64
	Delayed             bool
	HeldSPSkipped       bool
}

type planPreviewSums struct {
	Status   planAmountStatus
	Currency string
	Steps    []planPreviewStepSums
}

// planAmountStatusFor maps the simulator's refusals to a status; any other
// error is the caller's 500/503, never a zero.
func planAmountStatusFor(err error) (planAmountStatus, bool) {
	if errors.Is(err, planstep.ErrUnsupportedPlan) || errors.Is(err, config.ErrRampLedgerUntrusted) ||
		errors.Is(err, errPlanPreviewInProgress) || errors.Is(err, config.ErrPlanNotPlannable) || errors.Is(err, config.ErrNoVetoWindow) {
		return amountUnsupported, true
	}
	return "", false
}

type moneyTotals struct{ savings, onDemand, commitment, upfront float64 }

// sumPlanPreview aggregates the simulator output and B1c's dates into the
// per-step cumulative money. It converts no currency and rebuilds no price.
func sumPlanPreview(sim []simStep, dates []config.PlannedStep, ramp *config.RampSchedule) (planPreviewSums, error) {
	status, err := initialStatus(sim, dates)
	if err != nil {
		return planPreviewSums{}, err
	}
	out := planPreviewSums{Status: status, Steps: make([]planPreviewStepSums, len(sim))}
	currencies := map[string]bool{}
	var cum moneyTotals
	for i, s := range sim {
		st := planPreviewStepSums{Step: s.Step, Date: dates[i].Date, CumPercent: ramp.CumulativePercent(s.Step)}
		bought := s.Recs
		st.Bought = bought
		if len(bought) == 0 {
			st.NoPurchase = reasonTargetMet
		}
		var commit float64
		for j := range bought {
			rec := &bought[j]
			currencies[normalizedCurrency(rec)] = true
			if !cum.add(rec) {
				out.Status = worseStatus(out.Status, amountIncompletePricing)
				continue
			}
			commit += rec.TotalCommitment()
		}
		if !cum.finite() {
			return planPreviewSums{}, fmt.Errorf("plan preview sums: step %d money is not finite", s.Step)
		}
		st.MonthlySavings, st.OnDemandMonthly = cents(cum.savings), cents(cum.onDemand)
		st.CommitmentMonthly, st.Upfront, st.StepCommitmentTotal = cents(cum.commitment), cents(cum.upfront), cents(commit)
		out.Steps[i] = st
	}
	out.Status = worseStatus(out.Status, currencyStatus(currencies))
	if out.Status != amountOK {
		out.dropMoney()
		return out, nil
	}
	for c := range currencies {
		out.Currency = c
	}
	return out, nil
}

// initialStatus rejects mismatched inputs and starts at no_recommendations when step 1 found nothing, which is how the scheduler
// reads a plan whose first step has no baseline.
func initialStatus(sim []simStep, dates []config.PlannedStep) (planAmountStatus, error) {
	switch {
	case len(sim) != len(dates):
		return "", fmt.Errorf("plan preview sums: %d simulated steps but %d dates", len(sim), len(dates))
	case len(sim) == 0:
		return amountOK, nil
	case sim[0].Outcome == simNoMatch:
		return amountNoRecommendations, nil
	}
	return amountOK, nil
}

// add takes one sized rec into the totals; false means its price is missing
// and nothing was added.
func (m *moneyTotals) add(rec *config.RecommendationRecord) bool {
	od, ok := rec.OnDemandBaseline()
	if !ok || rec.MonthlyCost == nil {
		return false
	}
	m.savings += rec.Savings
	m.onDemand += od
	m.commitment += *rec.MonthlyCost + rec.UpfrontCost/float64(rec.Term*12)
	m.upfront += rec.UpfrontCost
	return true
}

func (m moneyTotals) finite() bool {
	for _, v := range []float64{m.savings, m.onDemand, m.commitment, m.upfront} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

func (p *planPreviewSums) dropMoney() {
	for i := range p.Steps {
		s := &p.Steps[i]
		s.MonthlySavings, s.OnDemandMonthly, s.CommitmentMonthly, s.Upfront, s.StepCommitmentTotal = nil, nil, nil, nil, nil
	}
}

func cents(v float64) *float64 {
	r := math.Round(v*100) / 100
	return &r
}

var statusRank = map[planAmountStatus]int{amountOK: 0, amountMixedCurrency: 1, amountUnknownCurrency: 2, amountIncompletePricing: 3, amountNoRecommendations: 4, amountNothingToBuy: 4, amountUnsupported: 5}

func worseStatus(a, b planAmountStatus) planAmountStatus {
	if statusRank[b] > statusRank[a] {
		return b
	}
	return a
}

func currencyStatus(codes map[string]bool) planAmountStatus {
	switch {
	case codes[""]:
		return amountUnknownCurrency
	case len(codes) > 1:
		return amountMixedCurrency
	}
	return amountOK
}

func normalizedCurrency(rec *config.RecommendationRecord) string {
	return strings.ToUpper(strings.TrimSpace(rec.CommitmentCurrency))
}

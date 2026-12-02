package api

import (
	"fmt"
	"slices"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// spDecision is what the scheduler does with one step's recs once recent
// Savings Plans purchases hide some of them.
type spDecision struct {
	hidden  *time.Time
	recs    []config.RecommendationRecord
	delayed bool
	skipped bool
}

// spRule replays the scheduler's suppression with the rows it would write
// (config.BuildSuppressions, matched like the scheduler's index). A step left
// with only hidden Savings Plans recs is delayed to the first lapse and buys the
// recs whose hold has lapsed; a step that still has a visible rec buys that and
// skips the hidden ones. The preview attaches at the exact instant the rule
// allows and the scheduler on a later tick, so a delayed step shows up to about
// a day early, never late; amounts are unaffected.
type spRule struct {
	global    *config.GlobalConfig
	sim       []simStep
	rows      []config.PurchaseSuppression
	decisions []spDecision
}

func newSPRule(sim []simStep, global *config.GlobalConfig) *spRule {
	return &spRule{global: global, sim: sim}
}

func isSavingsPlanRec(rec *config.RecommendationRecord) bool {
	return common.IsSavingsPlan(common.ServiceType(config.CanonicalSuppressionService(rec.Provider, rec.Service)))
}

// activeRows are the rows hiding rec at at and how many of its units they hide.
func (r *spRule) activeRows(rec *config.RecommendationRecord, at time.Time) (rows []config.PurchaseSuppression, hidden int) {
	var variant *config.SuppressionVariant
	if v, err := rec.SuppressionVariant(); err == nil {
		variant = &v
	}
	mine := config.BuildSuppressions([]config.RecommendationRecord{*rec}, "", r.global, at)
	for i := range r.rows {
		row := &r.rows[i]
		if len(mine) == 1 && sameBucket(row, &mine[0]) && row.AppliesTo(variant) && row.ExpiresAt.After(at) {
			rows = append(rows, *row)
			hidden += row.SuppressedCount
		}
	}
	return rows, hidden
}

// lapse is the first instant at or after at when rec is no longer fully hidden,
// and false when it is visible at at.
func (r *spRule) lapse(rec *config.RecommendationRecord, at time.Time) (time.Time, bool) {
	if !isSavingsPlanRec(rec) {
		return time.Time{}, false
	}
	rows, hidden := r.activeRows(rec, at)
	if hidden < rec.Count {
		return time.Time{}, false
	}
	slices.SortFunc(rows, func(a, b config.PurchaseSuppression) int { return a.ExpiresAt.Compare(b.ExpiresAt) })
	for i := range rows {
		hidden -= rows[i].SuppressedCount
		if hidden < rec.Count {
			return rows[i].ExpiresAt, true
		}
	}
	return time.Time{}, false
}

func sameBucket(a, b *config.PurchaseSuppression) bool {
	return a.AccountID == b.AccountID && a.Provider == b.Provider && a.Service == b.Service &&
		a.Region == b.Region && a.ResourceType == b.ResourceType && a.Engine == b.Engine
}

// hold is the callback of config.PlannedStepDatesHeld: it decides the step and
// returns the attach the step is delayed to (zero when it is not).
func (r *spRule) hold(step config.PlannedStep) time.Time {
	var free, held []config.RecommendationRecord
	var first time.Time
	recs := r.sim[step.Step-1].Recs
	for i := range recs {
		rec := recs[i]
		l, isHeld := r.lapse(&rec, step.Attach)
		if !isHeld {
			free = append(free, rec)
			continue
		}
		held = append(held, rec)
		if first.IsZero() || l.Before(first) {
			first = l
		}
	}
	var d spDecision
	var floor time.Time
	switch {
	case len(held) == 0:
		d.recs = free
	case len(free) > 0:
		d.recs, d.hidden, d.skipped = free, &first, true
	default:
		floor = first
		d.hidden, d.delayed = &first, true
		for i := range held {
			if _, still := r.lapse(&held[i], floor); !still {
				d.recs = append(d.recs, held[i])
			}
		}
	}
	r.decisions = append(r.decisions, d)
	r.rows = append(r.rows, config.BuildSuppressions(onlySavingsPlans(d.recs), "preview", r.global, later(step.Attach, floor))...)
	return floor
}

func onlySavingsPlans(recs []config.RecommendationRecord) []config.RecommendationRecord {
	var out []config.RecommendationRecord
	for i := range recs {
		if isSavingsPlanRec(&recs[i]) {
			out = append(out, recs[i])
		}
	}
	return out
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// previewSums dates the plan with the Savings Plans delays and sums the steps
// that really buy.
func previewSums(sim []simStep, plan *config.PurchasePlan, now time.Time, global *config.GlobalConfig) (planPreviewSums, error) {
	if len(sim) != plan.RampSchedule.TotalSteps {
		return planPreviewSums{}, fmt.Errorf("plan preview sums: %d simulated steps for a %d-step ramp", len(sim), plan.RampSchedule.TotalSteps)
	}
	rule := newSPRule(sim, global)
	dates, err := config.PlannedStepDatesHeld(plan, now, rule.hold)
	if err != nil {
		return planPreviewSums{}, err
	}
	bought := slices.Clone(sim)
	for i := range bought {
		bought[i].Recs = rule.decisions[i].recs
	}
	out, err := sumPlanPreview(bought, dates, &plan.RampSchedule)
	for i := range out.Steps {
		d := rule.decisions[i]
		out.Steps[i].HiddenUntil, out.Steps[i].Delayed, out.Steps[i].HeldSPSkipped = d.hidden, d.delayed, d.skipped
	}
	return out, err
}

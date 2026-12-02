package api

import (
	"fmt"
	"slices"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// schedulerTick is how late the scheduler may notice a lapse; a hold that lapses
// within a tick of the retry deadline is called failed, not bought.
const schedulerTick = 24 * time.Hour

// spDecision is what the scheduler does with one step's recs once recent
// Savings Plans purchases hide some of them.
type spDecision struct {
	hidden  *time.Time
	reason  noPurchaseReason
	recs    []config.RecommendationRecord
	delayed bool
	skipped bool
}

// spRule replays the scheduler's suppression with the rows it would write
// (config.BuildSuppressions, matched like the scheduler's index). A step left
// with only hidden Savings Plans recs is delayed to the first lapse and buys the
// recs whose hold has lapsed; a step that still has a visible rec buys that and
// skips the hidden ones. The preview attaches at the exact instant a rule
// allows; the scheduler acts on a later tick, so each delayed step can lag the
// preview by up to a tick and the lag compounds along a chain of delays. The
// preview is never later. Amounts are unaffected.
type spRule struct {
	global    *config.GlobalConfig
	sim       []simStep
	rows      []config.PurchaseSuppression
	decisions []spDecision
	grace     int
	failed    bool
}

func newSPRule(sim []simStep, global *config.GlobalConfig, grace int) *spRule {
	return &spRule{global: global, sim: sim, grace: grace}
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

// split divides a step's recs into the visible ones and the held ones, and
// reports the earliest instant a held rec lapses.
func (r *spRule) split(step config.PlannedStep) (free, held []config.RecommendationRecord, first time.Time) {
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
	return free, held, first
}

// decide is the scheduler's choice for a step whose recs are not all visible.
func (r *spRule) decide(step config.PlannedStep, free, held []config.RecommendationRecord, first time.Time) (d spDecision, floor time.Time) {
	switch {
	case len(free) > 0:
		return spDecision{recs: free, hidden: &first, skipped: true}, time.Time{}
	case r.sim[step.Step-1].Baselined:
		return spDecision{hidden: &first, skipped: true}, time.Time{}
	case !first.Add(schedulerTick).Before(step.Next.AddDate(0, 0, r.grace)):
		r.failed = true
		return spDecision{hidden: &first, reason: reasonGraceDeadline}, time.Time{}
	}
	d = spDecision{hidden: &first, delayed: true}
	for i := range held {
		if _, still := r.lapse(&held[i], first); !still {
			d.recs = append(d.recs, held[i])
		}
	}
	return d, first
}

// hold is the callback of config.PlannedStepDatesHeld: it decides the step and
// returns the attach the step is delayed to (zero when it is not).
func (r *spRule) hold(step config.PlannedStep) time.Time {
	if r.failed {
		r.decisions = append(r.decisions, spDecision{reason: reasonStalled})
		return time.Time{}
	}
	free, held, first := r.split(step)
	d, floor := spDecision{recs: free}, time.Time{}
	if len(held) > 0 {
		d, floor = r.decide(step, free, held, first)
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
	providers, err := config.DerivePlanProviders(plan)
	if err != nil {
		return planPreviewSums{}, err
	}
	grace := 0
	for _, p := range providers {
		grace = max(grace, global.GracePeriodFor(p))
	}
	rule := newSPRule(sim, global, grace)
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
		if d.reason != reasonNone {
			out.Steps[i].NoPurchase = d.reason
		}
	}
	return out, err
}

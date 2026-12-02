package config

import (
	"errors"
	"fmt"
	"time"
)

// ErrPlanNotPlannable marks a plan whose step dates cannot be derived: it has
// already started, its dates are managed by hand, or its ramp is incomplete.
var ErrPlanNotPlannable = errors.New("plan step dates cannot be derived")

// PlannedStep is one step of a hypothetical plan: the earliest moment the
// scheduler's daily notification gate admits it (the real attach is in (Attach, Attach+1d] for
// steps on their grid date), the day it would buy it, and the plan date the
// scheduler holds for the step (NextExecutionDate: its retry deadline counts from it), all UTC.
type PlannedStep struct {
	Attach time.Time
	Date   time.Time
	Next   time.Time
	Step   int
}

// PlannedStepDates reports the scheduler's real dates for a plan as created at
// now, assuming each step completes on its date. Step 1 is dated like
// attachScheduledDate (max of NextExecutionDate and VetoWindowEnd(now)); step k
// after the completion of step k-1 at T is max(GetNextPurchaseDate, VetoWindowEnd(T)).
// The scheduler dates step 2 only notify days after step 1 (known issue, kept).
func PlannedStepDates(plan *PurchasePlan, now time.Time) ([]PlannedStep, error) {
	return PlannedStepDatesHeld(plan, now, nil)
}

// PlannedStepDatesHeld is PlannedStepDates where hold may delay a step: it gets
// each step's dates in order and returns the earliest attach that step may have
// (the zero time for none). A delayed step buys at max(its date, delayed attach
// plus the veto window), and the steps after it follow from that completion.
func PlannedStepDatesHeld(plan *PurchasePlan, now time.Time, hold func(PlannedStep) time.Time) ([]PlannedStep, error) {
	ramp := plan.RampSchedule
	if err := requirePlannable(plan); err != nil {
		return nil, err
	}
	ramp.StartDate = ramp.StartDate.UTC()
	notify := time.Duration(plan.NotificationDaysBefore) * 24 * time.Hour

	steps := make([]PlannedStep, ramp.TotalSteps)
	next := plan.NextExecutionDate.UTC()
	completed := now
	for i := range steps {
		if i > 0 {
			ramp.CurrentStep = i
			next = ramp.GetNextPurchaseDate()
		}
		date := next
		if end := plan.VetoWindowEnd(completed); date.Before(end) {
			date = end
		}
		attach := next.Add(-notify - 24*time.Hour)
		if attach.Before(completed) {
			attach = completed.UTC()
		}
		steps[i] = PlannedStep{Step: i + 1, Attach: attach, Date: date, Next: next}
		if hold != nil {
			if floor := hold(steps[i]); floor.After(attach) {
				steps[i].Attach = floor
				if end := plan.VetoWindowEnd(floor); date.Before(end) {
					steps[i].Date = end
				}
				date = steps[i].Date
			}
		}
		completed = date
	}
	return steps, nil
}

func requirePlannable(plan *PurchasePlan) error {
	ramp := plan.RampSchedule
	if err := plan.RequireVetoWindow(); err != nil {
		return err
	}
	switch {
	case plan.NextExecutionDate == nil:
		return fmt.Errorf("%w: plan has no next execution date", ErrPlanNotPlannable)
	case ramp.TotalSteps < 1:
		return fmt.Errorf("%w: ramp has no steps", ErrPlanNotPlannable)
	case ramp.StartDate.IsZero():
		return fmt.Errorf("%w: ramp has no start date", ErrPlanNotPlannable)
	case ramp.CurrentStep != 0 || ramp.DatesManaged:
		return fmt.Errorf("%w: plan is in progress or has managed dates", ErrPlanNotPlannable)
	case ramp.Type != "immediate" && ramp.StepIntervalDays < 1:
		return fmt.Errorf("%w: ramp has no step interval", ErrPlanNotPlannable)
	}
	return nil
}

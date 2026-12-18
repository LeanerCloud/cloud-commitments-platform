package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var datesNow = time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)

// planAtCreate mirrors what POST /api/plans stores: StartDate = now and create's first date.
func planAtCreate(now time.Time, ramp RampSchedule, notify int) *PurchasePlan {
	ramp.StartDate = now
	return &PurchasePlan{RampSchedule: ramp, NotificationDaysBefore: notify, NextExecutionDate: ramp.FirstExecutionDate(now)}
}

func offsets(t *testing.T, got []PlannedStep, now time.Time) []int {
	t.Helper()
	out := make([]int, len(got))
	for i, s := range got {
		out[i] = int(s.Date.Sub(now).Hours() / 24)
	}
	return out
}

func TestPlannedStepDates_PresetsMatchScheduler(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		preset string
		want   []int
		notify int
	}{
		{"immediate notify 3", "immediate", []int{3}, 3},
		{"weekly notify 3", "weekly-25pct", []int{7, 14, 21, 28}, 3},
		{"monthly notify 3", "monthly-10pct", []int{30, 60, 90, 120, 150, 180, 210, 240, 270, 300}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := PlannedStepDates(planAtCreate(datesNow, PresetRampSchedules[tc.preset], tc.notify), datesNow)
			require.NoError(t, err)
			assert.Equal(t, tc.want, offsets(t, got, datesNow))
			for i, s := range got {
				assert.Equal(t, i+1, s.Step)
			}
		})
	}
}

func TestPlannedStepDates_CustomIntervalAgainstNotify(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		want     []int
		interval int
		notify   int
	}{
		{"interval below notify", []int{3, 6, 9}, 2, 3},
		{"interval equals notify", []int{3, 6, 9}, 3, 3},
		{"interval barely above notify", []int{4, 8, 12}, 4, 3},
		{"interval above notify", []int{10, 20, 30}, 10, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ramp := RampSchedule{Type: "custom", PercentPerStep: 33, StepIntervalDays: tc.interval, TotalSteps: 3}
			got, err := PlannedStepDates(planAtCreate(datesNow, ramp, tc.notify), datesNow)
			require.NoError(t, err)
			assert.Equal(t, tc.want, offsets(t, got, datesNow))
		})
	}
}

func TestPlannedStepDates_AttachIsMaxOfNowAndDateMinusNotify(t *testing.T) {
	t.Parallel()
	got, err := PlannedStepDates(planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3), datesNow)
	require.NoError(t, err)
	assert.Equal(t, datesNow.AddDate(0, 0, 3), got[0].Attach, "gate admits at int(hours/24) <= notify")
	assert.Equal(t, datesNow.AddDate(0, 0, 10), got[1].Attach, "step 2 attaches a full interval after step 1")
	assert.Equal(t, datesNow.AddDate(0, 0, 17), got[2].Attach)

	got, err = PlannedStepDates(planAtCreate(datesNow, PresetRampSchedules["immediate"], 3), datesNow)
	require.NoError(t, err)
	assert.Equal(t, datesNow, got[0].Attach, "immediate attaches right away")

	ny, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	got, err = PlannedStepDates(planAtCreate(datesNow, PresetRampSchedules["immediate"], 3), datesNow.In(ny))
	require.NoError(t, err)
	assert.Equal(t, datesNow, got[0].Attach, "a local-zone clock still yields UTC")
	assert.Equal(t, time.UTC, got[0].Attach.Location())
}

func TestPlannedStepDates_MonthEndAndDST(t *testing.T) {
	t.Parallel()
	start := time.Date(2027, 1, 31, 23, 0, 0, 0, time.UTC)
	got, err := PlannedStepDates(planAtCreate(start, PresetRampSchedules["monthly-10pct"], 3), start)
	require.NoError(t, err)
	assert.Equal(t, start.AddDate(0, 0, 30), got[0].Date)
	assert.Equal(t, start.AddDate(0, 0, 60), got[1].Date)
	assert.Equal(t, start.AddDate(0, 0, 90), got[2].Date)

	ny, err := time.LoadLocation("America/New_York")
	require.NoError(t, err)
	local := time.Date(2027, 3, 1, 12, 0, 0, 0, ny)
	plan := planAtCreate(local.UTC(), PresetRampSchedules["monthly-10pct"], 3)
	plan.RampSchedule.StartDate = local
	inLocal := plan.NextExecutionDate.In(ny)
	plan.NextExecutionDate = &inLocal
	got, err = PlannedStepDates(plan, local)
	require.NoError(t, err)
	assert.Equal(t, local.UTC().AddDate(0, 0, 30), got[0].Date, "30 fixed days in UTC across the March DST change")
	assert.Equal(t, local.UTC().AddDate(0, 0, 60), got[1].Date, "a local-zone StartDate is read in UTC")
	assert.Equal(t, local.UTC().AddDate(0, 0, 90), got[2].Date)
	assert.Equal(t, time.UTC, got[0].Date.Location())
	assert.Equal(t, time.UTC, got[0].Attach.Location())
}

func TestPlannedStepDates_ClockIsInjected(t *testing.T) {
	t.Parallel()
	a, err := PlannedStepDates(planAtCreate(datesNow, PresetRampSchedules["immediate"], 3), datesNow)
	require.NoError(t, err)
	later := datesNow.AddDate(1, 0, 0)
	b, err := PlannedStepDates(planAtCreate(later, PresetRampSchedules["immediate"], 3), later)
	require.NoError(t, err)
	assert.Equal(t, datesNow.AddDate(0, 0, 3), a[0].Date)
	assert.Equal(t, later.AddDate(0, 0, 3), b[0].Date)
}

func TestPlannedStepDates_OnlyScheduleLengthAndInvalidInput(t *testing.T) {
	t.Parallel()
	got, err := PlannedStepDates(planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3), datesNow)
	require.NoError(t, err)
	assert.Len(t, got, 4, "no entry beyond TotalSteps")

	noNext := planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3)
	noNext.NextExecutionDate = nil
	noInterval := planAtCreate(datesNow, RampSchedule{Type: "custom", TotalSteps: 3}, 3)
	noInterval.NextExecutionDate = &datesNow
	noSteps := planAtCreate(datesNow, RampSchedule{Type: "weekly", StepIntervalDays: 7}, 3)
	managed := planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3)
	managed.RampSchedule.DatesManaged = true
	noVeto := planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 0)
	noStart := planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3)
	noStart.RampSchedule.StartDate = time.Time{}
	inProgress := planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3)
	inProgress.RampSchedule.CurrentStep = 1
	_, err = PlannedStepDates(noVeto, datesNow)
	assert.ErrorIs(t, err, ErrNoVetoWindow)
	for name, p := range map[string]*PurchasePlan{
		"no next date": noNext, "no interval": noInterval, "no steps": noSteps,
		"no start": noStart, "managed": managed, "in progress": inProgress,
	} {
		_, err := PlannedStepDates(p, datesNow)
		assert.ErrorIs(t, err, ErrPlanNotPlannable, name)
	}
}

func TestFirstExecutionDate(t *testing.T) {
	t.Parallel()
	imm := RampSchedule{Type: "immediate"}
	assert.Equal(t, datesNow.AddDate(0, 0, 1), *imm.FirstExecutionDate(datesNow))
	wk := RampSchedule{Type: "weekly", StepIntervalDays: 7}
	assert.Equal(t, datesNow.AddDate(0, 0, 7), *wk.FirstExecutionDate(datesNow))
	assert.Nil(t, (&RampSchedule{Type: "custom"}).FirstExecutionDate(datesNow))
}

func TestPlannedStepDatesHeld_DelayShiftsLaterSteps(t *testing.T) {
	t.Parallel()
	plan := planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3)
	hold := func(s PlannedStep) time.Time {
		if s.Step == 2 {
			return datesNow.Add(20 * 24 * time.Hour)
		}
		return time.Time{}
	}
	got, err := PlannedStepDatesHeld(plan, datesNow, hold)
	require.NoError(t, err)
	// step 2 attaches on day 20 and buys 3 days later; steps 3 and 4 then follow their completion
	assert.Equal(t, []int{7, 23, 26, 29}, offsets(t, got, datesNow))
	assert.Equal(t, datesNow.Add(20*24*time.Hour), got[1].Attach)
}

func TestPlannedStepDatesHeld_EarlierFloorChangesNothing(t *testing.T) {
	t.Parallel()
	plan := planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3)
	got, err := PlannedStepDatesHeld(plan, datesNow, func(PlannedStep) time.Time { return datesNow })
	require.NoError(t, err)
	assert.Equal(t, []int{7, 14, 21, 28}, offsets(t, got, datesNow))
}

func TestPlannedStepDates_NextIsTheSchedulersPlanDate(t *testing.T) {
	t.Parallel()
	got, err := PlannedStepDates(planAtCreate(datesNow, PresetRampSchedules["weekly-25pct"], 3), datesNow)
	require.NoError(t, err)
	next := make([]int, len(got))
	for i, s := range got {
		next[i] = int(s.Next.Sub(datesNow).Hours() / 24)
	}
	assert.Equal(t, []int{7, 14, 21, 28}, next)
}

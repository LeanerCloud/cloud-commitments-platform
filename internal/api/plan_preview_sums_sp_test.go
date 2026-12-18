package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var spNow = time.Date(2026, 12, 2, 10, 30, 0, 0, time.UTC)

func sumsPlan(preset string) *config.PurchasePlan {
	ramp := config.PresetRampSchedules[preset]
	ramp.StartDate = spNow
	svc := map[string]config.ServiceConfig{"aws:savings-plans-compute": {Provider: "aws", Service: "savings-plans-compute", Enabled: true}}
	return &config.PurchasePlan{Services: svc, RampSchedule: ramp, NotificationDaysBefore: 3, NextExecutionDate: ramp.FirstExecutionDate(spNow)}
}

func spRec() config.RecommendationRecord {
	return sumRec("aws", "savings-plans-compute", 10, fp(100), fp(60), 0, "USD")
}

func spSteps(n int, recs ...config.RecommendationRecord) []simStep {
	steps := make([]simStep, n)
	for i := range steps {
		steps[i] = buyStep(i+1, recs...)
	}
	return steps
}

func spRun(t *testing.T, preset string, sim []simStep, grace map[string]int) planPreviewSums {
	t.Helper()
	out, err := previewSums(sim, sumsPlan(preset), spNow, &config.GlobalConfig{GracePeriodDays: grace})
	require.NoError(t, err)
	return out
}

func offsetDays(ts []planPreviewStepSums, pick func(planPreviewStepSums) *time.Time) []int {
	out := make([]int, len(ts))
	for i, s := range ts {
		if p := pick(s); p != nil {
			out[i] = int(p.Sub(spNow).Hours() / 24)
		} else {
			out[i] = -1
		}
	}
	return out
}

func dateDays(out planPreviewSums) []int {
	return offsetDays(out.Steps, func(s planPreviewStepSums) *time.Time { return &s.Date })
}

func hiddenDays(out planPreviewSums) []int {
	return offsetDays(out.Steps, func(s planPreviewStepSums) *time.Time { return s.HiddenUntil })
}

func savingsOf(out planPreviewSums) []float64 {
	s := make([]float64, len(out.Steps))
	for i, st := range out.Steps {
		s[i] = *st.MonthlySavings
	}
	return s
}

// weekly notify 3, no suppression: dates +7 +14 +21 +28, attach +3 +10 +17 +24.
func TestPreviewSums_SPWeeklyDelaysEveryStepNotSkips(t *testing.T) {
	cases := []struct {
		name   string
		dates  []int
		hidden []int
		grace  int
	}{
		{name: "grace 0 never hides", grace: 0, dates: []int{7, 14, 21, 28}, hidden: []int{-1, -1, -1, -1}},
		{name: "grace 7 lapses on step 2 attach", grace: 7, dates: []int{7, 14, 21, 28}, hidden: []int{-1, -1, -1, -1}},
		// attach 3 + 10 = 13: step 2 attaches at 13 and buys at 16; its attach 13 + 10 = 23 holds step 3 to 23 (buys 26), then step 4 to 33 (buys 36).
		{name: "grace 10", grace: 10, dates: []int{7, 16, 26, 36}, hidden: []int{-1, 13, 23, 33}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := spRun(t, "weekly-25pct", spSteps(4, spRec()), map[string]int{"aws": c.grace})
			assert.Equal(t, c.dates, dateDays(out))
			assert.Equal(t, c.hidden, hiddenDays(out))
			assert.Equal(t, []float64{10, 20, 30, 40}, savingsOf(out))
			for i, s := range out.Steps {
				assert.Equal(t, reasonNone, s.NoPurchase)
				assert.Len(t, s.Bought, 1)
				assert.Equal(t, c.grace > 7 && i > 0, s.Delayed)
				assert.False(t, s.HeldSPSkipped)
				if s.Delayed {
					assert.Equal(t, s.HiddenUntil.Add(3*24*time.Hour), s.Date) // buys at the first instant the veto window allows
				}
			}
		})
	}
}

// monthly notify 3: dates +30 +60 +90 +120, attach +26 +56 +86 +116.
func TestPreviewSums_SPMonthly(t *testing.T) {
	for g, want := range map[int][]int{
		7:  {30, 60, 90, 120}, // step 1 hold ends at 33, clear of step 2's attach at 56
		30: {30, 60, 90, 120}, // step 1 hold ends at 56, equal to step 2's attach at 56
		// attach 26 + 35 = 61 holds step 2 to 61 (buys 64), then 96 (99), then 131 (134)
		35: {30, 64, 99, 134},
	} {
		t.Run(fmt.Sprintf("grace %d", g), func(t *testing.T) {
			out := spRun(t, "monthly-10pct", spSteps(10, spRec()), map[string]int{"aws": g})
			assert.Equal(t, want, dateDays(out)[:4])
		})
	}
}

func TestPreviewSums_SPGraceBoundaryBuysOnTheDay(t *testing.T) {
	// grace 7: attach 3 + 7 = 10 equals step 2's attach, so it is not held
	out := spRun(t, "weekly-25pct", spSteps(4, spRec()), map[string]int{"aws": 7})
	assert.Equal(t, []int{7, 14}, dateDays(out)[:2])
	assert.Equal(t, []int{-1, -1}, hiddenDays(out)[:2])
}

func TestPreviewSums_SPUnsetGraceDefaultsToSeven(t *testing.T) {
	out := spRun(t, "weekly-25pct", spSteps(4, spRec()), nil)
	assert.Equal(t, []int{7, 14, 21, 28}, dateDays(out))
}

func TestPreviewSums_SPStepWithOtherRecsSkipsTheHeldOnes(t *testing.T) {
	rds := okRec(5, 50, 30, 0)
	out := spRun(t, "weekly-25pct", spSteps(4, rds, spRec()), map[string]int{"aws": 30})
	assert.Equal(t, []int{7, 14, 21, 28}, dateDays(out))
	assert.Equal(t, []int{-1, 33, 33, 33}, hiddenDays(out))
	assert.Equal(t, []float64{15, 20, 25, 30}, savingsOf(out))
	assert.Len(t, out.Steps[1].Bought, 1)
	assert.True(t, out.Steps[1].HeldSPSkipped)
	assert.False(t, out.Steps[1].Delayed)
}

func TestPreviewSums_SPSkipReportsEarliestLapse(t *testing.T) {
	az := sumRec("azure", "savings-plans-compute", 1, fp(10), fp(5), 0, "USD")
	out := spRun(t, "weekly-25pct", spSteps(4, okRec(5, 50, 30, 0), spRec(), az), map[string]int{"aws": 10, "azure": 30})
	assert.Equal(t, []int{-1, 13}, hiddenDays(out)[:2])
}

func TestPreviewSums_NonSPPlanIsUntouched(t *testing.T) {
	out := spRun(t, "weekly-25pct", spSteps(4, okRec(5, 50, 30, 0)), map[string]int{"aws": 30})
	assert.Equal(t, []int{7, 14, 21, 28}, dateDays(out))
	assert.Equal(t, []int{-1, -1, -1, -1}, hiddenDays(out))
}

func TestPreviewSums_SPGraceIsPerProvider(t *testing.T) {
	az := sumRec("azure", "savings-plans-compute", 10, fp(100), fp(60), 0, "USD")
	out := spRun(t, "weekly-25pct", spSteps(4, az), map[string]int{"aws": 7, "azure": 30})
	assert.Equal(t, []int{-1, 33}, hiddenDays(out)[:2])
}

func TestPreviewSums_SPHeldRecsReturnAtDifferentTimes(t *testing.T) {
	az := sumRec("azure", "savings-plans-compute", 1, fp(10), fp(5), 0, "USD")
	out := spRun(t, "weekly-25pct", spSteps(4, spRec(), az), map[string]int{"aws": 10, "azure": 30})
	// step 2 attaches when the aws rec returns (13) and buys only it; the azure rec stays hidden until 33
	assert.Equal(t, []int{7, 16}, dateDays(out)[:2])
	assert.Equal(t, 13, hiddenDays(out)[1])
	assert.Len(t, out.Steps[1].Bought, 1)
	assert.Equal(t, 21.0, *out.Steps[1].MonthlySavings) // 11 + 10
}

func TestPreviewSums_SPKeyedPerAccount(t *testing.T) {
	a, b := spRec(), spRec()
	acctA, acctB := "acct-A", "acct-B"
	a.CloudAccountID, b.CloudAccountID = &acctA, &acctB
	sim := []simStep{buyStep(1, a), buyStep(2, b), buyStep(3, a), buyStep(4, b)}
	out := spRun(t, "weekly-25pct", sim, map[string]int{"aws": 10})
	assert.Equal(t, []int{7, 14, 21, 28}, dateDays(out))
}

func TestPreviewSums_SPRejectsStepCountMismatch(t *testing.T) {
	_, err := previewSums(spSteps(3, spRec()), sumsPlan("weekly-25pct"), spNow, &config.GlobalConfig{})
	require.Error(t, err)
}

func TestPreviewSums_SPHoldIsPerVariant(t *testing.T) {
	a, b := spRec(), spRec()
	a.AvailabilityZone, b.AvailabilityZone = "zone-a", "zone-b"
	sim := []simStep{buyStep(1, a), buyStep(2, b), buyStep(3, a), buyStep(4, b)}
	out := spRun(t, "weekly-25pct", sim, map[string]int{"aws": 10})
	assert.Equal(t, []int{7, 14, 21, 28}, dateDays(out))
	assert.Equal(t, []int{-1, -1, -1, -1}, hiddenDays(out))
}

func TestPreviewSums_SPHoldPastTheRetryDeadlineFailsTheStepAndStallsTheRest(t *testing.T) {
	// grace 30: step 2 lapses at 33 (deadline 14+30) and buys at 36; step 3 would lapse at 63 but its deadline is 21+30
	out := spRun(t, "weekly-25pct", spSteps(4, spRec()), map[string]int{"aws": 30})
	assert.Equal(t, []int{7, 36}, dateDays(out)[:2])
	assert.Equal(t, []int{-1, 33, 63, -1}, hiddenDays(out))
	assert.Equal(t, []float64{10, 20, 20, 20}, savingsOf(out))
	assert.Equal(t, []noPurchaseReason{reasonNone, reasonNone, reasonGraceDeadline, reasonStalled},
		[]noPurchaseReason{out.Steps[0].NoPurchase, out.Steps[1].NoPurchase, out.Steps[2].NoPurchase, out.Steps[3].NoPurchase})
	assert.Empty(t, out.Steps[2].Bought)
	assert.Empty(t, out.Steps[3].Bought)
	assert.False(t, out.Steps[2].Delayed)
}

func TestPreviewSums_SPHoldWithinATickOfTheDeadlineFails(t *testing.T) {
	// weekly: step 3 lapses at 3+2g against a deadline of 21+g, so g=16 clears it by two days and g=17 by under one day
	out := spRun(t, "weekly-25pct", spSteps(4, spRec()), map[string]int{"aws": 16})
	assert.Equal(t, reasonNone, out.Steps[2].NoPurchase)
	out = spRun(t, "weekly-25pct", spSteps(4, spRec()), map[string]int{"aws": 17})
	assert.Equal(t, reasonGraceDeadline, out.Steps[2].NoPurchase)
}

func TestPreviewSums_SPHeldWithCountTargetsMetIsATargetMetSkip(t *testing.T) {
	rds := okRec(5, 50, 30, 0)
	sim := []simStep{buyStep(1, rds, spRec()), buyStep(2, rds, spRec()), buyStep(3, spRec()), buyStep(4, rds, spRec())}
	for i := range sim {
		sim[i].Baselined = true
	}
	out := spRun(t, "weekly-25pct", sim, map[string]int{"aws": 30})
	assert.Equal(t, []int{7, 14, 21, 28}, dateDays(out))
	assert.Equal(t, reasonTargetMet, out.Steps[2].NoPurchase)
	assert.False(t, out.Steps[2].Delayed)
	assert.Equal(t, []float64{15, 20, 20, 25}, savingsOf(out))
}

func TestPreviewSums_SPRetryDeadlineUsesTheLongestGraceOfThePlansProviders(t *testing.T) {
	plan := sumsPlan("weekly-25pct")
	plan.Services["azure:compute"] = config.ServiceConfig{Provider: "azure", Service: "compute", Enabled: true}
	out, err := previewSums(spSteps(4, spRec()), plan, spNow, &config.GlobalConfig{GracePeriodDays: map[string]int{"aws": 16, "azure": 0}})
	require.NoError(t, err)
	assert.Equal(t, reasonNone, out.Steps[2].NoPurchase)
}

func TestPreviewSums_SPRetryDeadlineIgnoresDisabledProviders(t *testing.T) {
	plan := sumsPlan("weekly-25pct")
	plan.Services["azure:compute"] = config.ServiceConfig{Provider: "azure", Service: "compute", Enabled: false}
	out, err := previewSums(spSteps(4, spRec()), plan, spNow, &config.GlobalConfig{GracePeriodDays: map[string]int{"aws": 17, "azure": 30}})
	require.NoError(t, err)
	assert.Equal(t, reasonGraceDeadline, out.Steps[2].NoPurchase)
}

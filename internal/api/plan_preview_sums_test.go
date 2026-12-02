package api

import (
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/planstep"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func fp(v float64) *float64 { return &v }

func day(d int) time.Time { return time.Date(2027, 1, d, 0, 0, 0, 0, time.UTC) }

func sumRec(provider, service string, savings float64, od, mc *float64, upfront float64, cur string) config.RecommendationRecord {
	return config.RecommendationRecord{Provider: provider, Service: service, Term: 1, Count: 1, Savings: savings,
		OnDemandCost: od, MonthlyCost: mc, UpfrontCost: upfront, CommitmentCurrency: cur}
}

func okRec(savings, od, mc, upfront float64) config.RecommendationRecord {
	return sumRec("aws", "rds", savings, fp(od), fp(mc), upfront, "USD")
}

func buyStep(n int, recs ...config.RecommendationRecord) simStep {
	return simStep{Step: n, Recs: recs, Outcome: simBuy}
}

func plainDates(n int) []config.PlannedStep {
	d := make([]config.PlannedStep, n)
	for i := range d {
		d[i] = config.PlannedStep{Step: i + 1, Date: day(i + 1), Attach: day(i + 1)}
	}
	return d
}

func weeklyRamp(steps int) *config.RampSchedule {
	return &config.RampSchedule{Type: "weekly", TotalSteps: steps, PercentPerStep: 100 / float64(steps)}
}

func sum(t *testing.T, sim []simStep, dates []config.PlannedStep, _ map[string]int) planPreviewSums {
	t.Helper()
	out, err := sumPlanPreview(sim, dates, weeklyRamp(len(sim)))
	require.NoError(t, err)
	return out
}

func TestSumPlanPreview_OKCumulativeAcrossFourSteps(t *testing.T) {
	// two recs alternate: A = savings 10, od 100, mc 60, upfront 120 (term 1: 10/month); B = 20, 200, 120, 0.
	a, b := okRec(10, 100, 60, 120), okRec(20, 200, 120, 0)
	out := sum(t, []simStep{buyStep(1, a), buyStep(2, b), buyStep(3, a), buyStep(4, b)}, plainDates(4), nil)
	require.Equal(t, amountOK, out.Status)
	assert.Equal(t, "USD", out.Currency)
	wantSavings := []float64{10, 30, 40, 60}
	wantOD := []float64{100, 300, 400, 600}
	wantCommit := []float64{70, 190, 260, 380} // sum of mc + upfront/12 = 60+10, 120, 60+10, 120
	wantUpfront := []float64{120, 120, 240, 240}
	wantStepTotal := []float64{840, 1440, 840, 1440} // upfront + mc*12
	for i, s := range out.Steps {
		assert.Equal(t, wantSavings[i], *s.MonthlySavings, "savings %d", i)
		assert.Equal(t, wantOD[i], *s.OnDemandMonthly, "od %d", i)
		assert.Equal(t, wantCommit[i], *s.CommitmentMonthly, "commit %d", i)
		assert.Equal(t, wantUpfront[i], *s.Upfront, "upfront %d", i)
		assert.Equal(t, wantStepTotal[i], *s.StepCommitmentTotal, "step total %d", i)
		assert.Equal(t, float64(25*(i+1)), s.CumPercent)
		assert.Equal(t, day(i+1), s.Date)
		assert.Equal(t, reasonNone, s.NoPurchase)
	}
}

func TestSumPlanPreview_IncompletePricing(t *testing.T) {
	cases := map[string]config.RecommendationRecord{
		"aws without on-demand":        sumRec("aws", "rds", 10, nil, fp(60), 0, "USD"),
		"aws zero on-demand":           sumRec("aws", "rds", 10, fp(0), fp(60), 0, "USD"),
		"non-aws without monthly cost": sumRec("azure", "vm", 10, fp(100), nil, 0, "USD"),
		"aws without monthly cost":     sumRec("aws", "rds", 10, fp(100), nil, 0, "USD"),
	}
	for name, bad := range cases {
		t.Run(name, func(t *testing.T) {
			out := sum(t, []simStep{buyStep(1, okRec(1, 10, 5, 0)), buyStep(2, bad)}, plainDates(2), nil)
			assert.Equal(t, amountIncompletePricing, out.Status)
			for _, s := range out.Steps {
				assert.Nil(t, s.MonthlySavings)
				assert.Nil(t, s.StepCommitmentTotal)
			}
		})
	}
}

func TestSumPlanPreview_NonAWSReconstructsOnlyWithMonthlyCost(t *testing.T) {
	rec := sumRec("azure", "vm", 10, nil, fp(60), 120, "USD")
	out := sum(t, []simStep{buyStep(1, rec)}, plainDates(1), nil)
	require.Equal(t, amountOK, out.Status)
	assert.Equal(t, 80.0, *out.Steps[0].OnDemandMonthly) // 60 + 10 + 120/12
}

func TestSumPlanPreview_Currency(t *testing.T) {
	eur := sumRec("aws", "rds", 1, fp(10), fp(5), 0, " eur ")
	t.Run("one code any case", func(t *testing.T) {
		out := sum(t, []simStep{buyStep(1, eur), buyStep(2, okRec(1, 10, 5, 0))}, plainDates(2), nil)
		assert.Equal(t, amountMixedCurrency, out.Status)
		assert.Empty(t, out.Currency)
		assert.Nil(t, out.Steps[1].Upfront)
	})
	t.Run("same code differing case", func(t *testing.T) {
		low := okRec(1, 10, 5, 0)
		low.CommitmentCurrency = "usd"
		out := sum(t, []simStep{buyStep(1, low), buyStep(2, okRec(1, 10, 5, 0))}, plainDates(2), nil)
		assert.Equal(t, amountOK, out.Status)
		assert.Equal(t, "USD", out.Currency)
	})
	t.Run("empty code", func(t *testing.T) {
		none := okRec(1, 10, 5, 0)
		none.CommitmentCurrency = ""
		out := sum(t, []simStep{buyStep(1, okRec(1, 10, 5, 0)), buyStep(2, none)}, plainDates(2), nil)
		assert.Equal(t, amountUnknownCurrency, out.Status)
		assert.Nil(t, out.Steps[0].MonthlySavings)
	})
}

func TestSumPlanPreview_NoRecommendationsWhenStepOneNoMatch(t *testing.T) {
	out := sum(t, []simStep{{Step: 1, Outcome: simNoMatch}, {Step: 2, Outcome: simNoMatch}}, plainDates(2), nil)
	assert.Equal(t, amountNoRecommendations, out.Status)
	assert.Nil(t, out.Steps[0].MonthlySavings)
	assert.Equal(t, reasonTargetMet, out.Steps[1].NoPurchase)
}

func TestSumPlanPreview_FloorCaseIsOKWithZeros(t *testing.T) {
	out := sum(t, []simStep{{Step: 1, Outcome: simTargetMet}, {Step: 2, Outcome: simTargetMet}}, plainDates(2), nil)
	require.Equal(t, amountOK, out.Status)
	assert.Empty(t, out.Currency)
	for _, s := range out.Steps {
		assert.Equal(t, 0.0, *s.MonthlySavings)
		assert.Equal(t, 0.0, *s.StepCommitmentTotal)
		assert.Equal(t, reasonTargetMet, s.NoPurchase)
	}
}

func TestSumPlanPreview_NonFiniteMoneyIsAnError(t *testing.T) {
	_, err := sumPlanPreview([]simStep{buyStep(1, okRec(math.NaN(), 10, 5, 0))}, plainDates(1), weeklyRamp(1))
	require.Error(t, err)
	_, err = sumPlanPreview([]simStep{buyStep(1, okRec(1, math.Inf(1), 5, 0))}, plainDates(1), weeklyRamp(1))
	require.Error(t, err)
}

func TestSumPlanPreview_NoRecommendationsOnlyWhenStepOneNoMatch(t *testing.T) {
	noMatch := simStep{Step: 1, Outcome: simNoMatch}
	out := sum(t, []simStep{noMatch, buyStep(2, okRec(1, 10, 5, 0))}, plainDates(2), nil)
	assert.Equal(t, amountNoRecommendations, out.Status)
	assert.Nil(t, out.Steps[1].MonthlySavings)
	out = sum(t, []simStep{buyStep(1, okRec(1, 10, 5, 0)), {Step: 2, Outcome: simNoMatch}}, plainDates(2), nil)
	assert.Equal(t, amountOK, out.Status)
	assert.Equal(t, 1.0, *out.Steps[1].MonthlySavings)
}

func TestSumPlanPreview_StatusPrecedence(t *testing.T) {
	noPrice := sumRec("aws", "rds", 1, nil, fp(5), 0, "USD")
	noCur := okRec(1, 10, 5, 0)
	noCur.CommitmentCurrency = ""
	eur := okRec(1, 10, 5, 0)
	eur.CommitmentCurrency = "EUR"
	noMatch := simStep{Step: 1, Outcome: simNoMatch}
	cases := []struct {
		name string
		want planAmountStatus
		sim  []simStep
	}{
		{name: "incomplete over unknown", sim: []simStep{buyStep(1, noPrice, noCur)}, want: amountIncompletePricing},
		{name: "unknown over mixed", sim: []simStep{buyStep(1, noCur, eur, okRec(1, 10, 5, 0))}, want: amountUnknownCurrency},
		{name: "incomplete over mixed", sim: []simStep{buyStep(1, noPrice, eur, okRec(1, 10, 5, 0))}, want: amountIncompletePricing},
		{name: "no recommendations over incomplete", sim: []simStep{noMatch, buyStep(2, noPrice)}, want: amountNoRecommendations},
		{name: "no recommendations over unknown", sim: []simStep{noMatch, buyStep(2, noCur)}, want: amountNoRecommendations},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, sum(t, c.sim, plainDates(len(c.sim)), nil).Status)
		})
	}
}

func TestSumPlanPreview_TargetMetStepCarriesStateForward(t *testing.T) {
	out := sum(t, []simStep{buyStep(1, okRec(10, 100, 60, 120)), {Step: 2, Outcome: simTargetMet}, buyStep(3, okRec(20, 200, 120, 0))}, plainDates(3), nil)
	s := out.Steps
	assert.Equal(t, 10.0, *s[1].MonthlySavings)
	assert.Equal(t, 70.0, *s[1].CommitmentMonthly)
	assert.Equal(t, 120.0, *s[1].Upfront)
	assert.Equal(t, 0.0, *s[1].StepCommitmentTotal)
	assert.Equal(t, reasonTargetMet, s[1].NoPurchase)
	assert.Equal(t, 30.0, *s[2].MonthlySavings)
}

func TestSumPlanPreview_CentsRounding(t *testing.T) {
	// 0.004 + 0.004 = 0.008 rounds to 0.01 once at the end; rounding each rec first would give 0.00
	a := okRec(0.004, 1.004, 1, 0)
	b := okRec(0.004, 1.004, 1, 0)
	out := sum(t, []simStep{buyStep(1, a, b)}, plainDates(1), nil)
	assert.Equal(t, 0.01, *out.Steps[0].MonthlySavings)
	assert.Equal(t, 2.01, *out.Steps[0].OnDemandMonthly)
	assert.Equal(t, 2.0, *out.Steps[0].CommitmentMonthly)
}

func TestSumPlanPreview_RejectsMismatchedDates(t *testing.T) {
	_, err := sumPlanPreview([]simStep{buyStep(1)}, plainDates(2), weeklyRamp(1))
	require.Error(t, err)
}

func TestPlanAmountStatusFor(t *testing.T) {
	st, ok := planAmountStatusFor(fmt.Errorf("step 2: %w", planstep.ErrBoundPlanMissingBinding))
	assert.True(t, ok)
	assert.Equal(t, amountUnsupported, st)
	st, ok = planAmountStatusFor(fmt.Errorf("x: %w", config.ErrRampLedgerUntrusted))
	assert.True(t, ok)
	assert.Equal(t, amountUnsupported, st)
	for _, e := range []error{errPlanPreviewInProgress, config.ErrPlanNotPlannable, config.ErrNoVetoWindow} {
		st, ok = planAmountStatusFor(fmt.Errorf("x: %w", e))
		assert.True(t, ok, e)
		assert.Equal(t, amountUnsupported, st)
	}
	_, ok = planAmountStatusFor(errors.New("db down"))
	assert.False(t, ok)
}

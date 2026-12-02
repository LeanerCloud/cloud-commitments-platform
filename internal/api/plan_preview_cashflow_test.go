package api

import (
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ymd(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// cfSums builds ok-status sums with one bought rec group per date.
func cfSums(t *testing.T, dates []time.Time, groups ...[]config.RecommendationRecord) planPreviewSums {
	t.Helper()
	sim := make([]simStep, len(groups))
	planned := make([]config.PlannedStep, len(groups))
	for i, g := range groups {
		sim[i] = buyStep(i+1, g...)
		planned[i] = config.PlannedStep{Step: i + 1, Date: dates[i], Attach: dates[i]}
	}
	out, err := sumPlanPreview(sim, planned, weeklyRamp(len(sim)))
	require.NoError(t, err)
	require.Equal(t, amountOK, out.Status)
	return out
}

func rec(od, mc, upfront float64, term int) config.RecommendationRecord {
	r := okRec(od-mc, od, mc, upfront)
	r.Term = term
	return r
}

var jan1 = ymd(2027, time.January, 1)

func TestCashFlow_NoUpfrontPositiveBreaksEvenAtStepOne(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(300, 200, 0, 1)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, jan1, *cf.BreakEven)
}

func TestCashFlow_NoUpfrontNonPositiveIsNull(t *testing.T) {
	for _, mc := range []float64{300, 350} {
		cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(300, mc, 0, 1)}))
		assert.Nil(t, cf.BreakEven, "recurring %v", mc)
	}
}

func TestCashFlow_AllUpfrontOneYearIsFourMonths(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(300, 0, 1200, 1)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.May, 1), *cf.BreakEven)
}

func TestCashFlow_PartialUpfront(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(400, 200, 600, 1)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.April, 1), *cf.BreakEven)
}

func TestCashFlow_PartMonthRoundsUp(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(500, 0, 1200, 1)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.April, 1), *cf.BreakEven)
}

func TestCashFlow_BreakEvenOnTermEndCounts(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(100, 0, 1200, 1)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2028, time.January, 1), *cf.BreakEven)
}

func TestCashFlow_NeverPositiveWithinTermIsNull(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(90, 0, 1200, 1)}))
	assert.Nil(t, cf.BreakEven)
}

func TestCashFlow_StaggeredCountsFromEachPurchaseDate(t *testing.T) {
	// A pays 1200 on Jan 1 and saves 300/month; B pays 400 on Mar 1 and saves 100/month.
	// May 1: A is at 0, B is at -400+2*100 = -200. Jun 1: 300 + (-400+300) = 200.
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.March, 1)},
		[]config.RecommendationRecord{rec(300, 0, 1200, 1)}, []config.RecommendationRecord{rec(100, 0, 400, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.June, 1), *cf.BreakEven)
}

func TestCashFlow_LaterUpfrontMovesBreakEvenPastIt(t *testing.T) {
	// Net is 0 on Jan 1 but step 2 pays 500 on Feb 1: Mar 1 is -100, Apr 1 is 300-100 = 200 and stays up.
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.February, 1)},
		[]config.RecommendationRecord{rec(200, 100, 0, 1)}, []config.RecommendationRecord{rec(200, 0, 500, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.April, 1), *cf.BreakEven)
}

func TestCashFlow_BigLaterPurchaseDefersBreakEven(t *testing.T) {
	// A (1200, 300/mo) touches 0 on May 1 but B pays 3000 on Jul 1; the net stays >= 0 from Nov 1: 600k - 6000 = 0 at k = 10.
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.July, 1)},
		[]config.RecommendationRecord{rec(300, 0, 1200, 1)}, []config.RecommendationRecord{rec(300, 0, 3000, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.November, 1), *cf.BreakEven)
}

func TestCashFlow_NegativeAtGridEndIsNull(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.December, 1)},
		[]config.RecommendationRecord{rec(300, 0, 1200, 1)}, []config.RecommendationRecord{rec(100, 0, 50000, 1)})
	assert.Nil(t, cashFlowFor(sums).BreakEven)
}

func TestCashFlow_NoUpfrontLossThenGainNeedsRunningNet(t *testing.T) {
	// A loses 100/mo from Jan 1, B gains 150/mo from Mar 1: net is -200 on Mar 1 and first reaches 0 on Jul 1.
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.March, 1)},
		[]config.RecommendationRecord{rec(100, 200, 0, 1)}, []config.RecommendationRecord{rec(400, 250, 0, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.July, 1), *cf.BreakEven)
}

func TestCashFlow_BreakEvenAfterOneYearTermEnds(t *testing.T) {
	// 3y: 3000 upfront, 100/mo. 1y: no upfront, 100/mo but only for 12 months. 100k + 1200 >= 3000 at k = 18.
	sums := cfSums(t, []time.Time{jan1},
		[]config.RecommendationRecord{rec(100, 0, 3000, 3), rec(100, 0, 0, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2028, time.July, 1), *cf.BreakEven)
}

func TestCashFlow_MidMonthPurchaseCountsOnlyWholeMonths(t *testing.T) {
	// A (100 upfront, +100/mo) breaks even on Feb 1; B (Jan 20, no upfront, -100/mo) has no whole month by then.
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.January, 20)},
		[]config.RecommendationRecord{rec(100, 0, 100, 1)}, []config.RecommendationRecord{rec(100, 200, 0, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.February, 1), *cf.BreakEven)
}

func TestCashFlow_CentsRoundingDecidesBreakEven(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(100.10, 0, 1201.20, 1)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2028, time.January, 1), *cf.BreakEven)
}

func TestCashFlow_RecurringRoundedToCents(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(1, 0.1, 0, 1), rec(1, 0.2, 0, 1)}))
	assert.Equal(t, 0.3, *cf.Steps[0].RecurringMonthly)
}

func TestCashFlow_StepFiguresExcludeExpiredCommitments(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1, ymd(2028, time.February, 1)},
		[]config.RecommendationRecord{rec(300, 100, 0, 1)}, []config.RecommendationRecord{rec(300, 50, 0, 1)})
	cf := cashFlowFor(sums)
	assert.InDelta(t, 100, *cf.Steps[0].RecurringMonthly, 1e-9)
	assert.InDelta(t, 50, *cf.Steps[1].RecurringMonthly, 1e-9, "the step 1 rec ended Jan 1 2028")
	assert.Equal(t, ymd(2029, time.February, 1), *cf.Steps[1].FirstExpiry)
	assert.Equal(t, ymd(2028, time.January, 1), *cf.FirstExpiry)
}

func TestCashFlow_MixedTermsFirstExpiry(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.February, 1)},
		[]config.RecommendationRecord{rec(300, 200, 0, 3)}, []config.RecommendationRecord{rec(300, 200, 0, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.FirstExpiry)
	assert.Equal(t, ymd(2028, time.February, 1), *cf.FirstExpiry)
	require.NotNil(t, cf.Steps[0].FirstExpiry)
	assert.Equal(t, ymd(2030, time.January, 1), *cf.Steps[0].FirstExpiry, "after step 1 only the 3-year rec is held")
	assert.Equal(t, ymd(2028, time.February, 1), *cf.Steps[1].FirstExpiry)
}

func TestCashFlow_RecurringIsCumulativeMonthlyCost(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.February, 1)},
		[]config.RecommendationRecord{rec(300, 200, 1200, 1), rec(100, 50, 0, 1)}, []config.RecommendationRecord{rec(100, 25, 0, 1)})
	cf := cashFlowFor(sums)
	assert.InDelta(t, 250, *cf.Steps[0].RecurringMonthly, 1e-9)
	assert.InDelta(t, 275, *cf.Steps[1].RecurringMonthly, 1e-9)
}

func TestCashFlow_DelayedStepUsesItsDelayedDate(t *testing.T) {
	delayed := ymd(2027, time.March, 10)
	sums := cfSums(t, []time.Time{jan1, delayed},
		[]config.RecommendationRecord{rec(300, 0, 1200, 3)}, []config.RecommendationRecord{rec(100, 0, 400, 1)})
	sums.Steps[1].Delayed = true
	cf := cashFlowFor(sums)
	assert.Equal(t, ymd(2028, time.March, 10), *cf.Steps[1].FirstExpiry, "step 2 is a 1-year term from its delayed date")
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.June, 1), *cf.BreakEven, "Jun 1: A 300, B -400+2*100 = -200 (2 whole months from Mar 10); May 1 is -300")
}

func TestCashFlow_NoPurchaseStepsAddNothing(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1, ymd(2027, time.February, 1), ymd(2027, time.March, 1)},
		[]config.RecommendationRecord{rec(300, 0, 1200, 1)}, nil, []config.RecommendationRecord{rec(900, 0, 9000, 1)})
	sums.Steps[1].NoPurchase = reasonTargetMet
	sums.Steps[2].NoPurchase = reasonStalled
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.May, 1), *cf.BreakEven)
	assert.InDelta(t, 0, *cf.Steps[2].RecurringMonthly, 1e-9)
}

func TestCashFlow_StatusNotOKIsAllNil(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(300, 0, 1200, 1)})
	sums.Status = amountIncompletePricing
	cf := cashFlowFor(sums)
	assert.Nil(t, cf.BreakEven)
	assert.Nil(t, cf.FirstExpiry)
	assert.Nil(t, cf.Steps[0].RecurringMonthly)
	assert.Nil(t, cf.Steps[0].FirstExpiry)
}

func TestCashFlow_NilMoneyFieldIsAllNil(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(300, 0, 1200, 1)})
	sums.Steps[0].Upfront = nil
	cf := cashFlowFor(sums)
	assert.Nil(t, cf.BreakEven)
	assert.Nil(t, cf.Steps[0].RecurringMonthly)
}

func TestAddMonthsClampsMonthEnd(t *testing.T) {
	assert.Equal(t, ymd(2027, time.February, 28), addMonths(ymd(2027, time.January, 31), 1))
	assert.Equal(t, ymd(2028, time.February, 29), addMonths(ymd(2027, time.January, 31), 13))
	assert.Equal(t, ymd(2027, time.April, 30), addMonths(ymd(2027, time.January, 31), 3))
	assert.Equal(t, ymd(2028, time.January, 31), addMonths(ymd(2027, time.January, 31), 12))
}

func TestCashFlow_BreakEvenDateClampsMonthEnd(t *testing.T) {
	d := ymd(2027, time.January, 31)
	cf := cashFlowFor(cfSums(t, []time.Time{d}, []config.RecommendationRecord{rec(600, 0, 600, 1)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2027, time.February, 28), *cf.BreakEven)
}

func TestCashFlow_StepOnExpiryDateExcludesTheExpiredCommitment(t *testing.T) {
	sums := cfSums(t, []time.Time{jan1, ymd(2028, time.January, 1)},
		[]config.RecommendationRecord{rec(300, 100, 0, 1)}, []config.RecommendationRecord{rec(300, 50, 0, 1)})
	cf := cashFlowFor(sums)
	assert.InDelta(t, 50, *cf.Steps[1].RecurringMonthly, 1e-9)
	assert.Equal(t, ymd(2029, time.January, 1), *cf.Steps[1].FirstExpiry)
}

func TestCashFlow_ExpiredLossDoesNotHideLaterBreakEven(t *testing.T) {
	// No upfront: +100/mo for 3 years and -100/mo for 1 year. Net is 0 for a year; the net is 0 until the loser ends, so Feb 1 2028 is the first date with a positive net.
	sums := cfSums(t, []time.Time{jan1},
		[]config.RecommendationRecord{rec(100, 0, 0, 3), rec(100, 200, 0, 1)})
	cf := cashFlowFor(sums)
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, ymd(2028, time.February, 1), *cf.BreakEven)
}

func TestCashFlow_NoUpfrontWinnerExpiringKeepsBreakEven(t *testing.T) {
	// +100/mo for 1 year and -10/mo for 3 years: net is 90 per month at first and never drops below 840.
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(100, 0, 0, 1), rec(10, 20, 0, 3)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, jan1, *cf.BreakEven)
}

func TestCashFlow_NoUpfrontFlatAfterWinnerExpiresKeepsBreakEven(t *testing.T) {
	cf := cashFlowFor(cfSums(t, []time.Time{jan1}, []config.RecommendationRecord{rec(100, 0, 0, 1), rec(100, 100, 0, 3)}))
	require.NotNil(t, cf.BreakEven)
	assert.Equal(t, jan1, *cf.BreakEven)
}

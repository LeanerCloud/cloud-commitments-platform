package api

import (
	"math"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
)

// Covered figures are unverified against live Cost Explorer; the cases below
// pin the algebra, not the provider numbers.

func dashNetRI() config.RecommendationRecord {
	account, savings, covered := "a1", 10.0, 100.0
	return config.RecommendationRecord{ID: "ri", Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large",
		CloudAccountID: &account, Savings: savings, CoveredOnDemandCost: &covered}
}

func dashNetSP(covered *float64) config.RecommendationRecord {
	account, savings := "a1", 90.0
	return config.RecommendationRecord{ID: "sp", Provider: "aws", Service: "savings-plans-compute",
		CloudAccountID: &account, Savings: savings, CoveredOnDemandCost: covered, Details: []byte(`{"plan_type":"Compute"}`)}
}

func TestDashboardSummaryNetsRIOverlapAtFullCoverage(t *testing.T) {
	t.Parallel()
	covered := 300.0
	recs := []config.RecommendationRecord{dashNetRI(), dashNetSP(&covered)}

	total, byService := summarizeRecommendationsWithCoverage(recs, nil)

	assert.InDelta(t, 10+60, total, 1e-9, "plan savings 90 net of the 100 the reservation covers out of 300")
	assert.InDelta(t, 60, byService["savings-plans-compute"].PotentialSavings, 1e-9)
	assert.InDelta(t, 10, byService["ec2"].PotentialSavings, 1e-9)
}

func TestDashboardSummaryScalesPoolAndPlanByCoverage(t *testing.T) {
	t.Parallel()
	covered := 300.0
	recs := []config.RecommendationRecord{dashNetRI(), dashNetSP(&covered)}
	coverage := map[string]float64{
		config.AccountConfigKey("a1", "aws", "ec2"):                   50,
		config.AccountConfigKey("a1", "aws", "savings-plans-compute"): 50,
	}

	total, byService := summarizeRecommendationsWithCoverage(recs, coverage)

	// pool 100*0.5=50, plan covered 300*0.5=150, net = 90*0.5*(150-50)/150 = 30.
	assert.InDelta(t, 30, byService["savings-plans-compute"].PotentialSavings, 1e-9)
	assert.InDelta(t, 5+30, total, 1e-9)
}

func TestDashboardSummaryZeroCoverageNetsToZero(t *testing.T) {
	t.Parallel()
	covered := 300.0
	recs := []config.RecommendationRecord{dashNetSP(&covered)}
	coverage := map[string]float64{config.AccountConfigKey("a1", "aws", "savings-plans-compute"): 0}

	total, _ := summarizeRecommendationsWithCoverage(recs, coverage)

	assert.Equal(t, 0.0, total)
	assert.False(t, math.IsNaN(total))
}

func TestDashboardSummaryKeepsUnnettableGroupGrossScaled(t *testing.T) {
	t.Parallel()
	recs := []config.RecommendationRecord{dashNetRI(), dashNetSP(nil)}
	coverage := map[string]float64{config.AccountConfigKey("a1", "aws", "savings-plans-compute"): 50}

	total, byService := summarizeRecommendationsWithCoverage(recs, coverage)

	assert.InDelta(t, 45, byService["savings-plans-compute"].PotentialSavings, 1e-9, "no covered figure: gross savings at 50% coverage")
	assert.InDelta(t, 10+45, total, 1e-9)
}

// Netting lowers the potential figure (it was overstated), so committed
// share of committed+potential rises. That is the intended direction.
func TestCurrentCoverageRisesWhenNettingLowersPotential(t *testing.T) {
	t.Parallel()
	covered := 300.0
	recs := []config.RecommendationRecord{dashNetRI(), dashNetSP(&covered)}
	h := &Handler{}
	const committed = 100.0

	net, _ := summarizeRecommendationsWithCoverage(recs, nil)
	gross := 0.0
	for i := range recs {
		gross += recs[i].Savings
	}
	netCov := h.calculateCurrentCoverage(net, committed)
	grossCov := h.calculateCurrentCoverage(gross, committed)

	assert.Less(t, net, gross)
	assert.Greater(t, *netCov, *grossCov)
}

// oldScaledSavings is scaledSavings as it was before netting existed.
func oldScaledSavings(savings, coverage float64) float64 {
	if coverage <= 0 {
		return 0
	}
	if coverage >= 100 {
		return savings
	}
	return savings * coverage / 100
}

func TestScaledSavingsBitIdenticalToOldFormula(t *testing.T) {
	t.Parallel()
	account := "a1"
	key := config.AccountConfigKey(account, "aws", "ec2")
	for _, savings := range []float64{0.1 + 0.2, 33.33, 1e-7, 1234.5678, 0} {
		for _, coverage := range []float64{-5, 0, 33, 66.6, 99.99, 100, 150} {
			rec := config.RecommendationRecord{Provider: "aws", Service: "ec2", CloudAccountID: &account, Savings: savings}
			got := scaledSavings(rec, map[string]float64{key: coverage})
			assert.Equal(t, math.Float64bits(oldScaledSavings(savings, coverage)), math.Float64bits(got), "savings %v coverage %v", savings, coverage)
			total, _ := summarizeRecommendationsWithCoverage([]config.RecommendationRecord{rec}, map[string]float64{key: coverage})
			assert.Equal(t, math.Float64bits(oldScaledSavings(savings, coverage)), math.Float64bits(total))
		}
	}
	rec := config.RecommendationRecord{Provider: "aws", Service: "ec2", Savings: 0.1 + 0.2}
	assert.Equal(t, rec.Savings, scaledSavings(rec, nil))
}

func TestDashboardSummaryPicksCellVariantByNetLikeTheTile(t *testing.T) {
	t.Parallel()
	account := "a1"
	cov := func(v float64) *float64 { return &v }
	// Same cell, one group. Against a 100 pool: high nets 0 (gross 90), low nets 37.5 (gross 50).
	high := dashNetSP(cov(100))
	high.ID, high.Savings, high.Term = "high", 90, 3
	low := dashNetSP(cov(400))
	low.ID, low.Savings, low.Term = "low", 50, 1
	ri := dashNetRI()
	ri.CloudAccountID = &account
	recs := []config.RecommendationRecord{ri, high, low}

	tile := 0.0
	for _, r := range netRecommendations(recs, false) {
		if r.Net != nil {
			tile = max(tile, *r.Net)
		}
	}
	assert.InDelta(t, 37.5, tile, 1e-9)

	total, byService := summarizeRecommendationsWithCoverage(recs, nil)

	assert.InDelta(t, tile, byService["savings-plans-compute"].PotentialSavings, 1e-9, "picking by gross would show 0")
	assert.InDelta(t, 10+tile, total, 1e-9)
}

func dashNetInstancePlan(covered *float64, savings float64) config.RecommendationRecord {
	account := "a1"
	return config.RecommendationRecord{ID: "spi", Provider: "aws", Service: "savings-plans-ec2instance",
		CloudAccountID: &account, Savings: savings, CoveredOnDemandCost: covered,
		Details: []byte(`{"plan_type":"EC2Instance","instance_family":"m5","region":"us-east-1"}`)}
}

// Mixed state: RI 10, a nettable Compute plan (savings 90, covered 300) and an
// unnettable EC2Instance plan (savings 50, no covered figure). The tile
// (headline.ts headlineRecs) returns every rec gross as soon as one carries a
// reason: 10 + 90 + 50 = 150, not 10 + 60 + 50 = 120.
func TestDashboardSummaryAllOrNoneIsGlobalLikeTheTile(t *testing.T) {
	t.Parallel()
	covered := 300.0
	recs := []config.RecommendationRecord{dashNetRI(), dashNetSP(&covered), dashNetInstancePlan(nil, 50)}

	total, byService := summarizeRecommendationsWithCoverage(recs, nil)

	assert.InDelta(t, 150, total, 1e-9)
	assert.InDelta(t, 90, byService["savings-plans-compute"].PotentialSavings, 1e-9)
	assert.InDelta(t, 50, byService["savings-plans-ec2instance"].PotentialSavings, 1e-9)
}

// Weighted drawdown: the reservation pool is 100*0.5 = 50; the instance plan
// covers 100*0.2 = 20 of it (not 50), leaving 30 for the Compute plan:
// net = 80 * (100 - 30) / 100 = 56. RI gross-scaled 10*0.5 = 5; instance plan
// nets to 0.
func TestDashboardSummaryDrawsWeightedPoolDownForComputePlan(t *testing.T) {
	t.Parallel()
	instCovered, compCovered := 100.0, 100.0
	compute := dashNetSP(&compCovered)
	compute.Savings = 80
	recs := []config.RecommendationRecord{dashNetRI(), dashNetInstancePlan(&instCovered, 40), compute}
	coverage := map[string]float64{
		config.AccountConfigKey("a1", "aws", "ec2"):                       50,
		config.AccountConfigKey("a1", "aws", "savings-plans-ec2instance"): 20,
	}

	total, byService := summarizeRecommendationsWithCoverage(recs, coverage)

	assert.InDelta(t, 56, byService["savings-plans-compute"].PotentialSavings, 1e-9)
	assert.InDelta(t, 0, byService["savings-plans-ec2instance"].PotentialSavings, 1e-9)
	assert.InDelta(t, 5+56, total, 1e-9)
}

func TestDashboardSummaryClampsCoverageWeight(t *testing.T) {
	t.Parallel()
	covered := 300.0
	recs := []config.RecommendationRecord{dashNetRI(), dashNetSP(&covered)}
	spKey := config.AccountConfigKey("a1", "aws", "savings-plans-compute")
	riKey := config.AccountConfigKey("a1", "aws", "ec2")

	_, over := summarizeRecommendationsWithCoverage(recs, map[string]float64{spKey: 150})
	assert.InDelta(t, 60, over["savings-plans-compute"].PotentialSavings, 1e-9, "150% weighs 1, not 1.5")

	_, under := summarizeRecommendationsWithCoverage(recs, map[string]float64{riKey: -20})
	assert.InDelta(t, 90, under["savings-plans-compute"].PotentialSavings, 1e-9, "-20% weighs 0: an empty pool, not a negative one")
}

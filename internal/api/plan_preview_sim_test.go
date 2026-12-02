package api

import (
	"context"
	"errors"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/planstep"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingSource struct {
	err   error
	shown map[string][]config.RecommendationRecord
	calls int
}

func (s *countingSource) ListRecommendationsStrict(_ context.Context, f config.RecommendationFilter) ([]config.RecommendationRecord, error) {
	s.calls++
	return s.shown[f.Provider+"/"+f.Service], s.err
}

type countingStore struct {
	rows        map[string][]config.RecommendationRecord
	global      config.GlobalConfig
	listCalls   int
	globalCalls int
}

func (s *countingStore) ListStoredRecommendations(_ context.Context, f config.RecommendationFilter) ([]config.RecommendationRecord, error) {
	s.listCalls++
	return s.rows[f.Provider+"/"+f.Service], nil
}

func (s *countingStore) GetGlobalConfig(context.Context) (*config.GlobalConfig, error) {
	s.globalCalls++
	g := s.global
	return &g, nil
}

func simRec(service string, count int) config.RecommendationRecord {
	m, od := 10.0*float64(count), 30.0*float64(count)
	acct := "acct-T"
	return config.RecommendationRecord{
		ID: "azure|acct-T|" + service, Provider: "azure", Service: service, Region: "westeurope",
		ResourceType: "Standard_D2s_v3", Term: 1, Payment: "monthly", Count: count,
		UpfrontCost: 100 * float64(count), MonthlyCost: &m, OnDemandCost: &od, Savings: 5 * float64(count),
		CloudAccountID: &acct,
	}
}

func simPlan(coverage, pct float64, steps int, services ...string) *config.PurchasePlan {
	svcs := map[string]config.ServiceConfig{}
	for _, s := range services {
		svcs["azure:"+s] = config.ServiceConfig{Provider: "azure", Service: s, Enabled: true, Term: 1, Payment: "no-upfront", Coverage: coverage}
	}
	return &config.PurchasePlan{ID: "p", Services: svcs,
		RampSchedule: config.RampSchedule{Type: "custom", PercentPerStep: pct, TotalSteps: steps}}
}

func simFixture(count int, services ...string) (*countingSource, *countingStore) {
	src := &countingSource{shown: map[string][]config.RecommendationRecord{}}
	st := &countingStore{rows: map[string][]config.RecommendationRecord{}}
	for _, s := range services {
		r := simRec(s, count)
		src.shown["azure/"+s] = []config.RecommendationRecord{r}
		st.rows["azure/"+s] = []config.RecommendationRecord{r}
	}
	return src, st
}

func buys(steps []simStep) []int {
	out := make([]int, len(steps))
	for i := range steps {
		for _, r := range steps[i].Recs {
			out[i] += r.Count
		}
	}
	return out
}

var simAccts = []string{"acct-T"}

func TestSimulate_CarriesBaselineAndCommittedAcrossSteps(t *testing.T) {
	src, st := simFixture(10, "compute")
	steps, err := simulatePlanPreview(t.Context(), src, st, simPlan(80, 25, 4, "compute"), simAccts)
	require.NoError(t, err)
	assert.Equal(t, []int{2, 2, 2, 2}, buys(steps)) // targets 2,4,6,8 against what is held
	for i, s := range steps {
		assert.Equal(t, i+1, s.Step)
		assert.Equal(t, simBuy, s.Outcome)
	}
}

func TestSimulate_FloorCaseIsTargetMetNotNoRecommendations(t *testing.T) {
	src, st := simFixture(1, "compute")
	steps, err := simulatePlanPreview(t.Context(), src, st, simPlan(80, 25, 4, "compute"), simAccts)
	require.NoError(t, err)
	require.Len(t, steps, 4)
	for _, s := range steps {
		assert.Equal(t, simTargetMet, s.Outcome, "step %d", s.Step)
		assert.Empty(t, s.Recs)
	}
}

func TestSimulate_NothingMatchesIsDistinctFromTargetMet(t *testing.T) {
	src, st := simFixture(10, "compute")
	src.shown = map[string][]config.RecommendationRecord{}
	steps, err := simulatePlanPreview(t.Context(), src, st, simPlan(80, 25, 2, "compute"), simAccts)
	require.NoError(t, err)
	require.Len(t, steps, 2)
	assert.Equal(t, simNoMatch, steps[0].Outcome)
	assert.Equal(t, simNoMatch, steps[1].Outcome)
}

func TestSimulate_Step1BuysThenLaterStepsOnlyTopUp(t *testing.T) {
	src, st := simFixture(100, "compute")
	steps, err := simulatePlanPreview(t.Context(), src, st, simPlan(100, 10, 3, "compute"), simAccts)
	require.NoError(t, err)
	assert.Equal(t, []int{10, 10, 10}, buys(steps))
}

func TestSimulate_HundredStepCustomRampReadsOncePerService(t *testing.T) {
	src, st := simFixture(200, "compute", "database")
	steps, err := simulatePlanPreview(t.Context(), src, st, simPlan(100, 1, 100, "compute", "database"), simAccts)
	require.NoError(t, err)
	require.Len(t, steps, 100)
	assert.Equal(t, 2, src.calls, "one strict read per service")
	assert.Equal(t, 2, st.listCalls, "one stored read per service")
	assert.Equal(t, 1, st.globalCalls, "one global read per request")
	total := 0
	for _, b := range buys(steps) {
		total += b
	}
	assert.Equal(t, 400, total)
}

func TestSimulate_EachRequestHasItsOwnMemo(t *testing.T) {
	src, st := simFixture(10, "compute")
	for range 2 {
		_, err := simulatePlanPreview(t.Context(), src, st, simPlan(80, 25, 4, "compute"), simAccts)
		require.NoError(t, err)
	}
	assert.Equal(t, 2, src.calls)
	assert.Equal(t, 2, st.listCalls)
	assert.Equal(t, 2, st.globalCalls)
}

func TestSimulate_FreezeIsCalledOnceAtStepOneAndNeverWrites(t *testing.T) {
	src, st := simFixture(10, "compute")
	var frozen []config.PlanRampBaseline
	steps, err := runPlanSim(t.Context(), newPlanPreviewMemo(src, st), simPlan(80, 25, 4, "compute"), simAccts,
		func(b config.PlanRampBaseline) (bool, error) { frozen = append(frozen, b); return true, nil })
	require.NoError(t, err)
	require.Len(t, steps, 4)
	require.Len(t, frozen, 1)
	assert.Equal(t, 10, frozen[0][mustKey(t, simRec("compute", 10))].Count)
}

func TestSimulate_ProductionFreezeReportsTrusted(t *testing.T) {
	ok, err := previewFreeze(config.PlanRampBaseline{"k": {Count: 1}})
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestSimulate_PropagatesErrorsWithoutFallback(t *testing.T) {
	boom := errors.New("boom")
	src, st := simFixture(10, "compute")
	src.err = boom
	_, err := simulatePlanPreview(t.Context(), src, st, simPlan(80, 25, 4, "compute"), simAccts)
	require.ErrorIs(t, err, boom)
	assert.Contains(t, err.Error(), "step 1")
}

func TestSimulate_UnsupportedPlanIsReturnedForTheCaller(t *testing.T) {
	src, st := simFixture(10, "compute")
	plan := simPlan(0, 25, 4, "compute")
	_, err := simulatePlanPreview(t.Context(), src, st, plan, simAccts)
	require.ErrorIs(t, err, planstep.ErrUnsupportedPlan)
}

func TestSimulate_SavingsPlansPreviewIgnoresArmFlagsWithoutMutatingThePlan(t *testing.T) {
	src, st := simFixture(10)
	plan := simPlan(80, 25, 4)
	plan.Services["azure:savingsplans"] = config.ServiceConfig{Provider: "aws", Service: "savingsplans", Enabled: true, Term: 1, Payment: "no-upfront", Coverage: 80}
	plan.Enabled, plan.AutoPurchase = true, true
	steps, err := simulatePlanPreview(t.Context(), src, st, plan, simAccts)
	require.NoError(t, err)
	assert.Len(t, steps, 4)
	assert.True(t, plan.Enabled && plan.AutoPurchase)
}

func TestSimulate_RefusesPlansInProgress(t *testing.T) {
	src, st := simFixture(10, "compute")
	plan := simPlan(80, 25, 4, "compute")
	plan.RampSchedule.CurrentStep = 1
	_, err := simulatePlanPreview(t.Context(), src, st, plan, simAccts)
	require.ErrorIs(t, err, errPlanPreviewInProgress)
}

func mustKey(t *testing.T, r config.RecommendationRecord) string {
	t.Helper()
	k, err := config.RecIdentityKey(&r)
	require.NoError(t, err)
	return k
}

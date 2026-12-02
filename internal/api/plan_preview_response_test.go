package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const e2eAcct = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"

var e2eNow = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

// e2eRDS is one rds rec for 100 units: 10000/month on-demand, 7000 effective, all paid upfront (84000).
func e2eRDS(count int) config.RecommendationRecord {
	acct, od, monthly := e2eAcct, 10000.0, 0.0
	return config.RecommendationRecord{ID: "aws|rds", Provider: "aws", Service: "rds", Region: "us-east-1", ResourceType: "db.r5.large",
		Term: 1, Payment: "all-upfront", Count: count, UpfrontCost: 840 * float64(count), MonthlyCost: &monthly,
		OnDemandCost: &od, Savings: 30 * float64(count), CloudAccountID: &acct, CommitmentCurrency: "USD"}
}

func e2eFixture(recs ...config.RecommendationRecord) (*countingSource, *countingStore) {
	src := &countingSource{shown: map[string][]config.RecommendationRecord{}}
	st := &countingStore{rows: map[string][]config.RecommendationRecord{}}
	for _, r := range recs {
		key := r.Provider + "/" + r.Service
		src.shown[key] = append(src.shown[key], r)
		st.rows[key] = append(st.rows[key], r)
	}
	return src, st
}

// e2ePlan is the plan create would build for the request, started at e2eNow.
func e2ePlan(req *PlanRequest) *config.PurchasePlan {
	plan := req.toPurchasePlan()
	plan.CreatedAt, plan.RampSchedule.StartDate = e2eNow, e2eNow
	plan.NextExecutionDate = plan.RampSchedule.FirstExecutionDate(e2eNow)
	return plan
}

func e2eRequest(coverage int) *PlanRequest {
	return &PlanRequest{Provider: "aws", Service: "rds", Term: ptr(1), Payment: ptr("all-upfront"), TargetCoverage: &coverage,
		RampSchedule: "weekly-25pct", NotificationDaysBefore: 3, TargetAccounts: []string{e2eAcct}}
}

func e2ePreview(t *testing.T, req *PlanRequest, recs ...config.RecommendationRecord) *PlanPreviewResponse {
	t.Helper()
	src, st := e2eFixture(recs...)
	out, err := buildPlanPreview(t.Context(), src, st, e2ePlan(req), req.TargetAccounts, e2eNow)
	require.NoError(t, err)
	return out
}

func floats(out *PlanPreviewResponse, pick func(PlanPreviewStep) *float64) []float64 {
	got := make([]float64, len(out.Steps))
	for i, s := range out.Steps {
		got[i] = *pick(s)
	}
	return got
}

// 100 units, 80% over 4 weekly steps buy 20 units each: 2000/month on-demand, 600 savings, 16800 upfront per step.
func TestBuildPlanPreview_FourStepWeeklyPlanEndToEnd(t *testing.T) {
	// a huge rec in an account the plan does not target must not reach any figure
	elsewhere, od := e2eRDS(1000), 1e9
	other := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	elsewhere.ID, elsewhere.ResourceType, elsewhere.CloudAccountID, elsewhere.OnDemandCost = "aws|rds|other", "db.m5.large", &other, &od
	src, st := e2eFixture(e2eRDS(100), elsewhere)
	req := e2eRequest(80)
	out, err := buildPlanPreview(t.Context(), src, st, e2ePlan(req), req.TargetAccounts, e2eNow)
	require.NoError(t, err)

	assert.Equal(t, amountOK, out.AmountStatus)
	assert.Equal(t, "USD", out.Currency)
	assert.Equal(t, 10000.0, *out.BaselineOnDemandMonthly)
	dates := make([]string, 0, len(out.Steps))
	for _, s := range out.Steps {
		dates = append(dates, s.Date)
		assert.Nil(t, s.NoPurchaseReason)
		assert.Equal(t, "2028-01-08", *s.FirstExpiry, "step %d: earliest running expiry", s.Step)
	}
	assert.Equal(t, []string{"2027-01-08", "2027-01-11", "2027-01-15", "2027-01-22"}, dates, "+7, then notify days after step 1, then the weekly grid")
	assert.Equal(t, []float64{20, 40, 60, 80}, floats(out, func(s PlanPreviewStep) *float64 { return s.AchievedPercent }))
	assert.Equal(t, []float64{600, 1200, 1800, 2400}, floats(out, func(s PlanPreviewStep) *float64 { return s.MonthlySavings }))
	assert.Equal(t, []float64{2000, 4000, 6000, 8000}, floats(out, func(s PlanPreviewStep) *float64 { return s.OnDemandMonthly }))
	assert.Equal(t, []float64{1400, 2800, 4200, 5600}, floats(out, func(s PlanPreviewStep) *float64 { return s.CommitmentMonthly }))
	assert.Equal(t, []float64{16800, 33600, 50400, 67200}, floats(out, func(s PlanPreviewStep) *float64 { return s.Upfront }))
	assert.Equal(t, []float64{16800, 16800, 16800, 16800}, floats(out, func(s PlanPreviewStep) *float64 { return s.StepCommitmentTotal }))
	assert.Equal(t, []float64{0, 0, 0, 0}, floats(out, func(s PlanPreviewStep) *float64 { return s.RecurringMonthly }))
	// Each purchase returns 2000 a month for 12 months against 16800 upfront, counted from its own date: at 2027-11-08
	// the four have run 10+9+9+9 = 37 months (74000 >= 67200); a month earlier 33 (66000 < 67200).
	assert.Equal(t, "2027-11-08", *out.BreakEvenDate)
	assert.Equal(t, "2028-01-08", *out.FirstExpiry)
	assert.Equal(t, 1, src.calls, "strict read once per service, shared with the baseline")
	assert.Equal(t, 1, st.listCalls)
	assert.Equal(t, 1, st.globalCalls)

	body, err := json.Marshal(out)
	require.NoError(t, err)
	var doc struct{ Steps []json.RawMessage }
	require.NoError(t, json.Unmarshal(body, &doc))
	assert.JSONEq(t, `{"step":1,"date":"2027-01-08","cum_percent":25,"achieved_percent":20,"monthly_savings":600,
		"on_demand_monthly":2000,"commitment_monthly":1400,"upfront":16800,"step_commitment_total":16800,"no_purchase_reason":null,
		"hidden_until":null,"delayed":false,"held_sp_skipped":false,"recurring_monthly":0,"first_expiry":"2028-01-08"}`, string(doc.Steps[0]))
	assert.Contains(t, string(body), `"amount_status":"ok","currency":"USD"`)
}

func TestBuildPlanPreview_NothingToBuyHasNoMoney(t *testing.T) {
	out := e2ePreview(t, e2eRequest(10), e2eRDS(1)) // floor(1 * 10% * 25%) = 0 units at every step
	assert.Equal(t, amountNothingToBuy, out.AmountStatus)
	assert.Contains(t, out.Note, "rounds to zero units")
	assert.Nil(t, out.BaselineOnDemandMonthly)
	assert.Nil(t, out.BreakEvenDate)
	require.Len(t, out.Steps, 4)
	for _, s := range out.Steps {
		assert.Nil(t, s.MonthlySavings)
		assert.Nil(t, s.RecurringMonthly)
		assert.Nil(t, s.AchievedPercent)
		require.NotNil(t, s.NoPurchaseReason)
		assert.Equal(t, "target_met", *s.NoPurchaseReason)
	}
}

func TestBuildPlanPreview_NoRecommendationsKeepsDatesButNoReasons(t *testing.T) {
	out := e2ePreview(t, e2eRequest(80))
	assert.Equal(t, amountNoRecommendations, out.AmountStatus)
	require.Len(t, out.Steps, 4)
	assert.Equal(t, "2027-01-08", out.Steps[0].Date)
	for _, s := range out.Steps {
		assert.Nil(t, s.NoPurchaseReason, "nothing is known about a plan with no matching recs")
		assert.Nil(t, s.OnDemandMonthly)
	}
}

func TestBuildPlanPreview_UnpriceablePlansAreUnsupportedWithNoSteps(t *testing.T) {
	zero := e2eRequest(0)
	noVeto := e2eRequest(80)
	noVeto.NotificationDaysBefore = 0
	started := e2ePlan(e2eRequest(80))
	started.RampSchedule.CurrentStep = 1
	managed := e2ePlan(e2eRequest(80))
	managed.RampSchedule.DatesManaged = true
	for name, plan := range map[string]*config.PurchasePlan{
		"coverage 0": e2ePlan(zero), "notify 0": e2ePlan(noVeto), "in progress": started, "managed dates": managed,
	} {
		src, st := e2eFixture(e2eRDS(100))
		out, err := buildPlanPreview(t.Context(), src, st, plan, []string{e2eAcct}, e2eNow)
		require.NoError(t, err, name)
		assert.Equal(t, amountUnsupported, out.AmountStatus, name)
		assert.Empty(t, out.Steps, name)
		assert.NotEmpty(t, out.Note, name)
	}
}

// A matching rec that floors to zero units at every step is still part of the baseline, so its price and currency count.
func TestBuildPlanPreview_BaselineOnlyRecsStillGateTheStatus(t *testing.T) {
	small := func(mutate func(*config.RecommendationRecord)) config.RecommendationRecord {
		r := e2eRDS(1)
		r.ID, r.ResourceType, r.UpfrontCost = "aws|rds|small", "db.t3.micro", 10
		mutate(&r)
		return r
	}
	for name, c := range map[string]struct {
		mutate func(*config.RecommendationRecord)
		want   planAmountStatus
	}{
		"unpriced":         {func(r *config.RecommendationRecord) { r.OnDemandCost = nil }, amountIncompletePricing},
		"other currency":   {func(r *config.RecommendationRecord) { r.CommitmentCurrency = "EUR" }, amountMixedCurrency},
		"unknown currency": {func(r *config.RecommendationRecord) { r.CommitmentCurrency = "" }, amountUnknownCurrency},
	} {
		out := e2ePreview(t, e2eRequest(80), e2eRDS(100), small(c.mutate))
		assert.Equal(t, c.want, out.AmountStatus, name)
		assert.Nil(t, out.BaselineOnDemandMonthly, name)
		assert.Nil(t, out.Steps[3].MonthlySavings, name)
	}
}

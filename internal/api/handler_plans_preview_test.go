package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// previewStore and previewSched answer only the reads a preview may make. The
// embedded interfaces are nil, so any other call (a store write above all) panics.
type previewStore struct {
	config.StoreInterface
	rows *countingStore
}

func (s previewStore) ListStoredRecommendations(ctx context.Context, f config.RecommendationFilter) ([]config.RecommendationRecord, error) {
	return s.rows.ListStoredRecommendations(ctx, f)
}

func (s previewStore) GetGlobalConfig(ctx context.Context) (*config.GlobalConfig, error) {
	return s.rows.GetGlobalConfig(ctx)
}

func (s previewStore) ListCloudAccounts(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
	return nil, nil
}

func (s previewStore) GetCloudAccount(_ context.Context, id string) (*config.CloudAccount, error) {
	return &config.CloudAccount{ID: id, Name: "acct"}, nil
}

type previewSched struct {
	SchedulerInterface
	src *countingSource
}

func (s previewSched) ListRecommendationsStrict(ctx context.Context, f config.RecommendationFilter) ([]config.RecommendationRecord, error) {
	return s.src.ListRecommendationsStrict(ctx, f)
}

type previewFixture struct {
	h   *Handler
	src *countingSource
}

func newPreviewFixture(t *testing.T, perms []auth.Permission, accounts []string, recs ...config.RecommendationRecord) *previewFixture {
	t.Helper()
	src, st := e2eFixture(recs...)
	a := new(MockAuthService)
	a.On("ValidateSession", mock.Anything, "tok").Return(&Session{UserID: "u-1"}, nil)
	a.grantPermissionsScoped(perms, accounts)
	return &previewFixture{h: &Handler{config: previewStore{rows: st}, auth: a, scheduler: previewSched{src: src}}, src: src}
}

var viewRecs = []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourceRecommendations}}

func (f *previewFixture) call(body string) (*PlanPreviewResponse, error) {
	req := &events.LambdaFunctionURLRequest{Headers: map[string]string{"Authorization": "Bearer tok"}, Body: body}
	res, err := f.h.previewPlan(context.Background(), req)
	if err != nil {
		return nil, err
	}
	return res.(*PlanPreviewResponse), nil
}

func previewBody(coverage int, ramp string, extra string) string {
	return fmt.Sprintf(`{"name":"ignored","provider":"aws","service":"rds","term":1,"payment":"all-upfront","target_coverage":%d,
		"ramp_schedule":%q,"notification_days_before":3,"target_accounts":[%q]%s}`, coverage, ramp, e2eAcct, extra)
}

func TestPreviewPlan_RequiresViewRecommendations(t *testing.T) {
	f := newPreviewFixture(t, []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourcePlans}, {Action: auth.ActionCreate, Resource: auth.ResourcePlans}},
		nil, e2eRDS(100))
	_, err := f.call(previewBody(80, "weekly-25pct", ""))
	requireStatus(t, err, 403)
	assert.Zero(t, f.src.calls, "no recommendation is read for a caller who may not see them")
}

func TestPreviewPlan_AccountOutsideTheCallersScopeIsNotFound(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, []string{"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"}, e2eRDS(100))
	_, err := f.call(previewBody(80, "weekly-25pct", ""))
	assert.ErrorIs(t, err, errNotFound)
	assert.Zero(t, f.src.calls)
}

func TestPreviewPlan_GrantConstraintsApplyStrictly(t *testing.T) {
	gcpOnly := []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourceRecommendations,
		Constraints: &auth.PermissionConstraints{Providers: []string{"gcp"}}}}
	f := newPreviewFixture(t, gcpOnly, nil, e2eRDS(100))
	_, err := f.call(previewBody(80, "weekly-25pct", ""))
	requireStatus(t, err, 403)
	assert.Zero(t, f.src.calls)
}

func TestPreviewPlan_ConstraintsCoverAccountsAndAreStrict(t *testing.T) {
	elsewhere := "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	for name, c := range map[string]auth.PermissionConstraints{
		"other account": {AccountIDs: []string{elsewhere}},
		"region only":   {Regions: []string{"us-east-1"}},
	} {
		c := c
		f := newPreviewFixture(t, []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourceRecommendations, Constraints: &c}}, nil, e2eRDS(100))
		_, err := f.call(previewBody(80, "weekly-25pct", ""))
		requireStatus(t, err, 403)
		assert.Zero(t, f.src.calls, name)
	}
}

func TestPreviewPlan_GrantConstrainedToTheTargetAccountIsAllowed(t *testing.T) {
	grant := []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourceRecommendations,
		Constraints: &auth.PermissionConstraints{AccountIDs: []string{e2eAcct}, Providers: []string{"aws"}}}}
	out, err := newPreviewFixture(t, grant, nil, e2eRDS(100)).call(previewBody(80, "weekly-25pct", ""))
	require.NoError(t, err)
	assert.Equal(t, amountOK, out.AmountStatus)
}

func TestPreviewPlan_RefusesBadInputWith400(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, nil, e2eRDS(100))
	ids := make([]string, maxPreviewTargetAccounts+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%08d-aaaa-aaaa-aaaa-aaaaaaaaaaaa", i)
	}
	tooMany, err := json.Marshal(ids)
	require.NoError(t, err)
	for name, extra := range map[string]string{
		"bogus payment": `,"payment":"bogus"`, "unknown provider": `,"provider":"nope"`, "negative term": `,"term":-1`,
		"negative notify days": `,"notification_days_before":-5`, "huge notify days": `,"notification_days_before":100000`,
		"too many accounts": `,"target_accounts":` + string(tooMany),
	} {
		_, err := f.call(previewBody(80, "weekly-25pct", extra))
		requireStatus(t, err, 400)
		assert.Zero(t, f.src.calls, name)
	}
}

func TestPreviewPlan_RefusesBadBodiesBeforeReading(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, nil, e2eRDS(100))
	for name, body := range map[string]string{
		"no accounts": `{"provider":"aws","service":"rds"}`, "bad ramp": previewBody(80, "daily", ""), "bad coverage": previewBody(101, "weekly-25pct", ""),
	} {
		_, err := f.call(body)
		requireStatus(t, err, 400)
		assert.Zero(t, f.src.calls, name)
	}
}

func TestPreviewPlan_ReadFailureIsAnErrorNotZeros(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, nil, e2eRDS(100))
	boom := errors.New("recommendation store down")
	f.src.err = boom
	out, err := f.call(previewBody(80, "weekly-25pct", ""))
	require.ErrorIs(t, err, boom)
	assert.Nil(t, out)
}

// Handler dates come from the real clock, so they are compared with offsets from today (a run that straddles UTC midnight is skipped).
func TestPreviewPlan_FourStepWeeklyPlan(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, nil, e2eRDS(100))
	before := time.Now().UTC()
	out, err := f.call(previewBody(80, "weekly-25pct", `,"enabled":true,"auto_purchase":true,"max_step_commitment":1`))
	require.NoError(t, err)
	if after := time.Now().UTC(); after.Format(time.DateOnly) != before.Format(time.DateOnly) {
		t.Skip("crossed UTC midnight")
	}
	require.Equal(t, amountOK, out.AmountStatus)
	got := make([]string, 0, len(out.Steps))
	for _, s := range out.Steps {
		got = append(got, s.Date)
	}
	day := func(n int) string { return before.AddDate(0, 0, n).Format(time.DateOnly) }
	assert.Equal(t, []string{day(7), day(14), day(21), day(28)}, got)
	assert.Equal(t, 2400.0, *out.Steps[3].MonthlySavings, "the ignored max_step_commitment does not cap the preview")
	assert.Equal(t, 80.0, *out.Steps[3].AchievedPercent)
	assert.Equal(t, 1, f.src.calls)
}

func TestPreviewPlan_StatusesWithoutAmounts(t *testing.T) {
	cases := map[string]struct {
		want   planAmountStatus
		body   string
		reason string
		recs   []config.RecommendationRecord
	}{
		"nothing to buy":     {amountNothingToBuy, previewBody(10, "weekly-25pct", ""), "target_met", []config.RecommendationRecord{e2eRDS(1)}},
		"no recommendations": {amountNoRecommendations, previewBody(80, "weekly-25pct", ""), "", nil},
		"coverage 0":         {amountUnsupported, previewBody(0, "weekly-25pct", ""), "", []config.RecommendationRecord{e2eRDS(100)}},
	}
	for name, c := range cases {
		out, err := newPreviewFixture(t, viewRecs, nil, c.recs...).call(c.body)
		require.NoError(t, err, name)
		assert.Equal(t, c.want, out.AmountStatus, name)
		for _, s := range out.Steps {
			assert.Nil(t, s.MonthlySavings, name)
			if c.reason != "" {
				assert.Equal(t, c.reason, *s.NoPurchaseReason, name)
			}
		}
	}
}

func TestPreviewPlan_SavingsPlansMultiStepPreviewsAsAManualPlan(t *testing.T) {
	acct, m, od := e2eAcct, 10.0, 30.0
	sp := config.RecommendationRecord{ID: "aws|sp", Provider: "aws", Service: "savings-plans-compute", Term: 1, Payment: "no-upfront", Count: 1,
		MonthlyCost: &m, OnDemandCost: &od, Savings: 5, CloudAccountID: &acct, CommitmentCurrency: "USD",
		Details: json.RawMessage(`{"hourly_commitment":4.00,"plan_type":"Compute"}`)}
	body := fmt.Sprintf(`{"provider":"aws","service":"savings-plans-compute","term":1,"payment":"no-upfront","target_coverage":80,
		"ramp_schedule":"weekly-25pct","notification_days_before":3,"enabled":true,"auto_purchase":true,"max_step_commitment":1000,"target_accounts":[%q]}`, e2eAcct)
	out, err := newPreviewFixture(t, viewRecs, nil, sp).call(body)
	require.NoError(t, err, "armed multi-step Savings Plans are refused at save, never at preview")
	require.Equal(t, amountOK, out.AmountStatus)
	require.Len(t, out.Steps, 4)
	// With 7-day weekly spacing (attaches +3/+10/+17/+24), the 7-day grace period lapses right on each next step's attach.
	assert.Equal(t, []bool{false, false, false, false}, []bool{out.Steps[0].Delayed, out.Steps[1].Delayed, out.Steps[2].Delayed, out.Steps[3].Delayed})
	first, err := time.Parse(time.DateOnly, out.Steps[0].Date)
	require.NoError(t, err)
	gaps := make([]int, 0, len(out.Steps))
	for _, st := range out.Steps[1:] {
		d, err := time.Parse(time.DateOnly, st.Date)
		require.NoError(t, err)
		gaps = append(gaps, int(d.Sub(first).Hours()/24))
	}
	assert.Equal(t, []int{7, 14, 21}, gaps, "weekly steps buy 7, 14, 21 and 28 days out when the 7-day hold lapses by step 2 attach")
}

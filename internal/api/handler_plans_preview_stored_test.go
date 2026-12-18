package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	storedPlanID  = "11111111-1111-1111-1111-111111111111"
	storedGroupID = "g1"
)

// storedPreviewStore adds the two plan reads a plan_id preview makes to previewStore.
type storedPreviewStore struct {
	previewStore
	plans    map[string]*config.PurchasePlan
	accounts map[string][]config.CloudAccount
}

func (s storedPreviewStore) GetPurchasePlan(_ context.Context, id string) (*config.PurchasePlan, error) {
	p, ok := s.plans[id]
	if !ok {
		return nil, fmt.Errorf("plan %s: %w", id, config.ErrNotFound)
	}
	cp := *p
	return &cp, nil
}

func (s storedPreviewStore) GetPlanAccounts(_ context.Context, id string) ([]config.CloudAccount, error) {
	return s.accounts[id], nil
}

// withStoredPlans answers GET plan for the given plans, all attached to e2eAcct.
func withStoredPlans(f *previewFixture, plans ...*config.PurchasePlan) *previewFixture {
	m := map[string]*config.PurchasePlan{}
	acc := map[string][]config.CloudAccount{}
	for _, p := range plans {
		m[p.ID] = p
		acc[p.ID] = []config.CloudAccount{{ID: e2eAcct, Name: "acct"}}
	}
	f.h.config = storedPreviewStore{previewStore: f.h.config.(previewStore), plans: m, accounts: acc}
	return f
}

// ec2Rec is e2eRDS as an ec2 rec, so two of them differ only in resource type.
func ec2Rec(id, resourceType string) config.RecommendationRecord {
	r := e2eRDS(100)
	r.ID, r.Service, r.ResourceType = id, "ec2", resourceType
	return r
}

// boundPlan is a stored bound ladder with one group of service/provider ec2
// that binds rec; key and entry are the shapes bound plans are saved with.
func boundPlan(t *testing.T, rec config.RecommendationRecord, step int) *config.PurchasePlan {
	t.Helper()
	old := time.Now().AddDate(-1, 0, 0)
	return &config.PurchasePlan{
		ID: storedPlanID, Name: "ladder", CreatedAt: old,
		Services: map[string]config.ServiceConfig{"aws/ec2#" + storedGroupID: {
			Provider: "aws", Service: "ec2", GroupID: storedGroupID, Term: 1, Payment: "all-upfront", Coverage: 80, Enabled: true,
			BoundIdentities: []string{identityOf(t, rec)},
		}},
		RampSchedule: config.RampSchedule{Type: "weekly-25pct", PercentPerStep: 25, StepIntervalDays: 7, TotalSteps: 4,
			CurrentStep: step, StartDate: old, AllocationMode: config.RampAllocationBoundGroups},
	}
}

func storedBody(extra string) string {
	return fmt.Sprintf(`{"plan_id":%q,"ramp_schedule":"weekly-25pct","notification_days_before":3,"target_accounts":[%q]%s}`, storedPlanID, e2eAcct, extra)
}

func TestPreviewPlan_StoredBoundLadderPricesOnlyItsBoundIdentity(t *testing.T) {
	bound, other := ec2Rec("aws|ec2|a", "m5.large"), ec2Rec("aws|ec2|b", "c5.large")
	f := withStoredPlans(newPreviewFixture(t, append(viewRecs, auth.Permission{Action: auth.ActionView, Resource: auth.ResourcePlans}), nil, bound, other), boundPlan(t, bound, 0))
	out, err := f.call(storedBody(""))
	require.NoError(t, err)
	assert.Equal(t, amountOK, out.AmountStatus)
	assert.Equal(t, 10000.0, *out.BaselineOnDemandMonthly, "the unbound recommendation is not priced")
	assert.Len(t, out.Steps, 4)
}

func TestPreviewPlan_StoredLadderInProgressIsUnsupported(t *testing.T) {
	bound := ec2Rec("aws|ec2|a", "m5.large")
	f := withStoredPlans(newPreviewFixture(t, append(viewRecs, auth.Permission{Action: auth.ActionView, Resource: auth.ResourcePlans}), nil, bound), boundPlan(t, bound, 2))
	out, err := f.call(storedBody(""))
	require.NoError(t, err)
	assert.Equal(t, amountUnsupported, out.AmountStatus)
	assert.Empty(t, out.Steps)
}

func TestPreviewPlan_StoredLadderWhoseRecommendationVanishedHasNone(t *testing.T) {
	gone, other := ec2Rec("aws|ec2|a", "m5.large"), ec2Rec("aws|ec2|b", "c5.large")
	f := withStoredPlans(newPreviewFixture(t, append(viewRecs, auth.Permission{Action: auth.ActionView, Resource: auth.ResourcePlans}), nil, other), boundPlan(t, gone, 0))
	out, err := f.call(storedBody(""))
	require.NoError(t, err)
	assert.Equal(t, amountNoRecommendations, out.AmountStatus)
}

func TestPreviewPlan_StoredFlatLadderIsRefused(t *testing.T) {
	bound := ec2Rec("aws|ec2|a", "m5.large")
	flat := boundPlan(t, bound, 0)
	flat.RampSchedule.AllocationMode = ""
	flat.Services = map[string]config.ServiceConfig{"aws:ec2": {Provider: "aws", Service: "ec2", Term: 1, Payment: "all-upfront", Coverage: 80, Enabled: true}}
	f := withStoredPlans(newPreviewFixture(t, append(viewRecs, auth.Permission{Action: auth.ActionView, Resource: auth.ResourcePlans}), nil, bound), flat)
	_, err := f.call(storedBody(""))
	requireStatus(t, err, 400)
	assert.EqualError(t, err, "plan_id previews only a ladder built from selected recommendations")
}

func TestPreviewPlan_StoredLadderIsDatedFromTodayNotItsCreation(t *testing.T) {
	bound := ec2Rec("aws|ec2|a", "m5.large")
	f := withStoredPlans(newPreviewFixture(t, append(viewRecs, auth.Permission{Action: auth.ActionView, Resource: auth.ResourcePlans}), nil, bound), boundPlan(t, bound, 0))
	out, err := f.call(storedBody(""))
	require.NoError(t, err)
	require.Len(t, out.Steps, 4)
	assert.GreaterOrEqual(t, out.Steps[0].Date, time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02"))
	// A year-old stored start would collapse the later steps onto the veto window.
	first, err := time.Parse("2006-01-02", out.Steps[0].Date[:10])
	require.NoError(t, err)
	second, err := time.Parse("2006-01-02", out.Steps[1].Date[:10])
	require.NoError(t, err)
	assert.Equal(t, 7*24*time.Hour, second.Sub(first))
}

package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

const (
	previewKeyID    = "key-1"
	previewOtherAcc = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
)

// previewKeyAuth answers the key's constraint check with the real auth matcher.
type previewKeyAuth struct {
	*MockAuthService
	perms []auth.Permission
}

func (a previewKeyAuth) HasAPIKeyPermissionForConstraintsAPI(_ context.Context, _, _, action, resource string, sets []auth.PermissionConstraints) (bool, error) {
	return auth.PermissionsAllowForConstraintSets(a.perms, action, resource, sets)
}

func (a previewKeyAuth) GetAPIKeyEffectivePermissionsAPI(_ context.Context, _, _ string) ([]auth.APIPermission, error) {
	out := make([]auth.APIPermission, len(a.perms))
	for i, p := range a.perms {
		ap := auth.APIPermission{Action: p.Action, Resource: p.Resource}
		if p.Constraints != nil {
			ap.Constraints = &auth.APIPermissionConstraint{
				Accounts:  p.Constraints.AccountIDs,
				Providers: p.Constraints.Providers,
				Services:  p.Constraints.Services,
				Regions:   p.Constraints.Regions,
				MaxAmount: p.Constraints.MaxPurchaseAmount,
			}
		}
		out[i] = ap
	}
	return out, nil
}

// newPreviewKeyFixture calls as a user API key whose own permissions are perms:
// the key's constraint check is answered by the real auth matcher.
func newPreviewKeyFixture(perms []auth.Permission, recs ...config.RecommendationRecord) *previewFixture {
	src, st := e2eFixture(recs...)
	a := new(MockAuthService)
	a.On("HasAPIKeyPermissionAPI", mock.Anything, "k", auth.ActionView, auth.ResourceRecommendations).Return("u-1", previewKeyID, true, nil)
	a.On("GetAllowedAccountsAPI", mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	return &previewFixture{h: &Handler{config: previewStore{rows: st}, auth: previewKeyAuth{MockAuthService: a, perms: perms}, scheduler: previewSched{src: src}}, src: src}
}

func (f *previewFixture) callAsKey(body string) (*PlanPreviewResponse, error) {
	res, err := f.h.previewPlan(context.Background(), &events.LambdaFunctionURLRequest{Headers: map[string]string{"X-API-Key": "k"}, Body: body})
	if err != nil {
		return nil, err
	}
	return res.(*PlanPreviewResponse), nil
}

func TestPreviewPlan_ConstrainedUserAPIKey(t *testing.T) {
	grant := []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourceRecommendations,
		Constraints: &auth.PermissionConstraints{Providers: []string{"aws"}, Services: []string{"rds"}, AccountIDs: []string{e2eAcct}}}}
	denied := map[string]string{
		"other provider": `,"provider":"gcp","service":"compute"`,
		"other service":  `,"service":"ec2"`,
	}
	for name, extra := range denied {
		f := newPreviewKeyFixture(grant, e2eRDS(100))
		_, err := f.callAsKey(previewBody(80, "weekly-25pct", extra))
		requireStatus(t, err, 403)
		assert.Zero(t, f.src.calls, name)
	}
	// Out-of-scope account is refused at requireAccountsAccess with enumeration-safe errNotFound.
	otherAcctFixture := newPreviewKeyFixture(grant, e2eRDS(100))
	_, err := otherAcctFixture.callAsKey(previewBody(80, "weekly-25pct", `,"target_accounts":["`+previewOtherAcc+`"]`))
	assert.ErrorIs(t, err, errNotFound)
	assert.Zero(t, otherAcctFixture.src.calls, "other account")
	out, err := newPreviewKeyFixture(grant, e2eRDS(100)).callAsKey(previewBody(80, "weekly-25pct", ""))
	require.NoError(t, err)
	assert.Equal(t, amountOK, out.AmountStatus)

	regionOnly := []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourceRecommendations, Constraints: &auth.PermissionConstraints{Regions: []string{"us-east-1"}}}}
	_, err = newPreviewKeyFixture(regionOnly, e2eRDS(100)).callAsKey(previewBody(80, "weekly-25pct", ""))
	requireStatus(t, err, 403)
}

func previewGroupsBody(provider, service, recID string) string {
	return fmt.Sprintf(`{"groups":[{"provider":%q,"service":%q,"term":1,"payment":"all-upfront","coverage":80,"recommendation_ids":[%q]}],
		"ramp_schedule":"weekly-25pct","notification_days_before":3,"target_accounts":[%q]}`, provider, service, recID, e2eAcct)
}

func TestPreviewPlan_GroupsOfAnotherProviderUnderAConstrainedGrantAreForbidden(t *testing.T) {
	awsOnly := []auth.Permission{{Action: auth.ActionView, Resource: auth.ResourceRecommendations, Constraints: &auth.PermissionConstraints{Providers: []string{"aws"}}}}
	gcp := e2eRDS(100)
	gcp.ID, gcp.Provider, gcp.Service = "gcp|compute", "gcp", "compute"
	for name, id := range map[string]string{"existing id": "gcp|compute", "missing id": "gcp|nope"} {
		f := newPreviewFixture(t, awsOnly, nil, gcp)
		_, err := f.call(previewGroupsBody("gcp", "compute", id))
		requireStatus(t, err, 403)
		assert.Zero(t, f.src.calls, name)
	}
	out, err := newPreviewFixture(t, awsOnly, nil, e2eRDS(100)).call(previewGroupsBody("aws", "rds", "aws|rds"))
	require.NoError(t, err)
	assert.Equal(t, amountOK, out.AmountStatus)
}

func TestPreviewPlan_AccountCapFiresBeforeTheAccessCheckForAScopedCaller(t *testing.T) {
	f := newPreviewFixture(t, viewRecs, []string{e2eAcct}, e2eRDS(100))
	ids := make([]string, maxPreviewTargetAccounts+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%08d-aaaa-aaaa-aaaa-aaaaaaaaaaaa", i)
	}
	_, err := f.call(previewBody(80, "weekly-25pct", fmt.Sprintf(`,"target_accounts":["%s"]`, strings.Join(ids, `","`))))
	requireStatus(t, err, 400)
}

func TestPreviewPlan_IgnoresMaxStepCommitmentLikeTheSpecSays(t *testing.T) {
	for _, v := range []string{"-1", "1e300"} {
		out, err := newPreviewFixture(t, viewRecs, nil, e2eRDS(100)).call(previewBody(80, "weekly-25pct", `,"max_step_commitment":`+v))
		require.NoError(t, err, v)
		assert.Equal(t, amountOK, out.AmountStatus, v)
	}
}

func TestPlanPreviewRoute_IsNotShadowedByThePlanIDRoutes(t *testing.T) {
	r := NewRouter(&Handler{})
	first := func(method, path string) Route {
		for _, rt := range r.routes {
			if r.matches(rt, method, path) {
				return rt
			}
		}
		t.Fatalf("no route for %s %s", method, path)
		return Route{}
	}
	assert.Equal(t, "/api/plans/preview", first("POST", "/api/plans/preview").ExactPath)
	for _, method := range []string{"GET", "PUT", "PATCH", "DELETE"} {
		rt := first(method, "/api/plans/"+e2eAcct)
		assert.Equal(t, "/api/plans/", rt.PathPrefix, method)
		assert.Empty(t, rt.ExactPath, method)
	}
	assert.Equal(t, "/accounts", first("GET", "/api/plans/"+e2eAcct+"/accounts").PathSuffix)
	assert.Equal(t, "/api/plans/", first("GET", "/api/plans/preview").PathPrefix, "other methods on preview stay plan-id routes")
}

package api //nolint:revive // var-naming: package name "api" is intentional for handler package

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/auth/authtest"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

const (
	apiKeyScopeOwnerID = "aaaa1000-0000-4000-8000-000000000001"
	apiKeyScopeGroupID = "bbbb1000-0000-4000-8000-000000000001"
	apiKeyScopeKeyID   = "cccc1000-0000-4000-8000-000000000001"
	apiKeyScopeRawKey  = "raw-scoped-user-api-key"
	apiKeyScopeAcctA   = "11111111-1111-4111-8111-111111111111"
	apiKeyScopeAcctB   = "22222222-2222-4222-8222-222222222222"
	apiKeyScopeAcctC   = "33333333-3333-4333-8333-333333333333"
	apiKeyScopePlanA   = "44444444-4444-4444-8444-444444444444"
	apiKeyScopePlanB   = "55555555-5555-4555-8555-555555555555"
	apiKeyScopeExecID  = "66666666-6666-4666-8666-666666666666"
)

// apiKeyScopeAuth adapts a real auth.Service to AuthServiceInterface for tests
// that exercise full user-API-key authentication and account-scope resolution.
type apiKeyScopeAuth struct {
	*MockAuthService
	service *auth.Service
}

func (a *apiKeyScopeAuth) ValidateUserAPIKeyAPI(ctx context.Context, apiKey string) (any, any, error) {
	return a.service.ValidateUserAPIKeyAPI(ctx, apiKey)
}

func (a *apiKeyScopeAuth) HasAPIKeyPermissionAPI(ctx context.Context, apiKey, action, resource string) (string, string, bool, error) {
	return a.service.HasAPIKeyPermissionAPI(ctx, apiKey, action, resource)
}

func (a *apiKeyScopeAuth) HasAPIKeyPermissionForConstraintsAPI(ctx context.Context, keyID, userID, action, resource string, sets []auth.PermissionConstraints) (bool, error) {
	return a.service.HasAPIKeyPermissionForConstraintsAPI(ctx, keyID, userID, action, resource, sets)
}

func (a *apiKeyScopeAuth) GetAPIKeyEffectivePermissionsAPI(ctx context.Context, keyID, userID string) ([]auth.APIPermission, error) {
	return a.service.GetAPIKeyEffectivePermissionsAPI(ctx, keyID, userID)
}

func (a *apiKeyScopeAuth) GetAllowedAccountsAPI(ctx context.Context, userID string) ([]string, error) {
	return a.service.ResolveAllowedAccounts(ctx, userID)
}

func (a *apiKeyScopeAuth) RecordAPIKeyUsageAsync(string) {}

func newAdminKeyAuth(ownerAccounts []string, keyActive bool, keyPerms ...auth.Permission) *apiKeyScopeAuth {
	sum := sha256.Sum256([]byte(apiKeyScopeRawKey))
	expires := time.Now().Add(24 * time.Hour)
	key := &auth.UserAPIKey{
		ID: apiKeyScopeKeyID, UserID: apiKeyScopeOwnerID,
		KeyHash: base64.RawURLEncoding.EncodeToString(sum[:]), IsActive: keyActive,
		ExpiresAt: &expires, Permissions: keyPerms,
	}
	store := new(authtest.MockStore)
	store.On("GetAPIKeyByHash", mock.Anything, key.KeyHash).Return(key, nil).Maybe()
	store.On("GetAPIKeyByID", mock.Anything, apiKeyScopeKeyID).Return(key, nil).Maybe()
	store.On("GetUserByID", mock.Anything, apiKeyScopeOwnerID).Return(&auth.User{
		ID: apiKeyScopeOwnerID, Email: "owner@example.test", Active: true, GroupIDs: []string{apiKeyScopeGroupID},
	}, nil).Maybe()
	store.On("GetGroup", mock.Anything, apiKeyScopeGroupID).Return(&auth.Group{
		ID: apiKeyScopeGroupID, AllowedAccounts: ownerAccounts,
		Permissions: []auth.Permission{{Action: auth.ActionAdmin, Resource: auth.ResourceAll}},
	}, nil).Maybe()

	return &apiKeyScopeAuth{
		MockAuthService: new(MockAuthService),
		service:         auth.NewService(auth.ServiceConfig{Store: store, CSRFKey: authtest.TestCSRFKey()}),
	}
}

func apiKeyScopeAccounts() []config.CloudAccount {
	return []config.CloudAccount{
		{ID: apiKeyScopeAcctA, Name: "acct-a", Provider: "aws", ExternalID: "ext-a"},
		{ID: apiKeyScopeAcctB, Name: "acct-b", Provider: "aws", ExternalID: "ext-b"},
	}
}

func apiKeyScopePerm(action, resource string, accts ...string) auth.Permission {
	p := auth.Permission{Action: action, Resource: resource}
	if len(accts) > 0 {
		p.Constraints = &auth.PermissionConstraints{AccountIDs: accts}
	}
	return p
}

func apiKeyRequest(method, path string) *events.LambdaFunctionURLRequest {
	return &events.LambdaFunctionURLRequest{
		Headers:               map[string]string{"X-API-Key": apiKeyScopeRawKey},
		QueryStringParameters: map[string]string{},
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: method, Path: path},
		},
	}
}

func TestAPIKeyAccountConstraints_HistoryFiltersToKeyAccounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	acctA, acctB := apiKeyScopeAcctA, apiKeyScopeAcctB
	authSvc := newAdminKeyAuth([]string{"*"}, true, apiKeyScopePerm(auth.ActionView, auth.ResourcePurchases, acctA))

	rows := []config.PurchaseHistoryRecord{
		{PurchaseID: "purchase-a", Provider: "aws", AccountID: "ext-a", CloudAccountID: &acctA, Status: "completed", Timestamp: time.Now()},
		{PurchaseID: "purchase-b", Provider: "aws", AccountID: "ext-b", CloudAccountID: &acctB, Status: "completed", Timestamp: time.Now()},
	}
	store := new(MockConfigStore)
	store.On("ListPurchaseHistoryPage", mock.Anything, mock.Anything, mock.Anything).Return(rows, nil)
	store.On("GetExecutionsByStatuses", mock.Anything, mock.Anything, mock.Anything).Return([]config.PurchaseExecution{}, nil)
	store.ListCloudAccountsFn = func(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
		return apiKeyScopeAccounts(), nil
	}

	resp, err := (&Handler{auth: authSvc, config: store}).HandleRequest(ctx, apiKeyRequest(http.MethodGet, "/api/history"))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", resp.Body)

	var body HistoryResponse
	require.NoError(t, json.Unmarshal([]byte(resp.Body), &body))
	ids := make([]string, 0, len(body.Purchases))
	for _, p := range body.Purchases {
		ids = append(ids, p.PurchaseID)
	}
	assert.Equal(t, []string{"purchase-a"}, ids)
}

func TestAPIKeyAccountConstraints_InventoryFiltersToKeyAccounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	acctA, acctB := apiKeyScopeAcctA, apiKeyScopeAcctB
	authSvc := newAdminKeyAuth([]string{"*"}, true, apiKeyScopePerm(auth.ActionView, auth.ResourcePurchases, acctA))

	now := time.Now()
	rows := []config.PurchaseHistoryRecord{
		{PurchaseID: "commit-a", Provider: "aws", Service: "ec2", Term: 12, AccountID: "ext-a", CloudAccountID: &acctA, Status: "completed", Timestamp: now},
		{PurchaseID: "commit-b", Provider: "aws", Service: "ec2", Term: 12, AccountID: "ext-b", CloudAccountID: &acctB, Status: "completed", Timestamp: now},
	}
	store := new(MockConfigStore)
	store.On("GetActivePurchaseHistory", mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(rows, nil)
	store.ListCloudAccountsFn = func(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
		return apiKeyScopeAccounts(), nil
	}

	resp, err := (&Handler{auth: authSvc, config: store}).HandleRequest(ctx, apiKeyRequest(http.MethodGet, "/api/inventory/commitments"))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", resp.Body)

	var body InventoryCommitmentsResponse
	require.NoError(t, json.Unmarshal([]byte(resp.Body), &body))
	ids := make([]string, 0, len(body.Commitments))
	for _, c := range body.Commitments {
		ids = append(ids, c.ID)
	}
	assert.Equal(t, []string{"ext-a:commit-a"}, ids)
}

func TestAPIKeyAccountConstraints_ListPlansFiltersToKeyAccounts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	authSvc := newAdminKeyAuth([]string{"*"}, true, apiKeyScopePerm(auth.ActionView, auth.ResourcePlans, apiKeyScopeAcctA))

	var seenFilter config.PurchasePlanFilter
	store := new(MockConfigStore)
	store.On("ListPurchasePlans", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		seenFilter = args.Get(1).(config.PurchasePlanFilter)
	}).Return([]config.PurchasePlan{{ID: apiKeyScopePlanA, Name: "plan-a"}}, nil)
	store.On("CountExecutionsByPlanAndStatus", mock.Anything, mock.Anything, mock.Anything).Return(map[string]config.ExecutionStatusCounts{}, nil)
	store.ListCloudAccountsFn = func(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
		return apiKeyScopeAccounts(), nil
	}

	resp, err := (&Handler{auth: authSvc, config: store}).HandleRequest(ctx, apiKeyRequest(http.MethodGet, "/api/plans"))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", resp.Body)
	assert.Equal(t, []string{apiKeyScopeAcctA}, seenFilter.AccountIDs)
	assert.False(t, seenFilter.IncludeUnassigned)
}

func TestAPIKeyAccountConstraints_DeletePlanRefusesOutOfScopeAccount(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	authSvc := newAdminKeyAuth([]string{"*"}, true, apiKeyScopePerm(auth.ActionDelete, auth.ResourcePlans, apiKeyScopeAcctA))

	t.Run("plan targeting account B is refused", func(t *testing.T) {
		store := new(MockConfigStore)
		store.On("GetPlanAccounts", mock.Anything, apiKeyScopePlanB).
			Return([]config.CloudAccount{{ID: apiKeyScopeAcctB, Name: "acct-b", Provider: "aws"}}, nil).Maybe()
		store.On("DeletePurchasePlan", mock.Anything, apiKeyScopePlanB).Return(nil).Maybe()
		store.ListCloudAccountsFn = func(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
			return apiKeyScopeAccounts(), nil
		}

		resp, err := (&Handler{auth: authSvc, config: store}).HandleRequest(ctx, apiKeyRequest(http.MethodDelete, "/api/plans/"+apiKeyScopePlanB))
		require.NoError(t, err)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, "body: %s", resp.Body)
		store.AssertNotCalled(t, "DeletePurchasePlan", mock.Anything, apiKeyScopePlanB)
	})

	t.Run("plan targeting account A is allowed", func(t *testing.T) {
		store := new(MockConfigStore)
		store.On("GetPlanAccounts", mock.Anything, apiKeyScopePlanA).
			Return([]config.CloudAccount{{ID: apiKeyScopeAcctA, Name: "acct-a", Provider: "aws"}}, nil).Once()
		store.On("DeletePurchasePlan", mock.Anything, apiKeyScopePlanA).Return(nil).Once()
		store.ListCloudAccountsFn = func(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
			return apiKeyScopeAccounts(), nil
		}

		resp, err := (&Handler{auth: authSvc, config: store}).HandleRequest(ctx, apiKeyRequest(http.MethodDelete, "/api/plans/"+apiKeyScopePlanA))
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, resp.StatusCode, "body: %s", resp.Body)
		store.AssertExpectations(t)
	})
}

func TestAPIKeyAccountConstraints_MultiPermissionNoCrossResourceWidening(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	acctA, acctB := apiKeyScopeAcctA, apiKeyScopeAcctB
	authSvc := newAdminKeyAuth([]string{"*"}, true,
		apiKeyScopePerm(auth.ActionView, auth.ResourcePlans, acctA),
		apiKeyScopePerm(auth.ActionView, auth.ResourcePurchases, acctB),
		apiKeyScopePerm(auth.ActionView, auth.ResourceConfig),
	)

	var seenPlanFilter config.PurchasePlanFilter
	store := new(MockConfigStore)
	store.On("ListPurchasePlans", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		seenPlanFilter = args.Get(1).(config.PurchasePlanFilter)
	}).Return([]config.PurchasePlan{}, nil)
	store.On("ListPurchaseHistoryPage", mock.Anything, mock.Anything, mock.Anything).Return([]config.PurchaseHistoryRecord{
		{PurchaseID: "purchase-a", Provider: "aws", AccountID: "ext-a", CloudAccountID: &acctA, Status: "completed", Timestamp: time.Now()},
		{PurchaseID: "purchase-b", Provider: "aws", AccountID: "ext-b", CloudAccountID: &acctB, Status: "completed", Timestamp: time.Now()},
	}, nil)
	store.On("GetExecutionsByStatuses", mock.Anything, mock.Anything, mock.Anything).Return([]config.PurchaseExecution{}, nil)
	store.ListCloudAccountsFn = func(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
		return apiKeyScopeAccounts(), nil
	}

	h := &Handler{auth: authSvc, config: store}

	plansResp, err := h.HandleRequest(ctx, apiKeyRequest(http.MethodGet, "/api/plans"))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, plansResp.StatusCode, "body: %s", plansResp.Body)
	assert.Equal(t, []string{acctA}, seenPlanFilter.AccountIDs)
	assert.False(t, seenPlanFilter.IncludeUnassigned)

	histResp, err := h.HandleRequest(ctx, apiKeyRequest(http.MethodGet, "/api/history"))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, histResp.StatusCode, "body: %s", histResp.Body)
	var histBody HistoryResponse
	require.NoError(t, json.Unmarshal([]byte(histResp.Body), &histBody))
	require.Len(t, histBody.Purchases, 1)
	assert.Equal(t, "purchase-b", histBody.Purchases[0].PurchaseID)
}

func TestAPIKeyAccountConstraints_DeletePlannedPurchaseUsesPlanUpdateScope(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	acctA, owner := apiKeyScopeAcctA, apiKeyScopeOwnerID
	authSvc := newAdminKeyAuth([]string{"*"}, true,
		apiKeyScopePerm(auth.ActionCancelOwn, auth.ResourcePurchases),
		apiKeyScopePerm(auth.ActionUpdate, auth.ResourcePlans, acctA),
	)

	exec := &config.PurchaseExecution{
		ExecutionID:     apiKeyScopeExecID,
		PlanID:          apiKeyScopePlanA,
		Status:          "pending",
		CloudAccountID:  &acctA,
		CreatedByUserID: &owner,
		ScheduledDate:   time.Now().Add(48 * time.Hour),
		Recommendations: []config.RecommendationRecord{{
			ID: "rec-1", Provider: "aws", Service: "ec2", Region: "us-east-1", CloudAccountID: &acctA, UpfrontCost: 100,
		}},
	}
	canceled := *exec
	canceled.Status = config.StatusCanceled
	store := new(MockConfigStore)
	store.On("GetExecutionByID", mock.Anything, apiKeyScopeExecID).Return(exec, nil)
	store.On("GetPlanAccounts", mock.Anything, apiKeyScopePlanA).Return(apiKeyScopeAccounts(), nil).Maybe()
	store.On("GetPurchasePlan", mock.Anything, apiKeyScopePlanA).Return(&config.PurchasePlan{ID: apiKeyScopePlanA, Enabled: true}, nil).Maybe()
	store.On("TransitionExecutionStatus", mock.Anything, apiKeyScopeExecID, mock.Anything, config.StatusCanceled, mock.Anything).Return(&canceled, nil).Maybe()
	store.On("UpdatePurchasePlan", mock.Anything, mock.Anything).Return(nil).Maybe()
	store.ListCloudAccountsFn = func(context.Context, config.CloudAccountFilter) ([]config.CloudAccount, error) {
		return apiKeyScopeAccounts(), nil
	}

	resp, err := (&Handler{auth: authSvc, config: store}).HandleRequest(ctx, apiKeyRequest(http.MethodDelete, "/api/purchases/planned/"+apiKeyScopeExecID))
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "body: %s", resp.Body)
	assert.Contains(t, resp.Body, "every account on the ladder")
	store.AssertNotCalled(t, "TransitionExecutionStatus", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	store.AssertNotCalled(t, "UpdatePurchasePlan", mock.Anything, mock.Anything)
}

func TestGetAccountScope_UserAPIKeyEdgeCases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	keySess := &Session{
		UserID:             apiKeyScopeOwnerID,
		UserAPIKeyID:       apiKeyScopeKeyID,
		UserAPIKeyActions:  []string{auth.ActionView},
		UserAPIKeyResource: auth.ResourcePlans,
	}

	t.Run("untagged user API key session fails closed", func(t *testing.T) {
		h := &Handler{auth: newAdminKeyAuth([]string{"*"}, true,
			apiKeyScopePerm(auth.ActionView, auth.ResourcePlans, apiKeyScopeAcctA),
			apiKeyScopePerm(auth.ActionView, auth.ResourceConfig),
		)}
		for _, tc := range []struct {
			sess *Session
			name string
		}{
			{&Session{UserID: apiKeyScopeOwnerID, UserAPIKeyID: apiKeyScopeKeyID}, "empty actions and resource"},
			{&Session{UserID: apiKeyScopeOwnerID, UserAPIKeyID: apiKeyScopeKeyID, UserAPIKeyActions: []string{auth.ActionView}}, "empty resource"},
			{&Session{UserID: apiKeyScopeOwnerID, UserAPIKeyID: apiKeyScopeKeyID, UserAPIKeyActions: []string{""}, UserAPIKeyResource: auth.ResourcePlans}, "blank action entry"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				scope, err := h.getAccountScope(ctx, tc.sess)
				require.Error(t, err)
				assert.False(t, scope.AllowsAll())
				assert.False(t, scope.Allows(apiKeyScopeAcctA, ""))
			})
		}
	})

	t.Run("disjoint owner and key accounts denies both", func(t *testing.T) {
		h := &Handler{auth: newAdminKeyAuth([]string{apiKeyScopeAcctA}, true, apiKeyScopePerm(auth.ActionView, auth.ResourcePlans, apiKeyScopeAcctB))}
		scope, err := h.getAccountScope(ctx, keySess)
		require.NoError(t, err)
		assert.False(t, scope.AllowsAll(), "disjoint intersection must never become unrestricted")
		assert.False(t, scope.Allows(apiKeyScopeAcctA, ""))
		assert.False(t, scope.Allows(apiKeyScopeAcctB, ""))
	})

	t.Run("key lookup error fails closed", func(t *testing.T) {
		m := new(MockAuthService)
		m.On("GetAllowedAccountsAPI", ctx, apiKeyScopeOwnerID).Return([]string{"*"}, nil)
		m.On("GetAPIKeyEffectivePermissionsAPI", ctx, apiKeyScopeKeyID, apiKeyScopeOwnerID).Return(nil, errors.New("db unavailable"))
		scope, err := (&Handler{auth: m}).getAccountScope(ctx, keySess)
		require.Error(t, err)
		assert.False(t, scope.AllowsAll())
		assert.False(t, scope.Allows(apiKeyScopeAcctA, ""))
	})

	t.Run("revoked key fails closed", func(t *testing.T) {
		h := &Handler{auth: newAdminKeyAuth([]string{"*"}, false, apiKeyScopePerm(auth.ActionView, auth.ResourcePlans))}
		scope, err := h.getAccountScope(ctx, keySess)
		require.Error(t, err)
		assert.False(t, scope.AllowsAll())
		assert.False(t, scope.Allows(apiKeyScopeAcctA, ""))
	})

	t.Run("unrestricted owner and key restricted to A", func(t *testing.T) {
		h := &Handler{auth: newAdminKeyAuth([]string{"*"}, true, apiKeyScopePerm(auth.ActionView, auth.ResourcePlans, apiKeyScopeAcctA))}
		scope, err := h.getAccountScope(ctx, keySess)
		require.NoError(t, err)
		assert.False(t, scope.AllowsAll())
		assert.True(t, scope.Allows(apiKeyScopeAcctA, ""))
		assert.False(t, scope.Allows(apiKeyScopeAcctB, ""))
	})

	t.Run("restricted owner A and B with unrestricted key stays A and B", func(t *testing.T) {
		h := &Handler{auth: newAdminKeyAuth([]string{apiKeyScopeAcctA, apiKeyScopeAcctB}, true, apiKeyScopePerm(auth.ActionView, auth.ResourcePlans))}
		scope, err := h.getAccountScope(ctx, keySess)
		require.NoError(t, err)
		assert.False(t, scope.AllowsAll())
		assert.True(t, scope.Allows(apiKeyScopeAcctA, ""))
		assert.True(t, scope.Allows(apiKeyScopeAcctB, ""))
		assert.False(t, scope.Allows(apiKeyScopeAcctC, ""))
	})

	t.Run("stateless admin API key stays unrestricted", func(t *testing.T) {
		scope, err := (&Handler{auth: new(MockAuthService)}).getAccountScope(ctx, &Session{UserID: apiKeyAdminUserID})
		require.NoError(t, err)
		assert.True(t, scope.AllowsAll())
	})
}

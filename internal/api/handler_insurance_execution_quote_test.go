package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/secrets"
)

const (
	execQuoteID = "66666666-6666-4666-8666-666666666666"
	sizedItem   = `"selected_commitment":0.25`
)

func execQuotePath(execID, recID string) string {
	return "/api/insurance/executions/" + execID + "/recommendations/" + recID
}

type tapTransport struct {
	next http.RoundTripper
	seen []string
}

func (t *tapTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	body := ""
	if r.Body != nil {
		raw, _ := io.ReadAll(r.Body)
		body = string(raw)
		r.Body = io.NopCloser(strings.NewReader(body))
	}
	t.seen = append(t.seen, r.Method+" "+r.URL.String()+" "+body)
	return t.next.RoundTrip(r)
}

type execQuoteRig struct {
	h     *Handler
	v     *routeVendor
	tap   *tapTransport
	keys  *keyCounter
	store *MockConfigStore
	exec  *config.PurchaseExecution
}

// sizedExecution persists the recommendation at 0.25 while the live row (recRecord) holds 0.5.
func newExecQuoteRig(t *testing.T) *execQuoteRig {
	t.Helper()
	v := &routeVendor{cmpBody: routeCmpBody("0.25"), lineItemPages: [][]string{{strings.Replace(routeItemJSON, `"selected_commitment":0.5`, sizedItem, 1)}}}
	h, _ := routeRig(t, v)
	tap := &tapTransport{next: v}
	keys := &keyCounter{InsuranceProvider: archera.NewProvider(archera.SettingsFromEnv(), secrets.NewEnvResolver(), &http.Client{Transport: tap})}
	h.insurance = keys
	store := new(MockConfigStore)
	h.config = store
	rec := recRecord()
	rec.ID = recRouteID
	rec.Selected = true
	rec.Details = []byte(strings.Replace(string(rec.Details), `"hourly_commitment":0.5`, `"hourly_commitment":0.25`, 1))
	exec := &config.PurchaseExecution{ExecutionID: execQuoteID, Status: "pending", Recommendations: []config.RecommendationRecord{rec}}
	return &execQuoteRig{h: h, v: v, tap: tap, keys: keys, store: store, exec: exec}
}

func (r *execQuoteRig) found() {
	r.store.On("GetExecutionByID", mock.Anything, execQuoteID).Return(r.exec, nil)
}

func (r *execQuoteRig) get(ctx context.Context, execID, recID string) (any, error) {
	return NewRouter(r.h).Route(ctx, "GET", execQuotePath(execID, recID), &events.LambdaFunctionURLRequest{})
}

func (r *execQuoteRig) requireNoVendorTraffic(t *testing.T) {
	t.Helper()
	require.Empty(t, r.v.paths)
	require.Zero(t, r.keys.keys)
}

func requireExecutionNotRead(t *testing.T, store *MockConfigStore) {
	t.Helper()
	store.AssertNotCalled(t, "GetExecutionByID", mock.Anything, mock.Anything)
}

func TestExecutionQuote_QuotesTheSizedAmountNotTheLiveRow(t *testing.T) {
	r := newExecQuoteRig(t)
	r.found()
	res, err := r.get(adminCtx(), execQuoteID, recRouteID)
	require.NoError(t, err)
	dto := res.(*archera.RecommendationComparisonDTO)
	require.Equal(t, archera.ResourceAssociated, dto.Status)
	require.Equal(t, recRouteID, dto.RecommendationID)
	require.Equal(t, "0.25", *dto.Current.HourlySelectedCommitment)
	require.Equal(t, 1, r.v.count("/comparison"))
}

func TestExecutionQuote_LiveAmountLineItemDoesNotMatchTheSizedRecommendation(t *testing.T) {
	r := newExecQuoteRig(t)
	r.v.lineItemPages = [][]string{{routeItemJSON}}
	r.found()
	res, err := r.get(adminCtx(), execQuoteID, recRouteID)
	require.NoError(t, err)
	dto := res.(*archera.RecommendationComparisonDTO)
	require.Equal(t, archera.MatchUnavailable, dto.Status)
	require.Nil(t, dto.Current)
	require.Equal(t, recRouteID, dto.RecommendationID)
	require.Zero(t, r.v.count("/comparison"))
}

func TestExecutionQuote_IneligibleIs422BeforeAnyVendorOrKeyRead(t *testing.T) {
	r := newExecQuoteRig(t)
	r.exec.Recommendations[0].Details = []byte(`{}`)
	r.found()
	_, err := r.get(adminCtx(), execQuoteID, recRouteID)
	requireStatus(t, err, 422)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_RecommendationOutsideTheExecutionIs404(t *testing.T) {
	r := newExecQuoteRig(t)
	r.found()
	_, err := r.get(adminCtx(), execQuoteID, "77777777-7777-4777-8777-777777777777")
	require.ErrorIs(t, err, errNotFound)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_RequiresASession(t *testing.T) {
	r := newExecQuoteRig(t)
	r.h.auth = new(MockAuthService)
	req := &events.LambdaFunctionURLRequest{QueryStringParameters: map[string]string{"token": "approval-token"}}
	_, err := NewRouter(r.h).Route(context.Background(), "GET", execQuotePath(execQuoteID, recRouteID), req)
	requireStatus(t, err, 401)
	requireExecutionNotRead(t, r.store)
	r.requireNoVendorTraffic(t)
}

func allowInsurance(m *MockAuthService, scopes ...[]string) {
	m.On("HasPermissionAPI", mock.Anything, "u1", "view", "recommendations").Return(true, nil)
	m.On("HasPermissionForConstraintsAPI", mock.Anything, "u1", "view", "recommendations", mock.MatchedBy(isGlobalSet)).Return(true, nil)
	for _, s := range scopes {
		m.On("GetAllowedAccountsAPI", mock.Anything, "u1").Return(s, nil).Once()
	}
}

func TestExecutionQuote_AuthzRefusalsReachNeitherTheExecutionNorTheVendor(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(*MockAuthService)
		want  int
	}{
		"no view:recommendations": {want: 403, setup: func(m *MockAuthService) {
			m.On("HasPermissionAPI", mock.Anything, "u1", "view", "recommendations").Return(false, nil)
		}},
		"scoped session": {want: 404, setup: func(m *MockAuthService) {
			m.On("HasPermissionAPI", mock.Anything, "u1", "view", "recommendations").Return(true, nil)
			m.On("GetAllowedAccountsAPI", mock.Anything, "u1").Return([]string{"acct-1"}, nil)
		}},
		"constrained recommendations grant": {want: 404, setup: func(m *MockAuthService) {
			m.On("HasPermissionAPI", mock.Anything, "u1", "view", "recommendations").Return(true, nil)
			m.On("GetAllowedAccountsAPI", mock.Anything, "u1").Return([]string(nil), nil)
			m.On("HasPermissionForConstraintsAPI", mock.Anything, "u1", "view", "recommendations", mock.Anything).Return(false, nil)
		}},
		"no view:purchases": {want: 403, setup: func(m *MockAuthService) {
			allowInsurance(m, nil)
			m.On("HasPermissionAPI", mock.Anything, "u1", "view", "purchases").Return(false, nil)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newExecQuoteRig(t)
			m := new(MockAuthService)
			t.Cleanup(func() { m.AssertExpectations(t) })
			tc.setup(m)
			r.h.auth = m
			_, err := r.get(sessionPrincipalCtx(), execQuoteID, recRouteID)
			if tc.want == 404 {
				require.ErrorIs(t, err, errNotFound)
			} else {
				requireStatus(t, err, tc.want)
			}
			requireExecutionNotRead(t, r.store)
			r.requireNoVendorTraffic(t)
		})
	}
}

func TestExecutionQuote_ExecutionOutsideThePurchaseScopeIs404(t *testing.T) {
	r := newExecQuoteRig(t)
	other := "acct-2"
	r.exec.CloudAccountID = &other
	r.found()
	r.store.On("GetCloudAccount", mock.Anything, other).Return(&config.CloudAccount{ID: other}, nil)
	m := new(MockAuthService)
	t.Cleanup(func() { m.AssertExpectations(t) })
	allowInsurance(m, nil, []string{"acct-1"})
	m.On("HasPermissionAPI", mock.Anything, "u1", "view", "purchases").Return(true, nil)
	r.h.auth = m
	_, err := r.get(sessionPrincipalCtx(), execQuoteID, recRouteID)
	require.ErrorIs(t, err, errNotFound)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_SessionWithBothGrantsGetsTheQuote(t *testing.T) {
	r := newExecQuoteRig(t)
	r.found()
	m := new(MockAuthService)
	t.Cleanup(func() { m.AssertExpectations(t) })
	allowInsurance(m, nil, nil)
	m.On("HasPermissionAPI", mock.Anything, "u1", "view", "purchases").Return(true, nil)
	r.h.auth = m
	res, err := r.get(sessionPrincipalCtx(), execQuoteID, recRouteID)
	require.NoError(t, err)
	require.Equal(t, archera.ResourceAssociated, res.(*archera.RecommendationComparisonDTO).Status)
}

func TestExecutionQuote_ConstrainedAPIKeyGets404(t *testing.T) {
	r := newExecQuoteRig(t)
	m := new(MockAuthService)
	t.Cleanup(func() { m.AssertExpectations(t) })
	m.On("HasAPIKeyPermissionAPI", mock.Anything, "user-key", "view", "recommendations").Return("u2", "key-1", true, nil)
	m.On("GetAllowedAccountsAPI", mock.Anything, "u2").Return([]string(nil), nil)
	m.allowAPIKeyScope("key-1", "u2", [2]string{"view", "recommendations"})
	m.On("HasAPIKeyPermissionForConstraintsAPI", mock.Anything, "key-1", "u2", "view", "recommendations", mock.MatchedBy(isGlobalSet)).Return(false, nil)
	r.h.auth = m
	ctx := contextWithPrincipal(context.Background(), &Principal{Kind: PrincipalUserAPIKey, UserID: "u2", APIKeyID: "key-1"})
	req := &events.LambdaFunctionURLRequest{Headers: map[string]string{"x-api-key": "user-key"}}
	_, err := NewRouter(r.h).Route(ctx, "GET", execQuotePath(execQuoteID, recRouteID), req)
	require.ErrorIs(t, err, errNotFound)
	requireExecutionNotRead(t, r.store)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_BadIdentifiersAre400BeforeAnyRead(t *testing.T) {
	r := newExecQuoteRig(t)
	for _, p := range [][2]string{{"x", recRouteID}, {execQuoteID, "x"}, {"", recRouteID}} {
		_, err := r.get(adminCtx(), p[0], p[1])
		requireStatus(t, err, 400)
	}
	requireExecutionNotRead(t, r.store)
	r.requireNoVendorTraffic(t)
}

func TestExecutionQuote_SharesTheRecommendationRouteBudgetAndSpendsItFirst(t *testing.T) {
	r := newExecQuoteRig(t)
	r.h.rateLimiter = NewInMemoryRateLimiter()
	m := new(MockAuthService)
	t.Cleanup(func() { m.AssertExpectations(t) })
	allowInsurance(m, nil)
	r.h.auth = m
	for i := 0; i < 30; i++ {
		require.NoError(t, r.h.checkInsuranceQuoteRateLimit(context.Background(), "u1"))
	}
	_, err := r.get(sessionPrincipalCtx(), execQuoteID, recRouteID)
	requireStatus(t, err, 429)
	ce, _ := IsClientError(err)
	require.Equal(t, "too many requests, please try again later", ce.message)
	require.Equal(t, "60", ce.headers["Retry-After"])
	requireExecutionNotRead(t, r.store)
	r.requireNoVendorTraffic(t)
}

package api

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/secrets"
)

func catalogGateHandler(t *testing.T, ct *catalogTransport, accounts []string) *Handler {
	t.Helper()
	completeEnv(t)
	m := new(MockAuthService)
	m.On("HasPermissionAPI", mock.Anything, mock.Anything, "view", "recommendations").Return(true, nil)
	m.On("GetAllowedAccountsAPI", mock.Anything, mock.Anything).Return(accounts, nil)
	m.On("HasPermissionForConstraintsAPI", mock.Anything, mock.Anything, "view", "recommendations", mock.Anything).Return(true, nil)
	p := archera.NewProvider(archera.SettingsFromEnv(), secrets.NewEnvResolver(), &http.Client{Transport: ct})
	return NewHandler(HandlerConfig{Insurance: p, AuthService: m, RateLimiter: NewInMemoryRateLimiter()})
}

func TestCatalogQuote_FlagOffDoesNotAnswerBeforeTheAccessGate(t *testing.T) {
	t.Setenv(EnvArcheraBetaCatalogEnabled, "false")
	ct := newCatalogTransport(t)

	h := catalogGateHandler(t, ct, nil)
	_, err := h.getInsuranceCatalogQuote(t.Context(), catalogReq())
	require.Error(t, err)
	if ce, ok := IsClientError(err); ok {
		assert.NotContains(t, ce.message, EnvArcheraBetaCatalogEnabled, "no-session caller must not learn the flag state")
	}

	h = catalogGateHandler(t, ct, []string{"acct-1"})
	_, err = h.getInsuranceCatalogQuote(sessionPrincipalCtx(), catalogReq())
	assert.ErrorIs(t, err, errNotFound, "scoped session gets the plain 404, not the flag text")
	assert.Empty(t, ct.reqs)
}

func TestCatalogQuote_RateLimitedIs429WithoutVendorCall(t *testing.T) {
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")
	ct := newCatalogTransport(t)
	h := catalogGateHandler(t, ct, nil)
	for i := 0; i < 30; i++ {
		require.NoError(t, h.checkInsuranceQuoteRateLimit(t.Context(), "u1"))
	}

	_, err := h.getInsuranceCatalogQuote(sessionPrincipalCtx(), catalogReq())

	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 429, ce.code)
	assert.Equal(t, "60", ce.headers["Retry-After"])
	assert.Empty(t, ct.reqs)
}

func TestCatalogQuote_InvalidRequestSpendsNoBudget(t *testing.T) {
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")
	ct := newCatalogTransport(t)
	h := catalogGateHandler(t, ct, nil)
	for i := 0; i < 31; i++ {
		_, err := h.getInsuranceCatalogQuote(sessionPrincipalCtx(), catalogReq("count", "0"))
		ce, ok := IsClientError(err)
		require.True(t, ok)
		require.Equal(t, 400, ce.code, "request %d", i+1)
	}
	_, err := h.getInsuranceCatalogQuote(sessionPrincipalCtx(), catalogReq())
	require.NoError(t, err)
}

package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCatalogQuote_RoutedAndDisabledIs404(t *testing.T) {
	ct := newCatalogTransport(t)
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "false")
	_, err := NewRouter(h).Route(adminCtx(), "GET", "/api/insurance/catalog-quote", catalogReq())
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 404, ce.code)
}

func TestCatalogQuote_RoutedSuccess(t *testing.T) {
	ct := newCatalogTransport(t)
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	res, err := NewRouter(h).Route(adminCtx(), "GET", "/api/insurance/catalog-quote", catalogReq())
	require.NoError(t, err)
	out, ok := res.(*CatalogQuoteResponse)
	require.True(t, ok)
	assert.Equal(t, "quote", out.Status)
}

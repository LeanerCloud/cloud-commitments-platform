package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/insurance"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/secrets"
)

// Fixtures are spec-derived Beta v1 bodies, pending live verification (#798).

type catalogTransport struct {
	t      *testing.T
	skus   string
	cmp    string
	reqs   []*http.Request
	status int
}

func (c *catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.reqs = append(c.reqs, r)
	assert.Equal(c.t, "api.archera.ai", r.URL.Host)
	h := http.Header{}
	body := c.cmp
	if strings.HasSuffix(r.URL.Path, "/catalog/skus") {
		h.Set("X-Pagination", `{"total":1,"total_pages":1,"page":1,"first_page":1,"last_page":1}`)
		body = c.skus
	}
	code := c.status
	if code == 0 {
		code = 200
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func catalogFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err)
	return string(b)
}

func catalogHandler(t *testing.T, ct *catalogTransport) *Handler {
	t.Helper()
	s := completeEnv(t)
	p := archera.NewProvider(s, secrets.NewEnvResolver(), &http.Client{Transport: ct})
	return NewHandler(HandlerConfig{Insurance: p})
}

func catalogReq(kv ...string) *events.LambdaFunctionURLRequest {
	q := map[string]string{
		"region": "us-east-1", "instance_type": "m5.large", "count": "2",
		"term_years": "1", "payment_option": "no-upfront",
	}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] == "-" {
			delete(q, kv[i])
		} else {
			q[kv[i]] = kv[i+1]
		}
	}
	return &events.LambdaFunctionURLRequest{QueryStringParameters: q}
}

func newCatalogTransport(t *testing.T) *catalogTransport {
	return &catalogTransport{
		t:    t,
		skus: catalogFixture(t, "archera_catalog_skus_ec2.json"),
		cmp:  catalogFixture(t, "archera_catalog_offer_comparison_ec2.json"),
	}
}

func TestCatalogQuote_DisabledByDefaultMakesNoVendorCall(t *testing.T) {
	for _, val := range []string{"", "false", "0", "nope"} {
		t.Run("flag="+val, func(t *testing.T) {
			ct := newCatalogTransport(t)
			h := catalogHandler(t, ct)
			t.Setenv(EnvArcheraBetaCatalogEnabled, val)

			_, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())

			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 404, ce.code)
			assert.Contains(t, ce.message, EnvArcheraBetaCatalogEnabled+"=true")
			assert.Contains(t, ce.message, "#798")
			assert.Empty(t, ct.reqs)
		})
	}
}

func TestCatalogQuote_SuccessWithSpecDerivedFixtures(t *testing.T) {
	ct := newCatalogTransport(t)
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	out, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
	require.NoError(t, err)
	assert.Equal(t, "quote", out.Status)
	require.NotNil(t, out.Quote)
	assert.Equal(t, "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", out.Quote.SKUID)
	assert.Equal(t, int64(2), out.Quote.Quantity)
	assert.NotEmpty(t, out.NonGatingDisclosure)
	assert.NotEmpty(t, out.SponsorshipDisclosure)
	assert.Contains(t, out.SpecDerivedNotice, "#798")
	assert.Contains(t, out.Message, "not a bindable quote")

	require.Len(t, ct.reqs, 2)
	for _, r := range ct.reqs {
		assert.Contains(t, r.URL.Path, "/beta/v1/org/"+insTestOrg+"/catalog/skus")
		assert.Equal(t, insTestKey, r.Header.Get("x-api-key"))
		assert.NotContains(t, r.URL.RawQuery, "account")
	}
}

func TestCatalogQuote_NonQuoteStatusesCarryNoFigures(t *testing.T) {
	ct := newCatalogTransport(t)
	ct.cmp = catalogFixture(t, "archera_catalog_offer_comparison_errors.json")
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	out, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
	require.NoError(t, err)
	assert.Equal(t, "unavailable", out.Status)
	assert.Nil(t, out.Quote)
	assert.NotEmpty(t, out.Reason)
}

func TestCatalogQuote_RejectsInvalidInputBeforeAnyVendorCall(t *testing.T) {
	cases := map[string][]string{
		"missing region":      {"region", "-"},
		"region whitespace":   {"region", "us east"},
		"missing type":        {"instance_type", "-"},
		"count zero":          {"count", "0"},
		"count not a number":  {"count", "abc"},
		"count missing":       {"count", "-"},
		"term two":            {"term_years", "2"},
		"term missing":        {"term_years", "-"},
		"payment unknown":     {"payment_option", "monthly"},
		"payment missing":     {"payment_option", "-"},
		"platform unknown":    {"platform", "Plan9"},
		"tenancy unknown":     {"tenancy", "host"},
		"control in instance": {"instance_type", "m5.large\x00"},
		"count too large":     {"count", "100001"},
	}
	for name, kv := range cases {
		t.Run(name, func(t *testing.T) {
			ct := newCatalogTransport(t)
			h := catalogHandler(t, ct)
			t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

			_, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq(kv...))

			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 400, ce.code)
			assert.Empty(t, ct.reqs)
		})
	}
}

func TestCatalogQuote_DefaultsPlatformAndTenancy(t *testing.T) {
	ct := newCatalogTransport(t)
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	_, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
	require.NoError(t, err)
	filter := ct.reqs[0].URL.Query().Get("filter")
	assert.Contains(t, filter, `"Linux/UNIX"`)
	assert.Contains(t, filter, `"default"`)
}

func TestCatalogQuote_VendorErrorIsFixedAndLeaksNothing(t *testing.T) {
	ct := newCatalogTransport(t)
	ct.status = 500
	ct.skus = `{"message":"VENDOR-INTERNAL ` + insTestKey + `"}`
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	_, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 502, ce.code)
	assert.Equal(t, "Archera service error", ce.message)
	assert.NotContains(t, ce.message, "VENDOR-INTERNAL")
	assert.NotContains(t, ce.message, insTestKey)
}

func TestCatalogQuote_RequiresInsuranceAccess(t *testing.T) {
	ct := newCatalogTransport(t)
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	_, err := h.getInsuranceCatalogQuote(t.Context(), catalogReq())
	require.Error(t, err)
	assert.Empty(t, ct.reqs)
}

func TestCatalogQuote_WorksWithPlanIDUnset(t *testing.T) {
	ct := newCatalogTransport(t)
	completeEnv(t)
	t.Setenv(archera.EnvPlanID, "")
	h := NewHandler(HandlerConfig{Insurance: archera.NewProvider(archera.SettingsFromEnv(), secrets.NewEnvResolver(), &http.Client{Transport: ct})})
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	out, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
	require.NoError(t, err)
	assert.Equal(t, "quote", out.Status)
}

func TestCatalogQuote_MissingKeyOrOrgIs503NamingOnlyThose(t *testing.T) {
	for _, name := range []string{archera.EnvKeySecret, archera.EnvOrgID} {
		t.Run(name, func(t *testing.T) {
			ct := newCatalogTransport(t)
			completeEnv(t)
			t.Setenv(archera.EnvPlanID, "")
			t.Setenv(name, "")
			h := NewHandler(HandlerConfig{Insurance: archera.NewProvider(archera.SettingsFromEnv(), secrets.NewEnvResolver(), &http.Client{Transport: ct})})
			t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

			_, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 503, ce.code)
			assert.Contains(t, ce.message, name)
			assert.NotContains(t, ce.message, archera.EnvPlanID)
			assert.Empty(t, ct.reqs)
		})
	}
}

func TestCatalogQuote_VendorNotFoundDoesNotMentionAPlan(t *testing.T) {
	ct := newCatalogTransport(t)
	ct.status = 404
	h := catalogHandler(t, ct)
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")

	_, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 502, ce.code)
	assert.Equal(t, "Archera organization was not found", ce.message)
}

func TestCatalogQuoteResponse_RejectsInconsistentResult(t *testing.T) {
	_, err := catalogQuoteResponse(&insurance.CatalogRecommendationQuote{Status: insurance.QuoteStatusQuote})
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 502, ce.code)

	_, err = catalogQuoteResponse(&insurance.CatalogRecommendationQuote{
		Status: insurance.QuoteStatusAmbiguous, Quote: &insurance.CatalogRecommendationDTO{}})
	_, ok = IsClientError(err)
	assert.True(t, ok)
}

func TestCatalogQuote_NotConfigured503(t *testing.T) {
	h := NewHandler(HandlerConfig{})
	t.Setenv(EnvArcheraBetaCatalogEnabled, "true")
	_, err := h.getInsuranceCatalogQuote(adminCtx(), catalogReq())
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 503, ce.code)
}

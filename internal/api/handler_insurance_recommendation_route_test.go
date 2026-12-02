package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/insurance"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/secrets"
)

// Route-level behavior pin: the real Archera client over a recording transport, through the router.

const (
	recItem  = "22222222-2222-4222-8222-222222222222"
	recOffer = "11111111-1111-4111-8111-111111111111"
	recSpace = "sensitive-vendor-text"
)

type recClient struct {
	itemsErr  error
	cmp       *insurance.Comparison
	request   insurance.ComparisonRequest
	items     []insurance.LineItem
	itemCalls int
	cmpCalls  int
}

func (c *recClient) LineItems(context.Context, string) ([]insurance.LineItem, error) {
	c.itemCalls++
	return c.items, c.itemsErr
}

func (c *recClient) Comparison(_ context.Context, r insurance.ComparisonRequest) (*insurance.Comparison, error) {
	c.cmpCalls++
	c.request = r
	return c.cmp, nil
}

func (c *recClient) Plan(context.Context, string) (*insurance.Plan, error) {
	panic("unexpected plan read")
}

type recProvider struct {
	client insurance.QuoteClient
	keys   int
}

func (p *recProvider) Status() archera.Status { return archera.Status{Configured: true} }
func (p *recProvider) PlanID() string         { return insTestPlan }
func (p *recProvider) Client(context.Context) (insurance.QuoteClient, error) {
	p.keys++
	return p.client, nil
}

type quoteOnly struct{ insurance.QuoteClient }

func recRecord() config.RecommendationRecord {
	source, cloud := "Source-account-a", "cloud-account-a"
	return config.RecommendationRecord{ID: "stored-a", Provider: "aws", Service: "savings-plans-ec2instance", Region: "us-east-1",
		SourceAccountID: &source, CloudAccountID: &cloud, Term: 1, Payment: "no-upfront",
		Details: []byte(`{"offering_id":"provider-offer-a","plan_type":"EC2Instance","region":"us-east-1","instance_family":"m5","hourly_commitment":0.5}`)}
}

func recVendor(t *testing.T) ([]insurance.LineItem, *insurance.Comparison) {
	t.Helper()
	items, err := insurance.DecodeLineItems(strings.NewReader("["+routeItemJSON+"]"), insTestPlan)
	require.NoError(t, err)
	cmp, err := insurance.DecodeComparison(strings.NewReader(routeCmpBody("0.5")), insTestOrg, insTestPlan, time.Unix(1, 0))
	require.NoError(t, err)
	return items, cmp
}

const routeItemJSON = `{"id":"` + recItem + `","plan_id":"` + insTestPlan + `","offer_id":"` + recOffer + `","account_id":"Source-account-a","selected_quantity":7,"selected_commitment":0.5,"is_selected":true,"contract_term":"one_year_gris","payment_option":"No Upfront","contract_spec":{"commitment_type":"x"},"offer":{"id":"` + recOffer + `","type":"savings_plan","provider":"aws","provider_offering_id":"provider-offer-a","offering_id":"cat","duration_seconds":31536000,"region":"us-east-1","az":null,"instance_type":null,"instance_family":"m5","product_description":null,"tenancy":null,"plan_type":"EC2Instance","is_multi_az":null,"is_flexible":null,"payment_option":"No Upfront"}}`

const routeFin = `{"commitment_cost":{"total":110.10,"breakdown":{"cloud_provider_cost":{"total":100.05},"archera_premium":10.05}},"commitment_savings":{"net":-5.5,"gross":4.5},"covered_ondemand_cost":104.5}`

func routeCmpBody(amount string) string {
	cur := `{"is_current":true,"offer_id":"` + recOffer + `","selected_amount":` + amount + `,"commitment_type":"savings_plan","contract_term":"one_year_gris","payment_option":"no_upfront","offer":{"provider":"aws","region":"us-east-1"},"discount_rate":0.3,"commitment_upfront_cost":1200.25,"commitment_financials_monthly_rate":` + routeFin + `,"delta_vs_current":{"monthly_net_savings":0,"upfront_cost":0,"discount_rate":0}}`
	return `{"current_totals":{"commitment_financials_monthly_rate":` + routeFin + `,"commitment_upfront_cost":1200.25},"hypothetical_totals":[],"data":[{"line_item_id":"` + recItem + `","current":` + cur + `,"candidates":[]}]}`
}

type routeVendor struct {
	transportErr  error
	failHeader    http.Header
	cmpBody       string
	failPath      string
	lineItemPages [][]string
	paths         []string
	failStatus    int
	hang          bool
}

func (v *routeVendor) RoundTrip(r *http.Request) (*http.Response, error) {
	v.paths = append(v.paths, r.URL.Path)
	if v.hang {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	if v.transportErr != nil {
		return nil, v.transportErr
	}
	isItems := strings.HasSuffix(r.URL.Path, "/line-items")
	if v.failStatus != 0 && strings.HasSuffix(r.URL.Path, v.failPath) {
		return &http.Response{StatusCode: v.failStatus, Header: v.failHeader, Body: io.NopCloser(strings.NewReader(`{"message":"` + recSpace + `"}`)), Request: r}, nil
	}
	if !isItems {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(v.cmpBody)), Request: r}, nil
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	total := 0
	for _, p := range v.lineItemPages {
		total += len(p)
	}
	pages := len(v.lineItemPages)
	if pages == 0 {
		pages = 1
	}
	var rows []string
	if page >= 1 && page <= len(v.lineItemPages) {
		rows = v.lineItemPages[page-1]
	}
	h := http.Header{"X-Pagination": {`{"total":` + strconv.Itoa(total) + `,"total_pages":` + strconv.Itoa(pages) + `,"page":` + strconv.Itoa(page) + `,"first_page":1,"last_page":` + strconv.Itoa(pages) + `}`}}
	return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader("[" + strings.Join(rows, ",") + "]")), Request: r}, nil
}

func (v *routeVendor) order() []string {
	out := make([]string, len(v.paths))
	for i, p := range v.paths {
		out[i] = p[strings.LastIndex(p, "/"):]
	}
	return out
}

func (v *routeVendor) count(suffix string) int {
	n := 0
	for _, p := range v.paths {
		if strings.HasSuffix(p, suffix) {
			n++
		}
	}
	return n
}

func routeRig(t *testing.T, v *routeVendor) (*Handler, *routeCase) {
	t.Helper()
	if v.cmpBody == "" {
		v.cmpBody = routeCmpBody("0.5")
	}
	if v.lineItemPages == nil {
		v.lineItemPages = [][]string{{routeItemJSON}}
	}
	sched := new(MockScheduler)
	rec := recRecord()
	rec.ID = recRouteID
	h := cmpHandler(t, completeEnv(t), &vendorTransport{t: t})
	keys := &keyCounter{InsuranceProvider: archera.NewProvider(archera.SettingsFromEnv(), secrets.NewEnvResolver(), &http.Client{Transport: v})}
	h.insurance = keys
	h.scheduler = sched
	return h, &routeCase{sched: sched, rec: &rec, keys: keys}
}

type keyCounter struct {
	InsuranceProvider
	keys int
}

func (k *keyCounter) Client(ctx context.Context) (insurance.QuoteClient, error) {
	k.keys++
	return k.InsuranceProvider.Client(ctx)
}

type routeCase struct {
	keys  *keyCounter
	sched *MockScheduler
	rec   *config.RecommendationRecord
}

func routeGet(t *testing.T, ctx context.Context, h *Handler) (map[string]any, error) {
	t.Helper()
	type result struct {
		res any
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := NewRouter(h).Route(ctx, "GET", recRoutePath(recRouteID), &events.LambdaFunctionURLRequest{})
		done <- result{res, err}
	}()
	var r result
	select {
	case r = <-done:
	case <-time.After(10 * time.Second):
		require.FailNow(t, "route did not return")
	}
	res, err := r.res, r.err
	if err != nil {
		return nil, err
	}
	raw, mErr := json.Marshal(res)
	require.NoError(t, mErr)
	var out map[string]any
	require.NoError(t, json.Unmarshal(raw, &out))
	return out, nil
}

func TestRecommendationRoute_RealClientPagedQuoteKeepsDecimals(t *testing.T) {
	filler := strings.NewReplacer(recItem, "33333333-3333-4333-8333-333333333333", "Source-account-a", "other-account")
	page1 := make([]string, 100)
	for i := range page1 {
		page1[i] = strings.Replace(filler.Replace(routeItemJSON), "33333333-3333-4333-8333-333333333333", "00000000-0000-4000-8000-"+strings.Repeat("0", 12-len(strconv.Itoa(i+1)))+strconv.Itoa(i+1), 1)
	}
	v := &routeVendor{lineItemPages: [][]string{page1, {routeItemJSON}}}
	h, c := routeRig(t, v)
	c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
	out, err := routeGet(t, adminCtx(), h)
	require.NoError(t, err)
	require.Equal(t, 2, v.count("/line-items"))
	require.Equal(t, 1, v.count("/comparison"))
	require.Equal(t, []string{"/line-items", "/line-items", "/comparison"}, v.order())
	require.Equal(t, "resource_associated", out["status"])
	cur := out["current"].(map[string]any)
	require.Equal(t, "0.5", cur["hourly_selected_commitment"])
	require.Equal(t, "1200.25", cur["upfront_one_time_cost"])
	require.Equal(t, "31536000", cur["native_duration_seconds"])
	m := cur["monthly"].(map[string]any)
	require.Equal(t, []any{"110.1", "100.05", "10.05"}, []any{m["monthly_730h_commitment_cost_total"], m["monthly_730h_cloud_provider_cost"], m["monthly_730h_archera_premium"]})
	require.Nil(t, out["currency"])
	require.Equal(t, true, out["premium_included"])
	require.NotEmpty(t, out["non_gating_disclosure"])
}

func TestRecommendationRoute_UnavailableIsAFigureFreeOK(t *testing.T) {
	for name, tc := range map[string]struct {
		v      *routeVendor
		reason string
		cmps   int
	}{
		"no_line_item":   {v: &routeVendor{lineItemPages: [][]string{{}}}, reason: "identity_unproven", cmps: 0},
		"basis_unproven": {v: &routeVendor{cmpBody: routeCmpBody("0.25")}, reason: "comparison_basis_unproven", cmps: 1},
	} {
		t.Run(name, func(t *testing.T) {
			h, c := routeRig(t, tc.v)
			c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
			out, err := routeGet(t, adminCtx(), h)
			require.NoError(t, err)
			require.Equal(t, "unavailable", out["status"])
			require.Equal(t, tc.reason, out["reason"])
			require.Nil(t, out["current"])
			require.Equal(t, []any{}, out["candidates"])
			require.Equal(t, recRouteID, out["recommendation_id"])
			at, perr := time.Parse(time.RFC3339, out["fetched_at"].(string))
			require.NoError(t, perr)
			require.WithinDuration(t, time.Now(), at, time.Minute)
			require.NotEmpty(t, out["non_gating_disclosure"])
			require.Equal(t, tc.cmps, tc.v.count("/comparison"))
		})
	}
}

func TestRecommendationRoute_AmbiguousIs409WithoutComparison(t *testing.T) {
	twin := strings.Replace(routeItemJSON, recItem, "33333333-3333-4333-8333-333333333333", 1)
	v := &routeVendor{lineItemPages: [][]string{{routeItemJSON, twin}}}
	h, c := routeRig(t, v)
	c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
	_, err := routeGet(t, adminCtx(), h)
	ce, ok := IsClientError(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, 409, ce.code)
	require.Equal(t, "more than one Archera line item matches this recommendation", ce.message)
	require.Zero(t, v.count("/comparison"))
}

func TestRecommendationRoute_IneligibleIs422BeforeAnyVendorOrKeyRead(t *testing.T) {
	v := &routeVendor{}
	h, c := routeRig(t, v)
	rec := c.rec
	rec.Details = []byte(`{}`)
	c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(rec, ([]string)(nil), nil)
	_, err := routeGet(t, adminCtx(), h)
	ce, ok := IsClientError(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, 422, ce.code)
	require.Equal(t, "recommendation is not eligible for an Archera quote", ce.message)
	require.Empty(t, v.paths)
	require.Zero(t, c.keys.keys)
}

func TestRecommendationRoute_DeadlineAndCancelAre504(t *testing.T) {
	prev := insuranceRecommendationTimeout
	insuranceRecommendationTimeout = 50 * time.Millisecond
	t.Cleanup(func() { insuranceRecommendationTimeout = prev })
	canceled, cancel := context.WithCancel(adminCtx())
	cancel()
	for name, ctx := range map[string]context.Context{"deadline": adminCtx(), "cancel": canceled, "cancel_in_flight": nil} {
		t.Run(name, func(t *testing.T) {
			insuranceRecommendationTimeout = 50 * time.Millisecond
			if ctx == nil {
				insuranceRecommendationTimeout = 5 * time.Second
				var stop context.CancelFunc
				ctx, stop = context.WithCancel(adminCtx())
				time.AfterFunc(50*time.Millisecond, stop)
			}
			v := &routeVendor{hang: true}
			h, c := routeRig(t, v)
			c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
			_, err := routeGet(t, ctx, h)
			ce, ok := IsClientError(err)
			require.True(t, ok, "%v", err)
			require.Equal(t, 504, ce.code)
			require.Equal(t, insuranceTimeoutMessage, ce.message)
		})
	}
}

func TestRecommendationRoute_VendorFailuresMapToFixedText(t *testing.T) {
	for name, tc := range map[string]struct {
		v       *routeVendor
		message string
		retry   string
		log     string
		code    int
	}{
		"credentials":   {v: &routeVendor{failPath: "/line-items", failStatus: 401}, code: 502, message: "Archera rejected the configured credentials", log: "http_status=401"},
		"not_found":     {v: &routeVendor{failPath: "/comparison", failStatus: 404}, code: 502, message: "Archera organization or plan was not found", log: "http_status=404"},
		"rate_limited":  {v: &routeVendor{failPath: "/line-items", failStatus: 429, failHeader: http.Header{"Retry-After": {"3"}}}, code: 429, message: "Archera rate limit reached", retry: "3", log: "retry_after=3s"},
		"service_error": {v: &routeVendor{failPath: "/comparison", failStatus: 503}, code: 502, message: "Archera service error", log: "http_status=503"},
		"other_status":  {v: &routeVendor{failPath: "/line-items", failStatus: 418}, code: 502, message: "Archera request failed with HTTP 418", log: "http_status=418"},
		"transport":     {v: &routeVendor{transportErr: errors.New(recSpace)}, code: 502, message: "Archera comparison failed", log: "non-HTTP error"},
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureLogs(t)
			h, c := routeRig(t, tc.v)
			c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
			_, err := routeGet(t, adminCtx(), h)
			ce, ok := IsClientError(err)
			require.True(t, ok, "%v", err)
			require.Equal(t, tc.code, ce.code)
			require.Equal(t, tc.message, ce.message)
			require.Equal(t, tc.retry, ce.headers["Retry-After"])
			require.NotContains(t, logs.String(), recSpace)
			require.Contains(t, logs.String(), tc.log)
		})
	}
}

func TestRecommendationRoute_TransportTimeoutWithLiveRouteContextIs504(t *testing.T) {
	v := &routeVendor{hang: true}
	h, c := routeRig(t, v)
	h.insurance = &keyCounter{InsuranceProvider: archera.NewProvider(archera.SettingsFromEnv(), secrets.NewEnvResolver(), &http.Client{Transport: v, Timeout: 50 * time.Millisecond})}
	c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
	_, err := routeGet(t, adminCtx(), h)
	ce, ok := IsClientError(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, 504, ce.code)
	require.Equal(t, insuranceTimeoutMessage, ce.message)
}

func TestRecommendationRoute_DuplicateComparisonRowIsAFixed502(t *testing.T) {
	body := routeCmpBody("0.5")
	i, j := strings.Index(body, `"data":[`)+len(`"data":[`), strings.LastIndex(body, "]}")
	v := &routeVendor{cmpBody: body[:j] + "," + body[i:j] + body[j:]}
	h, c := routeRig(t, v)
	c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
	_, err := routeGet(t, adminCtx(), h)
	ce, ok := IsClientError(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, 502, ce.code)
	require.Equal(t, "Archera returned data that does not match its line items", ce.message)
}

func TestRecommendationRoute_ClientWithoutLineItemReadIs503(t *testing.T) {
	h, c := routeRig(t, &routeVendor{})
	h.insurance = &recProvider{client: quoteOnly{&recClient{}}}
	c.sched.On("GetRecommendationByID", mock.Anything, recRouteID).Return(c.rec, ([]string)(nil), nil)
	_, err := routeGet(t, adminCtx(), h)
	ce, ok := IsClientError(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, 503, ce.code)
	require.Equal(t, "Archera recommendation comparison is not supported", ce.message)
}

func TestQuoteFailureError_UnrepresentableValueIsAFixed502(t *testing.T) {
	err := quoteFailureError(context.Background(), &insurance.QuoteError{Kind: insurance.QuoteErrUnrepresentable, Stage: quoteBuildStage})
	ce, ok := IsClientError(err)
	require.True(t, ok, "%v", err)
	require.Equal(t, 502, ce.code)
	require.Equal(t, "Archera returned a value that cannot be shown exactly", ce.message)
}

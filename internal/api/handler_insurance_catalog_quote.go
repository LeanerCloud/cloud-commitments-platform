package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/aws/aws-lambda-go/events"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/insurance"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/archera"
)

// EnvArcheraBetaCatalogEnabled gates GET /api/insurance/catalog-quote (default
// off). The Beta v1 catalog contract is spec-derived and needs #798 live
// verification and privacy sign-off before an operator opts in.
const EnvArcheraBetaCatalogEnabled = "ARCHERA_BETA_CATALOG_ENABLED"

const (
	catalogSpecNotice  = "Spec-derived Beta v1 catalog contract; requires #798 live verification. Not a bindable quote."
	maxCatalogIdentity = 128
	maxCatalogCount    = 100000
)

// Wording mirrors cudly_archera_catalog_quote in cloud-commitments-mcp so the
// surfaces answer alike.
var catalogQuoteMessages = map[insurance.RecommendationQuoteStatus]string{
	insurance.QuoteStatusQuote:       "Exact Archera catalog SKU matched this EC2 RI shape; figures are hypothetical catalog quotes, not a bindable quote.",
	insurance.QuoteStatusUnavailable: "No eligible Archera catalog quote is available for this EC2 RI shape; no figure is given.",
	insurance.QuoteStatusAmbiguous:   "More than one Archera catalog SKU matched this EC2 RI shape; no figure is given.",
	insurance.QuoteStatusIneligible:  "This recommendation is not an eligible AWS EC2 Reserved Instance; Archera was not called.",
}

// CatalogQuoteResponse is the body of GET /api/insurance/catalog-quote.
type CatalogQuoteResponse struct {
	Quote                 *insurance.CatalogRecommendationDTO `json:"quote"`
	Status                string                              `json:"status"`
	Reason                string                              `json:"reason"`
	PricingStatus         string                              `json:"pricing_status,omitempty"`
	Message               string                              `json:"message"`
	NonGatingDisclosure   string                              `json:"non_gating_disclosure"`
	SponsorshipDisclosure string                              `json:"sponsorship_disclosure"`
	SpecDerivedNotice     string                              `json:"spec_derived_notice"`
}

func catalogBetaEnabled() bool {
	v, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(EnvArcheraBetaCatalogEnabled)))
	return err == nil && v
}

// getInsuranceCatalogQuote quotes one AWS EC2 RI shape against Archera's Beta
// catalog. Same access gate and rate limit as the recommendation quote; the
// feature flag is checked after the gate and before any vendor work. No cloud
// account, platform or user identifier is sent.
func (h *Handler) getInsuranceCatalogQuote(ctx context.Context, req *events.LambdaFunctionURLRequest) (*CatalogQuoteResponse, error) {
	session, err := h.insuranceSession(ctx, req)
	if err != nil {
		return nil, err
	}
	if !catalogBetaEnabled() {
		return nil, NewClientError(404, "Archera Beta catalog quote is disabled by default (requires #798 live verification and privacy sign-off); set "+
			EnvArcheraBetaCatalogEnabled+"=true to opt in")
	}
	rec, err := parseCatalogQuoteRecommendation(req)
	if err != nil {
		return nil, err
	}
	err = h.checkInsuranceQuoteRateLimit(ctx, session.UserID)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, insuranceRecommendationTimeout)
	defer cancel()
	bc, err := h.catalogClient(cctx)
	if err != nil {
		return nil, err
	}
	q, err := insurance.QuoteCatalogRecommendation(cctx, bc, rec)
	if err != nil {
		return nil, catalogFailureError(cctx, err)
	}
	return catalogQuoteResponse(q)
}

// catalogQuoteProvider is the optional provider surface for the catalog quote,
// which needs the key and organization but not the plan ID.
type catalogQuoteProvider interface {
	CatalogMissing() []string
	CatalogClient(ctx context.Context) (insurance.BetaCatalogClient, error)
}

func (h *Handler) catalogClient(ctx context.Context) (insurance.BetaCatalogClient, error) {
	cp, ok := h.insurance.(catalogQuoteProvider)
	if h.insurance == nil || !ok {
		return nil, NewClientError(503, "Archera Beta catalog is not supported by the configured provider")
	}
	if missing := cp.CatalogMissing(); len(missing) > 0 {
		return nil, notConfiguredError(missing)
	}
	c, err := cp.CatalogClient(ctx)
	if err != nil {
		if isContextEnded(err) {
			return nil, NewClientError(504, insuranceTimeoutMessage)
		}
		return nil, NewClientError(503, "Archera API key could not be resolved from "+archera.EnvKeySecret)
	}
	return c, nil
}

// catalogFailureError maps a failed quote like the recommendation route, but a
// vendor 404 cannot name a plan: the catalog call never uses one.
func catalogFailureError(ctx context.Context, err error) error {
	mapped := quoteFailureError(ctx, err)
	if ce, ok := IsClientError(mapped); ok && ce.message == archeraOrgOrPlanNotFound {
		return NewClientError(502, "Archera organization was not found")
	}
	return mapped
}

func catalogQuoteResponse(q *insurance.CatalogRecommendationQuote) (*CatalogQuoteResponse, error) {
	msg, ok := catalogQuoteMessages[q.Status]
	if !ok || (q.Status == insurance.QuoteStatusQuote) != (q.Quote != nil) {
		return nil, NewClientError(502, "Archera catalog quote result is inconsistent")
	}
	out := &CatalogQuoteResponse{
		Quote:                 q.Quote,
		Status:                string(q.Status),
		Reason:                string(q.Reason),
		PricingStatus:         string(q.PricingStatus),
		Message:               msg,
		NonGatingDisclosure:   common.ArcheraNonGatingDisclosure,
		SponsorshipDisclosure: common.ArcheraSponsorshipDisclosure,
		SpecDerivedNotice:     catalogSpecNotice,
	}
	raw, err := json.Marshal(out)
	if err != nil || len(raw) > maxComparisonResponseBytes {
		return nil, NewClientError(502, "catalog quote too large to return")
	}
	return out, nil
}

func parseCatalogQuoteRecommendation(req *events.LambdaFunctionURLRequest) (*common.Recommendation, error) {
	region, err := catalogToken(req, "region")
	if err != nil {
		return nil, err
	}
	instanceType, err := catalogToken(req, "instance_type")
	if err != nil {
		return nil, err
	}
	count, err := catalogCount(req)
	if err != nil {
		return nil, err
	}
	term, err := catalogTerm(req)
	if err != nil {
		return nil, err
	}
	payment, err := common.ParsePaymentOption(catalogParam(req, "payment_option"))
	if err != nil {
		return nil, NewClientError(400, "invalid payment_option: must be all-upfront, partial-upfront, or no-upfront")
	}
	platform, err := catalogEnum(req, "platform", string(ec2types.RIProductDescriptionLinuxUnix),
		ec2types.RIProductDescriptionLinuxUnix, ec2types.RIProductDescriptionLinuxUnixAmazonVpc,
		ec2types.RIProductDescriptionWindows, ec2types.RIProductDescriptionWindowsAmazonVpc)
	if err != nil {
		return nil, err
	}
	tenancy, err := catalogEnum(req, "tenancy", string(ec2types.TenancyDefault), ec2types.TenancyDefault, ec2types.TenancyDedicated)
	if err != nil {
		return nil, err
	}
	return &common.Recommendation{
		Provider:       common.ProviderAWS,
		Service:        common.ServiceEC2,
		Region:         region,
		ResourceType:   instanceType,
		CommitmentType: common.CommitmentReservedInstance,
		Term:           term,
		PaymentOption:  payment,
		Count:          count,
		Details:        &common.ComputeDetails{InstanceType: instanceType, Platform: platform, Tenancy: tenancy},
	}, nil
}

func catalogParam(req *events.LambdaFunctionURLRequest, key string) string {
	vals, _, err := rawQueryKeyValues(req, key)
	if err != nil || len(vals) != 1 {
		return ""
	}
	return strings.TrimSpace(vals[0])
}

func catalogToken(req *events.LambdaFunctionURLRequest, key string) (string, error) {
	v := catalogParam(req, key)
	if v == "" || len(v) > maxCatalogIdentity || v != insurance.StripUnsafe(v) || strings.ContainsAny(v, " \t") {
		return "", NewClientError(400, fmt.Sprintf("invalid %s: must be a single non-empty token without whitespace or control characters, at most %d bytes", key, maxCatalogIdentity))
	}
	return v, nil
}

func catalogCount(req *events.LambdaFunctionURLRequest) (int, error) {
	n, err := strconv.Atoi(catalogParam(req, "count"))
	if err != nil || n <= 0 || n > maxCatalogCount {
		return 0, NewClientError(400, fmt.Sprintf("invalid count: must be an integer between 1 and %d", maxCatalogCount))
	}
	return n, nil
}

func catalogTerm(req *events.LambdaFunctionURLRequest) (common.Term, error) {
	switch catalogParam(req, "term_years") {
	case "1":
		return common.Term1Year, nil
	case "3":
		return common.Term3Year, nil
	}
	return "", NewClientError(400, "invalid term_years: must be 1 or 3")
}

// catalogEnum returns the parameter when it is one of allowed, or def when the
// parameter is absent; an empty or unknown value is a 400, never a fallback.
func catalogEnum[T ~string](req *events.LambdaFunctionURLRequest, key, def string, allowed ...T) (string, error) {
	vals, present, err := rawQueryKeyValues(req, key)
	if err != nil {
		return "", err
	}
	if !present {
		return def, nil
	}
	if len(vals) == 1 {
		for _, a := range allowed {
			if vals[0] == string(a) {
				return vals[0], nil
			}
		}
	}
	return "", NewClientError(400, "invalid "+key)
}

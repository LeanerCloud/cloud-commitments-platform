package archera

import (
	"math/big"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/insurance"
)

// ErrUnrepresentable is returned when a vendor number has no exact finite
// decimal form (the DTO never rounds or converts to float).
var ErrUnrepresentable = insurance.ErrUnrepresentable

// Decimal renders r as the shortest exact decimal string. nil (unknown) stays
// nil.
func Decimal(r *big.Rat) (*string, error) {
	return insurance.Decimal(r)
}

// CleanString removes control, format and line/paragraph-separator characters
// from vendor text and caps it at 256 bytes on a rune boundary.
func CleanString(s string) string {
	return insurance.CleanString(s)
}

type (
	ProductSupportDTO    = insurance.ProductSupportDTO
	FinancialsDTO        = insurance.FinancialsDTO
	TotalsDTO            = insurance.TotalsDTO
	DeltaDTO             = insurance.DeltaDTO
	HypotheticalDeltaDTO = insurance.HypotheticalDeltaDTO
	LineItemDTO          = insurance.LineItemDTO
	HypotheticalDTO      = insurance.HypotheticalDTO
	OfferDTO             = insurance.OfferDTO
	RowDTO               = insurance.RowDTO
	ComparisonDTO        = insurance.ComparisonDTO
)

// BuildComparison maps the contract type to the shared comparison DTO. Money is
// exact decimal text or null; every vendor string is cleaned and capped. It
// returns ErrUnrepresentable when any number has no exact decimal form.
func BuildComparison(c *insurance.Comparison) (*ComparisonDTO, error) {
	return insurance.BuildComparison(c)
}

// BuildComparisonWithPlan maps c and optional plan metadata into the shared
// comparison DTO. When plan is non-nil, IsCalculating records plan.IsCalculating.
func BuildComparisonWithPlan(c *insurance.Comparison, plan *insurance.Plan) (*ComparisonDTO, error) {
	return insurance.BuildComparisonWithPlan(c, plan)
}

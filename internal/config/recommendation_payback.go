package config

import (
	"math"
	"strings"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
)

const monthsPerYear = 12

// PaybackUnverifiedNote explains why AWS Savings Plans payback with upfront cost
// is labeled approximate/unverified until checked against live Cost Explorer.
const PaybackUnverifiedNote = "Approximate; AWS Savings Plans payback is unverified against live Cost Explorer (reported savings may already deduct amortized upfront)."

func isAWSSavingsPlan(provider, service string) bool {
	return provider == string(common.ProviderAWS) &&
		(strings.HasPrefix(service, "savings-plans") || strings.HasPrefix(service, "savingsplans"))
}

func validBreakEven(r *RecommendationRecord) (float64, bool) {
	if r.BreakEvenMonths == nil {
		return 0, false
	}
	be := *r.BreakEvenMonths
	if be <= 0 || math.IsNaN(be) || math.IsInf(be, 0) {
		return 0, false
	}
	return be, true
}

// SavingsNetOfUpfront reports whether Savings already has the amortized
// upfront deducted, so a payback period needs it added back. AWS reservations
// and Azure report it that way (Cost Explorer's own break-even only reproduces
// with it); Savings Plans and GCP are left as reported because their
// semantics are not established.
func SavingsNetOfUpfront(provider, service string) bool {
	switch provider {
	case string(common.ProviderAzure):
		return true
	case string(common.ProviderAWS):
		return !isAWSSavingsPlan(provider, service)
	}
	return false
}

// HasUnverifiedPayback reports whether r carries an upfront cost whose payback
// relies on unverified Savings Plan savings semantics (no provider-reported
// BreakEvenMonths).
func (r *RecommendationRecord) HasUnverifiedPayback() bool {
	_, hasBE := validBreakEven(r)
	return !hasBE && isAWSSavingsPlan(r.Provider, r.Service) && r.UpfrontCost > 0
}

// AmortizedUpfrontMonthly is added to Savings to form the gross monthly savings
// payback divides by. When the provider reported BreakEvenMonths and UpfrontCost
// is positive, it yields UpfrontCost/BreakEvenMonths - Savings so the ratio
// reproduces the provider figure; otherwise it spreads UpfrontCost over the term
// for providers whose Savings is net of upfront.
// Mirrors grossMonthlySavings (frontend/src/lib/payback.ts) and the SQL page aggregate.
func (r *RecommendationRecord) AmortizedUpfrontMonthly() float64 {
	if r.UpfrontCost <= 0 {
		return 0
	}
	if be, ok := validBreakEven(r); ok {
		return r.UpfrontCost/be - r.Savings
	}
	if !SavingsNetOfUpfront(r.Provider, r.Service) || r.Term <= 0 {
		return 0
	}
	return r.UpfrontCost / float64(r.Term*monthsPerYear)
}

// PaybackMonths returns the recommendation's payback period in months and
// whether a finite positive payback applies. A positive provider BreakEvenMonths
// wins; otherwise upfront is divided by gross monthly savings.
func (r *RecommendationRecord) PaybackMonths() (float64, bool) {
	if r.UpfrontCost <= 0 {
		return 0, false
	}
	if be, ok := validBreakEven(r); ok {
		return be, true
	}
	gross := r.Savings + r.AmortizedUpfrontMonthly()
	if gross <= 0 {
		return 0, false
	}
	return r.UpfrontCost / gross, true
}

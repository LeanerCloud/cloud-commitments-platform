package config

import (
	"strings"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
)

const monthsPerYear = 12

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
		return !strings.HasPrefix(service, "savings-plans") && !strings.HasPrefix(service, "savingsplans")
	}
	return false
}

// AmortizedUpfrontMonthly is the upfront spread over the term in months: add
// it to Savings for the gross monthly savings a payback divides by. 0 when
// Savings is not net of upfront, there is no upfront or the term is unknown.
// Mirrors grossMonthlySavings (frontend/src/lib/payback.ts) and the SQL page aggregate.
func (r *RecommendationRecord) AmortizedUpfrontMonthly() float64 {
	if !SavingsNetOfUpfront(r.Provider, r.Service) || r.UpfrontCost <= 0 || r.Term <= 0 {
		return 0
	}
	return r.UpfrontCost / float64(r.Term*monthsPerYear)
}

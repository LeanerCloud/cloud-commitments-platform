package api

import (
	"strings"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// Reservation-overlap netting: a Savings Plan rec is sized on usage that an
// EC2 reservation in the same account may already cover. These keys decode
// that overlap's two sides from a stored rec. Netting never reuses recCellKey
// or the frontend cellKey: a Savings Plan is stored with a blank region and
// resource type, so its identity lives in Details.

const (
	netPlanCompute     = "Compute"
	netPlanEC2Instance = "EC2Instance"
)

// spNetGroup is the alternative group of Savings Plan recs: the term and
// payment variants of one purchase. Family and Region are blank for a Compute
// plan, which is not scoped to either.
type spNetGroup struct {
	Account  string
	PlanType string
	Family   string
	Region   string
}

// riNetPool is the account's EC2 reservation capacity in one family and
// region.
type riNetPool struct {
	Account string
	Region  string
	Family  string
}

// netAccountKey is the account a rec's pool belongs to: the cloud account,
// else the source account id. Blank when the rec has neither.
func netAccountKey(rec *config.RecommendationRecord) string {
	if rec.CloudAccountID != nil && *rec.CloudAccountID != "" {
		return *rec.CloudAccountID
	}
	if rec.SourceAccountID != nil {
		return *rec.SourceAccountID
	}
	return ""
}

// spNetGroupKey decodes the group of an AWS Compute or EC2 Instance Savings
// Plan rec. ok is false for any other rec, a rec with no account, and an
// unreadable or incomplete Details blob.
func spNetGroupKey(rec *config.RecommendationRecord) (spNetGroup, bool) {
	account := netAccountKey(rec)
	details := decodeSPNetDetails(rec)
	if account == "" || details == nil {
		return spNetGroup{}, false
	}
	switch details.PlanType {
	case netPlanCompute:
		return spNetGroup{Account: account, PlanType: netPlanCompute}, true
	case netPlanEC2Instance:
		if details.InstanceFamily == "" || details.Region == "" {
			return spNetGroup{}, false
		}
		return spNetGroup{Account: account, PlanType: netPlanEC2Instance, Family: details.InstanceFamily, Region: details.Region}, true
	}
	return spNetGroup{}, false
}

// decodeSPNetDetails returns the typed Details of an AWS Savings Plan rec, or
// nil for any other rec or an unreadable blob.
func decodeSPNetDetails(rec *config.RecommendationRecord) *common.SavingsPlanDetails {
	if rec.Provider != string(common.ProviderAWS) {
		return nil
	}
	if _, isSP := common.NormalizeSavingsPlansServiceType(common.ServiceType(rec.Service)); !isSP {
		return nil
	}
	decoded, err := common.DecodeServiceDetailsFor(rec.Service, rec.Details)
	if err != nil {
		return nil
	}
	details, ok := decoded.(*common.SavingsPlanDetails)
	if !ok {
		return nil
	}
	return details
}

// riNetPoolKey decodes the pool of an AWS EC2 reservation rec; the family is
// the resource type before the size ("m5.large" is "m5"). ok is false for any
// other rec and for a rec with no account, region or family.
func riNetPoolKey(rec *config.RecommendationRecord) (riNetPool, bool) {
	if rec.Provider != string(common.ProviderAWS) || rec.Service != string(common.ServiceEC2) || rec.Region == "" {
		return riNetPool{}, false
	}
	account := netAccountKey(rec)
	family, size, found := strings.Cut(rec.ResourceType, ".")
	if account == "" || !found || family == "" || size == "" {
		return riNetPool{}, false
	}
	return riNetPool{Account: account, Region: rec.Region, Family: family}, true
}

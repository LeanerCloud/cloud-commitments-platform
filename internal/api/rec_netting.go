package api

import (
	"cmp"
	"math"
	"slices"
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

// Reasons a Savings Plan rec carries no net figure.
const (
	netReasonNoCoveredFigure = "no_covered_figure"
	netReasonZeroCovered     = "zero_covered"
	netReasonFilteredScope   = "filtered_scope"
)

// netResult is the netting outcome of one rec. Net is nil, with Reason set for
// a rec netting applies to, when the rec could not be netted. A rec netting
// does not apply to (a reservation, another plan type) is the zero value.
type netResult struct {
	Net    *float64
	Reason string
}

// netWeight scales a rec's money and covered figures by a coverage target in
// [0,1]; nil weighs every rec 1 (the list and the tiles). The dashboard summary
// passes the configured per-(account, provider, service) coverage.
type netWeight func(*config.RecommendationRecord) float64

func (w netWeight) of(rec *config.RecommendationRecord) float64 {
	if w == nil {
		return 1
	}
	return w(rec)
}

// netRecommendations nets the EC2 reservations' covered usage out of the
// Savings Plan recs in recs and returns one result per rec, in order. recs must
// be the whole set the response returns, not one page, or the pools shrink.
//
// A group's term and payment variants are alternatives, so the group draws its
// pool once, sized by its max-savings variant. Billing applies a reservation
// before a plan and an instance plan before a Compute plan; the Compute order
// is an assumption. A group missing a covered figure on any variant, or fed by
// a reservation cell with none, is unnetted as a whole, so a group never shows
// a mix of net and gross. A reservation's term and payment variants are
// alternatives too: each cell counts once, through its max-savings variant.
//
// filteredScope is set when the request narrowed the set by service, region or
// a savings floor: the pools are then incomplete, so every eligible plan rec
// is unnetted with reason filtered_scope rather than over-netted.
func netRecommendations(recs []config.RecommendationRecord, filteredScope bool) []netResult {
	return netRecommendationsWeighted(recs, filteredScope, nil)
}

// netRecommendationsWeighted is netRecommendations with each rec scaled by its
// weight: a reservation adds covered*w_ri to its pool, a plan's covered figure
// becomes covered*w_sp, and its net is savings*w_sp*max(0, covered' - avail) /
// covered'. A zero-weight plan nets to zero.
func netRecommendationsWeighted(recs []config.RecommendationRecord, filteredScope bool, w netWeight) []netResult {
	results := make([]netResult, len(recs))
	groups := map[spNetGroup][]int{}
	var riIdx []int
	for i := range recs {
		key, isPlan := spNetGroupKey(&recs[i])
		switch {
		case isPlan && filteredScope:
			results[i] = netResult{Reason: netReasonFilteredScope}
		case isPlan:
			groups[key] = append(groups[key], i)
		case !filteredScope:
			riIdx = append(riIdx, i)
		}
	}
	pools := buildNetPools(recs, riIdx, w)

	for _, planType := range []string{netPlanEC2Instance, netPlanCompute} {
		for _, key := range sortedNetGroups(groups, planType) {
			netPlanGroup(recs, groups[key], key, pools, w, results)
		}
	}
	return results
}

// netPlanGroup nets one plan group against the pools and, for an instance
// plan, draws down its family pool.
func netPlanGroup(recs []config.RecommendationRecord, members []int, key spNetGroup, pools netPools, w netWeight, results []netResult) {
	if pools.incomplete(key) {
		for _, i := range members {
			results[i] = netResult{Reason: netReasonNoCoveredFigure}
		}
		return
	}
	consumed := netGroup(recs, members, pools.available(key), w, results)
	if key.PlanType == netPlanEC2Instance {
		pools.covered[riNetPool{Account: key.Account, Region: key.Region, Family: key.Family}] -= consumed
	}
}

// riNetCell is one EC2 reservation recommendation: its term and payment
// variants share the cell and are alternatives, not additive. It carries the
// fields that tell real separate recommendations apart and is deliberately not
// recCellKey or the frontend cellKey.
type riNetCell struct {
	Pool         riNetPool
	ResourceType string
	Platform     string
	Tenancy      string
	Zone         string
}

// netPools is the covered usage of the account's EC2 reservations per pool.
// A pool is incomplete when any reservation cell feeding it has no positive
// covered figure (rows collected before the field existed): netting against a
// half-filled pool would give a misleading number.
type netPools struct {
	covered       map[riNetPool]float64
	missingFigure map[riNetPool]bool
}

// buildNetPools counts each reservation cell once, through its max-savings
// variant (ties: lowest ID), the same representative rule as a plan group.
func buildNetPools(recs []config.RecommendationRecord, riIdx []int, w netWeight) netPools {
	reps := map[riNetCell]int{}
	unreadable := map[riNetPool]bool{}
	for _, i := range riIdx {
		pool, ok := riNetPoolKey(&recs[i])
		if !ok {
			continue
		}
		identity, err := recs[i].ComputeIdentity()
		if err != nil {
			unreadable[pool] = true
			continue
		}
		cell := riNetCell{Pool: pool, ResourceType: recs[i].ResourceType, Platform: identity.Platform, Tenancy: identity.Tenancy, Zone: recs[i].AvailabilityZone}
		if cur, seen := reps[cell]; !seen || netBetterVariant(&recs[i], &recs[cur]) {
			reps[cell] = i
		}
	}
	pools := netPools{covered: map[riNetPool]float64{}, missingFigure: unreadable}
	for cell, i := range reps {
		if c := recs[i].CoveredOnDemandCost; netFigureUsable(c) {
			pools.covered[cell.Pool] += *c * w.of(&recs[i])
		} else {
			pools.missingFigure[cell.Pool] = true
		}
	}
	return pools
}

// netFigureUsable: a covered figure is present, positive and finite (no NaN or Inf).
func netFigureUsable(c *float64) bool {
	return c != nil && *c > 0 && !math.IsInf(*c, 0)
}

// netBetterVariant: a beats b as representative on more savings, ties to the lowest ID.
func netBetterVariant(a, b *config.RecommendationRecord) bool {
	return a.Savings > b.Savings || a.Savings == b.Savings && a.ID < b.ID
}

// incomplete reports whether a reservation that could feed the group has no
// covered figure: its family and region for an instance plan, any pool of the
// account for Compute.
func (p netPools) incomplete(key spNetGroup) bool {
	if key.PlanType == netPlanEC2Instance {
		return p.missingFigure[riNetPool{Account: key.Account, Region: key.Region, Family: key.Family}]
	}
	for pool := range p.missingFigure {
		if pool.Account == key.Account {
			return true
		}
	}
	return false
}

// available is the covered usage a group may still draw: its family and
// region pool for an instance plan, the account's whole remainder for Compute.
func (p netPools) available(key spNetGroup) float64 {
	if key.PlanType == netPlanEC2Instance {
		return p.covered[riNetPool{Account: key.Account, Region: key.Region, Family: key.Family}]
	}
	var total float64
	for pool, covered := range p.covered {
		if pool.Account == key.Account {
			total += covered
		}
	}
	return total
}

// netGroup writes the results of one alternative group and returns how much of
// the pool the group consumed (zero for an unnettable group).
func netGroup(recs []config.RecommendationRecord, members []int, avail float64, w netWeight, results []netResult) float64 {
	if reason := netGroupReason(recs, members); reason != "" {
		for _, i := range members {
			results[i] = netResult{Reason: reason}
		}
		return 0
	}
	rep := members[0]
	for _, i := range members {
		weight := w.of(&recs[i])
		covered := *recs[i].CoveredOnDemandCost * weight
		net := 0.0
		if covered > 0 {
			net = min(recs[i].Savings*weight, recs[i].Savings*weight*max(0, covered-avail)/covered)
		}
		results[i] = netResult{Net: cents(net)}
		if netBetterVariant(&recs[i], &recs[rep]) {
			rep = i
		}
	}
	return min(avail, *recs[rep].CoveredOnDemandCost*w.of(&recs[rep]))
}

// netGroupReason is why a group cannot be netted, or "" when every variant has
// a positive covered figure. A missing figure outranks a zero one.
func netGroupReason(recs []config.RecommendationRecord, members []int) string {
	reason := ""
	for _, i := range members {
		switch c := recs[i].CoveredOnDemandCost; {
		case c == nil:
			return netReasonNoCoveredFigure
		case !netFigureUsable(c):
			reason = netReasonZeroCovered
		}
	}
	return reason
}

// sortedNetGroups lists the groups of one plan type in a stable order.
func sortedNetGroups(groups map[spNetGroup][]int, planType string) []spNetGroup {
	var keys []spNetGroup
	for key := range groups {
		if key.PlanType == planType {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b spNetGroup) int {
		return cmp.Or(cmp.Compare(a.Account, b.Account), cmp.Compare(a.Family, b.Family), cmp.Compare(a.Region, b.Region))
	})
	return keys
}

// recommendationsFilterNarrowsPools reports whether the filter can drop an EC2
// reservation that a returned plan rec overlaps. Provider and account filters
// cannot: pools are per account and AWS-only.
func recommendationsFilterNarrowsPools(f *config.RecommendationFilter) bool {
	return f.Service != "" || f.Region != "" || f.MinSavingsUSD > 0 || f.MinSavingsPct > 0
}

// stampNetSavings sets the derived net_savings and net_savings_reason on the
// plan recs of all, and on the same recs (matched by ID) in rows when rows is a
// page of all. The nets are computed over all, never the page.
func stampNetSavings(all, rows []config.RecommendationRecord, filteredScope bool) {
	results := netRecommendations(all, filteredScope)
	byID := map[string]netResult{}
	for i, res := range results {
		if res.Net == nil && res.Reason == "" {
			continue
		}
		all[i].NetSavings, all[i].NetSavingsReason = res.Net, res.Reason
		byID[all[i].ID] = res
	}
	for i := range rows {
		if res, ok := byID[rows[i].ID]; ok {
			rows[i].NetSavings, rows[i].NetSavingsReason = res.Net, res.Reason
		}
	}
}

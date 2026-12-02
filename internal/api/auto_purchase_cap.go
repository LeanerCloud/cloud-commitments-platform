package api

import "github.com/LeanerCloud/cloud-commitments-platform/internal/config"

const autoPurchaseRequiresCapCode = "auto_purchase_requires_cap"

func autoWithoutCapLive(p *config.PurchasePlan) bool {
	return p != nil && p.Enabled && p.AutoPurchase && p.MaxStepCommitment == nil
}

// refuseAutoWithoutCap refuses a write that newly puts a plan in the state
// enabled + auto_purchase + no per-step cap. A legacy plan already in that
// state stays editable and can be disabled or disarmed, so only the entry is
// refused. before is nil on create. It runs before the arm grant check.
func refuseAutoWithoutCap(before, after *config.PurchasePlan) error {
	if !autoWithoutCapLive(after) || autoWithoutCapLive(before) {
		return nil
	}
	return NewClientErrorWithDetails(400,
		"max_step_commitment is required while auto_purchase is enabled",
		map[string]any{"code": autoPurchaseRequiresCapCode})
}

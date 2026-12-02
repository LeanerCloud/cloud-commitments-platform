# Known Issues: Savings Plans payback period

> **Audit status (2026-12-02):** `1 needs triage · 0 resolved`

## MEDIUM: AWS Savings Plans payback is still overstated

**Files:** `internal/config/recommendation_payback.go` (`SavingsNetOfUpfront`), `frontend/src/lib/payback.ts` (`grossMonthlySavings`), `internal/config/store_postgres_recommendations_page_sql.go` (`pageAmortizedUpfront`)

**Description:** The Payback Period fix adds the amortised upfront back to savings for AWS reservations and Azure, whose savings are net of it (verified against Cost Explorer's own break-even for reservations). AWS Savings Plans keep upfront / savings. The library models a Savings Plan commitment as hourly commitment times the term's hours with the upfront included (`parser_sp.go:254`), so Cost Explorer's Savings Plan savings is very likely net of the amortised upfront too, and the payback is overstated the same way. This is unverified: the verification account had no Savings Plan recommendations.

Azure Savings Plans (`savingsplans`) are treated as net by the same predicate. That has no effect today because their upfront is always 0.

**Why deferred:** Changing it without a real Cost Explorer Savings Plan response would be a guess. Fix by checking a response against `U / (S + U / term months)`, then dropping the Savings Plan exclusion in all three places.

**Status:** Open. Issue to be filed.

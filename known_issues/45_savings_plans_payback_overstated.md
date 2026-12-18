# Known Issues: Savings Plans payback period

> **Audit status (2026-12-16):** `1 open (labeled approximate/unverified) · 0 resolved`

## MEDIUM: AWS Savings Plans payback is still unverified against live Cost Explorer

**Files:** `internal/config/recommendation_payback.go` (`SavingsNetOfUpfront`, `HasUnverifiedPayback`, `AmortizedUpfrontMonthly`), `frontend/src/lib/payback.ts` (`grossMonthlySavings`, `isPaybackUnverified`), `internal/config/store_postgres_recommendations_page_sql.go` (`pageAmortizedUpfront`, `pagePaybackUnverified`), `frontend/src/recsflow/summary.ts`

**Description:** The Payback Period fix adds the amortised upfront back to savings for AWS reservations and Azure, whose savings are net of it (verified against Cost Explorer's own `EstimatedBreakEvenInMonths` for reservations). AWS Savings Plans have no `EstimatedBreakEvenInMonths` field in Cost Explorer's `SavingsPlansPurchaseRecommendationDetail` API, so they keep `upfront / savings`. Because `cloud-commitments-go` models a Savings Plan commitment as hourly commitment times the term's hours with the upfront included (`parser_sp.go:254`), Cost Explorer's Savings Plan `EstimatedMonthlySavingsAmount` is very likely net of the amortised upfront too, meaning `upfront / savings` overstates payback.

**What is fixed / labeled:**

- `RecommendationRecord.BreakEvenMonths` (`break_even_months`, copied from `common.Recommendation.BreakEvenMonths` / AWS CE `EstimatedBreakEvenInMonths` on RIs) is persisted and preferred when present on both backend and frontend.
- AWS Savings Plans recommendations with an upfront cost and no `break_even_months` now surface an explicit unverified/approximate indicator: `RecommendationsSummary.payback_unverified` + `payback_note` on the API and `Payback Period (approximate)` + detail + tooltip on the Opportunities KPI tile.

Azure Savings Plans (`savingsplans`) are treated as net by the same predicate. That has no effect today because their upfront is always 0.

**Remaining live-CE check:** Capture a real AWS Cost Explorer `GetSavingsPlansPurchaseRecommendation` response with `Partial Upfront` / `All Upfront` (and `EstimatedSPCost` / `EstimatedROI`), verify whether `EstimatedMonthlySavingsAmount` already deducts `UpfrontCost / termMonths`, and then drop the Savings Plan exclusion in `SavingsNetOfUpfront`, `grossMonthlySavings`, and `pageAmortizedUpfront` (and remove the unverified labeling once verified).

**Status:** Open (pending live Cost Explorer Savings Plan verification).

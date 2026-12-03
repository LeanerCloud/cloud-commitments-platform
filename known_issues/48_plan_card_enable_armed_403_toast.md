# Known Issues: plan card switch drops the server message on a 403

> **Audit status (2026-12-03):** `1 needs triage · 0 resolved`

## LOW: Enabling an armed plan from the card switch toasts a generic failure on a 403

**Files:** `frontend/src/plansflow/planCards.ts` (`togglePlan`), `internal/api/auto_purchase_grant.go` (`requirePlanArmGrant`)

**Description:** Switching on a disabled plan that has Auto-Purchase on and a limit arms it, so the API checks the arming grant and answers 403 with its own message (for example a grant limited to some accounts). The card shows "Failed to update plan" and reloads, so the user never sees why. Only the `auto_purchase_requires_cap` 400 is mapped inline on the card. The plan form already shows the server message for the same 403 (F6b).

**Why deferred:** It predates the inline 403 work and is a different surface (the card has no Automation card to host the message). The fix is to show the server message on the card the way the limit message is shown.

**Status:** Open. Issue to be filed.

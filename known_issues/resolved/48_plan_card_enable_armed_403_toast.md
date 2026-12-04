# Known Issues: plan card switch drops the server message on a 403

> **Audit status (2026-12-04):** `0 needs triage · 1 resolved`

## RESOLVED: Enabling an armed ladder from the card switch toasts a generic failure on a 403

**Files:** `frontend/src/plansflow/planCards.ts` (`togglePlan`), `internal/api/auto_purchase_grant.go` (`requirePlanArmGrant`)

**Description:** Switching on a disabled ladder that has Auto-Purchase on and a limit arms it, so the API checks the arming grant and answers 403 with its own message (for example a grant limited to some accounts). Previously the card showed a generic failure toast and reloaded, so the user never saw why. Only the `auto_purchase_requires_cap` 400 was mapped inline on the card, while the ladder form already showed the server message for the same 403.

**Why deferred:** It predated the inline 403 work on the ladder form and is a different surface (the card has no Automation card to host the message).

**Status:** Resolved. `togglePlan` now renders the server's 403 message inline in the card's `[data-plan-error]` alert (falling back to a safe permission message if the error text is blank), reverts the switch without reloading, and clears the notice on the next toggle attempt.

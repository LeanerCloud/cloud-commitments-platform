# Known Issues: History approve dialog focuses Approve on open

> **Audit status (2026-12-03):** `1 needs triage · 0 resolved`

## LOW: The Purchase History approve confirmation puts initial focus on "Approve purchase"

**Files:** `frontend/src/historyflow/rowHandlers.ts` (the `confirmDialog` call in the `.history-approve-btn` handler), `frontend/src/confirmDialog.ts` (`initialFocus`)

**Description:** `confirmDialog` documents that money-moving confirmations should open with focus on Cancel (`initialFocus: 'cancel'`) so a reflex Enter cannot execute the action. The approve dialog opened from Purchase History passes no `initialFocus`, so with `destructive: false` the default is the confirm button and Enter on open approves the purchase. The emailed-link approval dialog has the same default.

**Why deferred:** Found while reviewing the Archera quote control on this dialog; it predates that work and changing the default focus is a separate behaviour change to the approval flow.

**Status:** Open. Issue to be filed.

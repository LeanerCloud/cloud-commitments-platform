# Known Issues: History approve dialog focuses Approve on open

> **Audit status (2026-12-04):** `0 needs triage · 1 resolved`

## RESOLVED: The Purchase History approve confirmation puts initial focus on "Approve purchase"

**Files:** `frontend/src/historyflow/rowHandlers.ts` (the `confirmDialog` call in the `.history-approve-btn` handler), `frontend/src/purchases-deeplink.ts` (`handlePurchaseDeeplink`), `frontend/src/confirmDialog.ts` (`initialFocus`)

**Description:** `confirmDialog` documents that money-moving confirmations should open with focus on Cancel (`initialFocus: 'cancel'`) so a reflex Enter cannot execute the action. The approve dialog opened from Purchase History passed no `initialFocus`, so with `destructive: false` the default was the confirm button and Enter on open approved the purchase. The emailed-link approval dialog had the same default.

**Why deferred:** Found while reviewing the Archera quote control on this dialog; it predated that work and changing the default focus was a separate behaviour change to the approval flow.

**Status:** Resolved. Both the Purchase History approve confirmation and the emailed-link approval confirmation now pass `initialFocus: 'cancel'` so initial focus lands on the safe dismiss action (Cancel, or close-X when Cancel is hidden) rather than "Approve purchase".

# Known Issues: Frontend URL hash

> **Audit status (2026-12-19):** `1 needs triage · 0 resolved`

## LOW: tab switches carry a stray URL hash to every later tab

**Files**: `frontend/src/navigation.ts` (the three `pushState` calls append `window.location.hash`)
**Description**: Every tab switch pushes `canonicalTabPath(tab) + search + window.location.hash`, so a hash that is still in the URL (for example `#history` from a deep link) is copied onto all later tabs and entries. Hash links inside the app no longer add the hash (`appflow/hashLinks.ts`), but an externally supplied hash still sticks.
**Why deferred**: some deep links (`/purchases#history`) rely on the hash surviving the first switch; dropping it needs each caller checked.
**Status**: Needs triage

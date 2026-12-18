# Known Issues: Dark theme savings total contrast

> **Audit status (2026-12-18):** `1 needs triage · 0 resolved`

## LOW: dark theme `.fanout-total-savings strong` is about 4.0:1

**Files:** `frontend/src/styles/modals-review.css`, `frontend/src/styles/base.css`

**Description:** In the dark theme the purchase modal savings total uses `--cudly-success-strong` (#22c55e) on `--cudly-success-bg` (#14532d), a ratio of about 4.0:1, below the 4.5:1 AA minimum. The light theme was fixed separately.

**Why deferred:** A dark-only override of `.fanout-total-savings strong` (for example to `--cudly-success-fg`, #bbf7d0) touches no shared token; it was left out of the accessibility pass to keep that change to the findings under review.

**Status:** Needs triage.

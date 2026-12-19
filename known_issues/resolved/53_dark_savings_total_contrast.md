# Known Issues: Dark theme savings total contrast

> **Audit status (2026-12-19):** `0 needs triage · 1 resolved`

## RESOLVED: dark theme `.fanout-total-savings strong` was about 4.0:1

**Files:** `frontend/src/styles/modals-review.css`, `frontend/src/styles/base.css`

**Description:** In the dark theme the purchase modal savings total uses `--cudly-success-strong` (#22c55e) on `--cudly-success-bg` (#14532d), a ratio of about 4.0:1, below the 4.5:1 AA minimum. The light theme was fixed separately.

**Why deferred:** A dark-only override of `.fanout-total-savings strong` (for example to `--cudly-success-fg`, #bbf7d0) touches no shared token; it was left out of the accessibility pass to keep that change to the findings under review.

**Status:** Resolved. A new token `--cudly-savings-total-fg` in `base.css` (light #166534, dark #bbf7d0 in both dark blocks) colours `.fanout-total-savings strong` in `modals-review.css`; #bbf7d0 on #14532d is 7.5:1. `theme-tokens.test.ts` checks the pair against AA and that the rule uses the token. A component-level dark selector was not possible: that test allows `prefers-color-scheme` in `base.css` only.

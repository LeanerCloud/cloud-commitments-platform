# Known Issues: Archera quote rate limit scope

> **Audit status (2026-12-02):** `1 needs triage · 0 resolved`

## LOW: The insurance_quote limit is per user, not a deployment-wide vendor budget

**Files:** `internal/api/handler_insurance_recommendation.go` (`checkInsuranceQuoteRateLimit`), `internal/api/rate_limiter.go` (`insurance_quote`), `internal/server/app.go` (DB-backed limiter)

**Description:** `GET /api/insurance/recommendations/{id}` allows 30 requests per minute per user. Production uses the DB-backed limiter, so the counter is shared across Lambda instances, but each user has their own bucket: many users together can send more than 30 quotes per minute to Archera, each quote being one read per line-item page plus one comparison. Archera's own limits are undocumented, so there is no known figure to size a deployment-wide cap against. The plan-wide `GET /api/insurance/comparison` route has no per-user bucket and only the per-IP general limit.

**Why deferred:** A global bucket needs Archera's real limits, or a measured 429 rate, to choose a number. A guessed cap would throttle legitimate users for no proven reason. The vendor's own 429 is already mapped and passed through with its Retry-After.

**Status:** Open. Issue to be filed.

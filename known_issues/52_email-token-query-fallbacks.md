# Known Issues: Legacy email ?token= query fallbacks

> **Audit status (2026-12-15):** `1 needs triage · 0 resolved`

## LOW: 30-day ?token= query fallbacks remain active for in-flight email links

**Files:** `frontend/src/riexchange-deeplink.ts`, `frontend/src/purchases-deeplink.ts`, `frontend/src/appflow/init.ts`, `internal/api/router_wrappers_purchases.go`, `internal/api/router_wrappers_exchange.go`, `internal/api/router.go`, `internal/api/handler_auth_password.go`, `internal/api/openapi.yaml`, `internal/api/authpublic_csrf_guard_test.go`, `internal/api/handler_auth_test.go`, `internal/api/handler_auth_password_status_test.go`, `internal/server/reset_token_status_deactivated_test.go`, `frontend/tests-e2e/archera-approval-quote.spec.ts`, `frontend/tests-e2e/history-action-confirmation.spec.ts`, `frontend/tests-e2e/riexchange-deeplink.spec.ts`, `frontend/tests-e2e/purchases-revoke-deeplink.spec.ts`, `frontend/tests-e2e/reset-link.spec.ts`

**Description:** Email action links across RI exchange, purchase revoke, password reset, and user invites have switched from `?token=` query parameters to `#token=` URL fragments paired with JSON POST bodies. Temporary `?token=` query fallbacks were retained on the SPA parsers and backend endpoints so emails sent prior to rollout remain usable through their longest token lifetime (7 days for approval and invite tokens, 24 hours for revoke, 6 hours for RI exchange, 1 hour for password reset).

- **Rollout date:** `2026-12-15`
- **Eligible removal date:** on or after `2027-01-14` (`2026-12-15 + 30 days`)

Removal checklist (write failing-first tests asserting query tokens are rejected and `GET /api/auth/reset-password/status` is removed):

1. Frontend parsers' `?token=` branches (`frontend/src/riexchange-deeplink.ts`, `frontend/src/purchases-deeplink.ts`, `frontend/src/appflow/init.ts` reset/invite).
2. Backend query readers (`resolveApprovalToken` query branch in `internal/api/router_wrappers_purchases.go`, revoke POST query fallback) and query-fallback comments (`internal/api/router_wrappers_exchange.go:69,77`).
3. `GET /api/auth/reset-password/status` route (`internal/api/router.go`, GET branch in `internal/api/handler_auth_password.go`), its `internal/api/openapi.yaml` entry, `"GET /api/auth/reset-password/status"` in `internal/api/authpublic_csrf_guard_test.go:78,169-171`, `internal/api/handler_auth_test.go:677-761`, `internal/api/handler_auth_password_status_test.go:167-192` (remove/update GET/query-branch `resetPasswordStatus` tests), and `internal/server/reset_token_status_deactivated_test.go:57` (update to `POST`).
4. `internal/api/authpublic_csrf_guard_test.go:215`: update `routeCSRFGuardRow` from `QueryStringParameters` to JSON `Body` when removing `resolveApprovalToken`'s query branch.
5. `internal/api/openapi.yaml` query-token fallback parameters and `requestBody`: remove `in: query` `token` at lines `1255, 1376, 1478, 1577, 3009, 3113` and `GET /api/auth/reset-password/status` (keep RFC 8058 `GET /api/notifications/unsubscribe`); add JSON `{token}` `requestBody` to `POST /api/purchases/{approve,cancel,revoke}/{id}` (`1255, 1376, 1478`, which currently lack a `requestBody`, unlike `1577`/`3009`/`3113`) and update legacy query prose at `2985-2986` and `3106-3107`.
6. Legacy `?token=` Playwright fixtures (`frontend/tests-e2e/archera-approval-quote.spec.ts:187`, `frontend/tests-e2e/history-action-confirmation.spec.ts:145`, `frontend/tests-e2e/riexchange-deeplink.spec.ts`, `frontend/tests-e2e/purchases-revoke-deeplink.spec.ts`, `frontend/tests-e2e/reset-link.spec.ts`).
7. Move `known_issues/52_email-token-query-fallbacks.md` to `known_issues/resolved/` in the removal commit (`git mv known_issues/52_email-token-query-fallbacks.md known_issues/resolved/`).

**Why deferred:** Intentional 30-day compatibility window after the `2026-12-15` template rollout so previously mailed links keep working until every issued token has expired.

**Status:** Open. Tracked by `LeanerCloud/cloud-commitments-platform#2000`. Remove on or after `2027-01-14`.

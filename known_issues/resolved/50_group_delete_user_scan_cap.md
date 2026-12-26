# Known Issues: Group delete membership check is capped

> **Audit status (2026-12-25):** `0 needs triage · 1 resolved`

## LOW: The "group still has members" guard only sees the first 10000 users

**Files:** `internal/auth/service_group.go` (`DeleteGroup`), `internal/auth/store_postgres.go` (`ListUsers`, `LIMIT 10000`)

**Description:** `DeleteGroup` refuses to delete a group that a user still references by scanning `ListUsers`. That query is capped at 10000 rows, so above that many users a member beyond the cap is not seen and the group can still be deleted, leaving a dangling id in `users.group_ids`.

**Why deferred:** No deployment is near 10000 users. A dedicated store query (`EXISTS ... group_ids @> ARRAY[$1]`) would remove the cap but adds a store method for a case nobody hits yet.

**Status:** Resolved in #2017. `DeleteGroup` now calls the existing `Store.CountGroupMembers(ctx, groupID)` query instead of scanning `ListUsers`.

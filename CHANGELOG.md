# Changelog

All notable changes to the CUDly platform (the API server, the web frontend
and the deployment IaC) are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/).

Releases up to 0.9.0 were cut from the single CUDly repository, before the
CLI, the shared Go libraries and providers, and the MCP server moved to
[cloud-commitments-cli](https://github.com/LeanerCloud/cloud-commitments-cli),
[cloud-commitments-go](https://github.com/LeanerCloud/cloud-commitments-go) and
[cloud-commitments-mcp](https://github.com/LeanerCloud/cloud-commitments-mcp).
Entries for code that now lives in those repositories have been removed here.

The Unreleased section is not a complete list of changes since 0.9.0. No
release has been cut since then, so the
[merged pull requests](https://github.com/LeanerCloud/cloud-commitments-platform/pulls?q=is%3Apr+is%3Amerged)
are the full record until the next release.

## [Unreleased]

### Notices

- **Breaking change for API callers purchasing above the recommended quantity
  on `POST /api/purchases/execute`:** non-Savings-Plan requests whose
  aggregated count for any recommendation exceeds the stored recommended count
  (tolerance 0) are now refused with HTTP 422 before persisting or executing.
  When the request is not stale, the response carries
  `code: "QUANTITY_ABOVE_RECOMMENDED"`, `over_recommended`, and a
  server-computed `required_confirmation` phrase (`buy <requested> instead of
  <recommended>`); callers must resubmit with `quantity_override_confirmation`
  matching that exact phrase (trimmed, case-sensitive) to override, which is
  recorded in `purchase_executions.quantity_override`. When the client's
  `recommended_count` shows the tab is stale, the server returns HTTP 422
  `RECOMMENDATION_CHANGED` with no override phrase so the user refreshes and
  reviews. The web UI handles both responses (typed-phrase confirmation modal
  and per-bucket fan-out override retry). Ladder tranches and scheduled plan
  steps are exempt because they are spend-budgeted and have no interactive
  human confirmation step.
- **Federation IaC bundles downloaded before 2026-04-22 need to be
  re-downloaded** to get zero-touch registration. Older bundles silently
  skip auto-registration unless manually edited (Terraform `registration.tf`
  gated `do_register` on `cudly_api_url`; CLI shell scripts included the
  registration call only when `CUDlyAPIURL` was present at render time;
  CloudFormation deploy scripts had no registration call at all).
  Re-download the bundle from the CUDly UI and the new copy will register
  your account automatically with no manual edits required.
- **Federation IaC bundles deployed before #1219 need to be re-applied** to
  pick up reconciled IAM action grants. Older bundles silently degrade on
  federated accounts: the Cost Explorer `Get*Coverage` actions are missing
  (coverage-targeted sizing assumes zero existing coverage), and the
  cross-account CloudFormation flavor lacks the optional `EnableOrgDiscovery`
  parameter and the legacy CE statement that the original `CUDly-CrossAccount`
  template carried. Re-download the federation bundle from the CUDly UI and
  re-apply (`terraform apply` / `aws cloudformation update-stack`) -- no
  manual edits required, no changes to existing CUDly resources. Customers
  on the runtime CloudFormation stack or Terraform lambda/fargate modules
  also need an update to pick up the new `ec2:*ReservedInstancesExchangeQuote`
  actions, `ec2:DescribeRegions`, `rds:DescribeDBInstances`, and the
  new-style `es:*ReservedInstance*` OpenSearch actions (replacing the legacy
  `es:*ReservedElasticsearch*` names).
- **Bastion accounts whose target role trusts the CUDly host now get
  AccessDenied.** CUDly assumes a bastion account's target role with the
  bastion's own credentials and no longer falls back to the CUDly host's.
  A target role whose trust policy names the CUDly host instead of the
  bastion fails at AssumeRole until the bastion is added as the trusted
  principal in that role's trust policy
  ([#1556](https://github.com/LeanerCloud/cloud-commitments-platform/pull/1556)).
- **The `CUDly-CrossAccount` template's `PrimaryRoleName` parameter no
  longer defaults to `CUDly-LambdaRole`**, the role name of the retired
  CloudFormation install stack. Terraform installs generate the Lambda role
  name (`<stack_name>-lambda-` plus a random suffix), so no fixed default is
  correct. New deployments must set it to the primary account's Lambda role
  name. Existing cross-account stacks must pass their current value explicitly
  on the next `aws cloudformation update-stack` (for example
  `ParameterKey=PrimaryRoleName,UsePreviousValue=true`); an update that omits
  it now fails instead of silently re-pointing the trust policy.
  Cross-account stacks on a Terraform install that kept the old default
  already have a trust policy naming a role that does not exist; set
  `PrimaryRoleName` to the output of `terraform output lambda_role_name`.
- **Federated AWS accounts using EC2 Reserved Instance Marketplace selling need
  updated IAM permissions.** The federation CloudFormation, Terraform, and CLI
  templates now grant `ec2:CreateReservedInstancesListing`,
  `ec2:DescribeReservedInstancesListings`, and
  `ec2:CancelReservedInstancesListing` to match the host runtime role; existing
  federated roles without these actions fail marketplace list, poll, and cancel
  requests with `AccessDenied` until updated. For Terraform or CloudFormation
  stacks, re-download the federation bundle and run `terraform apply` or
  `aws cloudformation update-stack`. For roles created with the CLI script,
  update the `CUDlyPermissions` inline policy via `aws iam put-role-policy`
  rather than re-running the script (its `aws iam create-role` step fails with
  `EntityAlreadyExists` on an existing role).

### Added

- The Create ladder dialog now previews the ladder as you edit it, for users
  who can view recommendations: tiles (steps, first and last purchase, effective
  savings rate, upfront, projected break-even, first expiry), a chart of coverage,
  monthly savings and usage still on-demand with a keyboard-operable legend, and a
  "View as table" disclosure. Amounts are estimated from current recommendations;
  when they cannot be priced (no matching recommendations, missing on-demand price,
  mixed or unknown currency, nothing to buy at the coverage target) or the ladder is
  already in progress, the panel shows the reason beside the coverage-only
  staircase. Saving works the same without the permission. The armed summary now
  quotes the preview's first purchase date, and the Automation card notes a step
  that commits more than the automatic buying limit, or recommendations priced in
  a currency the USD limit cannot judge. Without a preview, the fallback staircase
  counts its dates with the scheduler's rule, so the form never shows two sets of
  dates.
- Purchase modal: when the Archera integration is configured, an EC2 Instance
  Savings Plan row at 100% capacity has a "Check Archera quote" button. It
  shows Archera's figures for the row you are buying, as of the last refresh,
  and hides them if the quote does not match that row. The quote is optional, never changes the
  purchase, and is not a bindable quote or a guarantee.
- Archera quote requests are limited to 30 per minute per user.
- Approving a purchase from Purchase History: when the Archera integration is
  configured, each EC2 Instance Savings Plan in the approval dialog has a
  "Check Archera quote" button. It shows Archera's figures for the amount you
  are approving, as of the last refresh, and hides them if the quote does not
  match. The quote is optional, never changes or delays the approval, and is
  not a bindable quote or a guarantee. It is not shown for approvals opened
  from an email link.

### Changed

- The Plans page is now called Laddering in the UI; URLs, the API and
  permission names are unchanged.
- Laddering wording: the create dialog is titled "New ladder", the Settings
  link to the automatic laddering section is "Auto-laddering", the bulk action
  reads "Ladder N selected", and ladder API error messages say "ladder"
  instead of "plan". Routes, JSON fields and permission names are unchanged.

- New ladders now start with Auto-Purchase ticked for users who can
  execute purchases; users without that permission still start with it
  unticked, and editing a ladder or restoring a draft keeps the saved value.
  Save stays disabled, with the reason shown in the Automation card, while
  Auto-Purchase is on without an automatic buying limit (the cap field is now
  labelled "Automatic buying limit per step"), and while Auto-Purchase is on, the
  ladder is enabled and a Savings Plans ladder uses a ramp with more than one step
  (a one-step custom ramp is allowed), which the API refuses. Previewed and
  scheduled dates reflect the scheduler's current behaviour: on a ramp other
  than Immediate, steps 1 and 2 are only about the notify days apart. This is
  a known issue and will be tracked in a separate issue.

- The ladder form now shows, while a ladder would buy automatically, "Will buy
  automatically up to $X per step" with the date of the first purchase, and warns
  when steps 1 and 2 of a ramp other than Immediate land closer together than the
  ramp interval (they are only about the notify days apart, the known issue noted
  above); on an edit it states the limit only, because the saved schedule keeps
  its own dates. The Automation card also says whether the global Auto-Purchase
  switch is on, and when 4-eyes approval is on that each step waits for a second
  approver. If the server refuses to arm Auto-Purchase (403), for example for a
  purchaser whose permission is limited to some accounts, the message now appears
  inside the Automation card; on a new ladder, "Save as manual ladder" saves it with
  Auto-Purchase off, keeping the limit. A ladder with Auto-Purchase on and no
  limit shows "Auto-Purchase on, no limit: will not buy" on its card, and
  enabling a disabled one explains on the card that a limit is needed.

- The legend of the "Potential savings range per service" chart on Home can
  now be used with the keyboard, and this browser remembers which layers you
  hid.

- The plans API (create, PUT and PATCH) now refuses with 400 (code
  `auto_purchase_requires_cap`) any write that newly leaves a plan enabled with
  auto-purchase on and no `max_step_commitment`, including re-enabling a
  disabled legacy plan of that shape. Existing plans in that state stay
  editable, and can be disabled or disarmed.

- **The purchase delay now defaults to 48 hours** (migration 000171,
  #1934). The column default and the global configuration row, when it is
  still 0, become 48, as documented. An existing install that chose 0 on
  purpose is changed too and must PUT `{"purchase_delay_hours": 0}` again;
  so must a deployment that schedules no fire_scheduled_purchases sweep,
  where approvals above 0 return 409.
- **The fire_scheduled_purchases sweep is now on by default on every
  Terraform platform** (Lambda, Fargate, Cloud Run, GKE, Container Apps and
  AKS), every 15 minutes. It carries out every purchase a person approves
  while a purchase delay is set (`purchase_delay_hours` > 0; the default is 48) once the delay ends;
  until now those approvals never executed unless the operator turned the
  sweep on. Keep it on unless `purchase_delay_hours` stays 0. GKE deployed from `terraform/environments/gcp` still gets no Cloud
  Scheduler jobs, this one included (that environment doesn't pass
  `enable_scheduled_tasks` to GKE). The server refuses (and sends the purchase-failed
  alert for) any purchase due more than 24h ago, so the first run cannot buy
  a stale backlog. Set `enable_fire_scheduled_purchases_schedule = false` to
  opt out. The process_scheduled_purchases sweep stays opt-in (#712)
- **AWS recommendation collection moves to 02:00 UTC daily**
  (`recommendation_schedule = "cron(0 2 * * ? *)"`, was `rate(1 day)`), the
  same time as GCP and Azure. With a fixed time the recommendations freshness
  endpoint can report `next_collection_at` on AWS too. Deployments that set
  their own `recommendation_schedule` are unaffected (#756)

### Removed

- The async SQS purchase-execution path (issue #399). Nothing produced SQS
  messages, so the Lambda no longer accepts an `aws:sqs` event (it now fails
  with "unrecognized Lambda event shape"), and the
  `SQS_REPORT_BATCH_ITEM_FAILURES` environment variable is no longer read.

- The CloudFormation install stack (`cloudformation/stacks/CUDly`). It still
  created DynamoDB tables and set no `DB_HOST`, so the Postgres-only server it
  deployed failed at startup and the stack could not serve any request or
  scheduled task. Install on AWS with Terraform (`terraform/environments/aws`,
  Lambda or Fargate) instead; see `docs/DEPLOYMENT.md`. The target-account role
  templates (`cloudformation/stacks/CUDly-CrossAccount` and the federation
  CloudFormation templates under `iac/federation/`) are unchanged (#1432)
- The standalone cleanup job `cmd/cleanup-lambda` and its three deploy modules
  (`terraform/modules/compute/aws/cleanup-lambda`,
  `terraform/modules/compute/gcp/cleanup-function` and
  `terraform/modules/compute/azure/cleanup-function`). No environment root used
  the modules. The job only deleted executions whose `expires_at` had passed,
  and no code path sets that column, so it never deleted an execution. The server's
  `cleanup` scheduled task (`CleanupOldExecutions`) already covers execution and
  session retention; see "Database Cleanup Jobs" in `docs/DEPLOYMENT.md` (#357)

### Fixed

- After a lockout expires the failed-login counter restarts, so one bad
  request per lockout window no longer keeps an account locked; an attacker
  gets up to MaxFailedLoginAttempts guesses per window.
- The Home dashboard coverage tile is now labelled "Savings Coverage" with a
  tooltip: it is committed savings over committed plus potential savings, not
  Cost Explorer usage-hours coverage.
- AWS recommendation collection now passes the configured
  `recommendations_lookback_days` setting (defaulting to 7 days when unset) to
  the AWS Cost Explorer recommendations client before each full sweep across
  ambient and multi-account paths, instead of always sweeping with a 7-day
  lookback and only applying the configured window on the empty-sweep fallback.
- Account constraints on user API key permissions are now enforced across all
  account-scoped endpoints (including history, inventory, and plans). Account
  scope resolution now intersects the owning user's group account scope with the
  API key's account constraints for the matched action and resource, failing
  closed on disjoint intersections or key lookup errors instead of falling back
  to unrestricted access.
- Payback Period on Opportunities (and the API's `avg_payback_months`) no
  longer overstates the payback for AWS reservations and Azure. Their savings
  are already net of the amortised upfront, so the period is now
  upfront / (savings + upfront / term months), as in Cost Explorer. Savings
  Plans and GCP are unchanged.
- Profile update, password change and API key creation now share one throttled
  check of the current password. Every request to the three routes, successful
  or not, spends one of 10 per 15 minutes per client IP and per user, shared
  across the routes, so an 11th profile save or API key creation in that
  window, or from one shared office IP, gets a 429. The check fails
  closed (503) if the limiter store errors. Wrong passwords also count toward
  the login lockout: after 5 the account is locked for 15 minutes and these
  routes answer 429 even for the correct password. The MFA setup and disable
  password checks count the same way. A correct password does not clear the
  count; a successful login does. The lock lifts after 15 minutes and the
  count then restarts (see Fixed). Before, a stolen
  session could guess the password on the profile route without limit.
- The $10M purchase sanity cap now applies to the total commitment (upfront
  plus recurring cost over the term). It used to check upfront cost only, so a
  no-upfront purchase of any size passed. Such requests are refused with a 400
  naming the total and the cap; split the purchase into smaller batches. The
  cap is fixed (not configurable), a persisted execution above it cannot be
  retried, and only a recommendation with a known non-USD currency counts its
  upfront cost alone, as before (an unset currency counts in full).
- Account scopes match `allowed_accounts` entries by account ID only. A
  display-name entry used to grant whichever account was later created or
  renamed to that name. Group writes now store the ID of the one account a
  name identifies (and reject names that identify none or several), and
  migration 000145 rewrites existing name entries whose account predates the
  grant; entries it cannot bind no longer match any account by name. The
  purchase, dashboard, ladder and RI reshape scope checks decide on the
  record's cloud account ID rather than on a name looked up for it, and a name
  only identifies an account through that account's own, unambiguous external
  ID (#1034)
- API-key creation over HTTP rejects an explicit `max_amount: 0` spend cap with a 400 instead of minting the key with no cap, matching group writes (#980)
- Group writes reject an explicit `max_amount: 0` spend cap with a 400 instead of storing it as no cap; omit the field for no limit (#133)
- Remove debug console.log from frontend recommendation handler
- Align pre-commit gocyclo threshold (10) with CI pipeline
- Pin tool versions in GitHub Actions for reproducible builds
- The local git-secrets setup script aborted on its PEM pattern and, when
  patched past that, made every scan fail on an invalid regex; its keyword
  allowlist whitelisted whole Terraform and test-file lines. Allowlisting now
  lives in `.gitallowed` as literal entries and the PEM detector covers
  PKCS#8 keys (#1972)

## [0.9.0] - 2026-03-06

### Added

- RI Exchange feature: reshape analysis with normalization factors, API
  endpoints, and frontend page for managing convertible Reserved Instances
- RI utilization tracking from Cost Explorer with pagination support
- Security headers on all Lambda responses
- Admin password resolution from cloud secret managers

### Fixed

- Harden RI exchange handlers with validation and error sanitization
- Fix async race conditions and input validation in RI exchange frontend
- Fix base64 encoding for saveProfile and resetPassword
- Remove duplicate logout event handler
- Guard DNS zone outputs against missing resources (GCP, Azure)
- Fix Azure CDN redirect type and SPA routing
- Add network policies and resource quotas to AKS module
- Add security headers to Azure Front Door and GCP load balancer
- Wire admin password secrets through all cloud environment root modules

## [0.8.0] - 2026-02-01

### Added

- Deployment health check blocks for AWS, Azure, and GCP Terraform modules
- GCP self-signed cert for dev HTTPS
- Azure Front Door API routing and custom domain support
- Cross-provider deployment test harness script
- Azure ACR resource and registry authentication

### Fixed

- Enforce SSL-only connections on GCP Cloud SQL
- Migrate GCP load balancer to EXTERNAL_MANAGED with SPA routing
- Fix Azure Container Apps config and CDN delivery rule names
- Fix GCP frontend build trigger and database password generation
- Expand frontend CSP connect-src for Azure and GCP API origins
- Fix Fargate EventBridge container name
- Capture migration exit code correctly in entrypoint.sh

### Changed

- Convert AWS database from Aurora Serverless v2 to standalone RDS
- Move GCP Secret Manager out of database module
- Replace Azure Container App Jobs with Logic Apps scheduled tasks
- Simplify Azure database module

## [0.7.0] - 2026-01-15

### Added

- Full Terraform infrastructure for AWS (Fargate, Lambda, CloudFront, RDS),
  Azure (Container Apps, AKS, Front Door, PostgreSQL), and GCP (Cloud Run,
  GKE, Cloud SQL) with CI-specific tfvars
- PostgreSQL database with connection pool, migrations, and secret resolvers
- Authentication service with RBAC and API key support
- REST API with rate limiting, CORS, and middleware stack
- Email service with SMTP sender and cloud credential resolution
- Analytics collector, purchase execution, and scheduled task runner
- Docker containerization with multi-stage builds and compose configs
- GitHub Actions CI/CD pipeline (lint, test, security scan, Docker build,
  Terraform validate, E2E tests, Infracost)
- Frontend web dashboard with TypeScript, webpack, Chart.js

### Fixed

- Sanitize user input in dashboard and recommendations (XSS prevention)
- Add connection pool limits and graceful shutdown to server
- Enforce 12-char minimum password with complexity requirements
- Use hidden-source-map for production frontend builds
- Use rightmost X-Forwarded-For IP for client identification
- Add SHA256 checksum verification for migrate binary in Docker
- Tighten git-secrets patterns to reduce false positives

## [0.6.0] - 2025-11-01

### Added

- OSL-3.0 license and contributing guidelines

The other changes in this release were to the CLI and the provider code,
which now live in cloud-commitments-cli and cloud-commitments-go.

## [0.5.0] - 2025-09-01

Changes in this release were to the CLI and the provider code, which now
live in cloud-commitments-cli and cloud-commitments-go.

## [0.4.0] - 2025-07-01

Changes in this release were to the CLI and the provider code, which now
live in cloud-commitments-cli and cloud-commitments-go.

## [0.3.0] - 2025-05-01

Changes in this release were to the CLI and the provider code, which now
live in cloud-commitments-cli and cloud-commitments-go.

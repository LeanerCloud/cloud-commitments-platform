# CUDly Deployment Guide

CUDly supports deployment via Terraform across three cloud providers (AWS, Azure, GCP). A helper script (`scripts/tf-deploy.sh`) simplifies common operations.

There is no CloudFormation install. The CloudFormation install stack was removed (#1432): it still provisioned DynamoDB tables and set no `DB_HOST`, so it could not start the Postgres-only server. Install on AWS with the Terraform root in `terraform/environments/aws` (Lambda or Fargate). The CloudFormation templates under `iac/federation/` and `cloudformation/stacks/CUDly-CrossAccount` are not installs: they create the IAM role CUDly uses in each target account. For the `PrimaryRoleName` parameter of the cross-account template, use `terraform output lambda_role_name`.

## Table of Contents

- [Quick Start](#quick-start)
- [Platform Comparison](#platform-comparison)
- [Terraform Deployment](#terraform-deployment)
- [AWS Deployment Details](#aws-deployment-details)
- [Azure Deployment Details](#azure-deployment-details)
- [GCP Deployment Details](#gcp-deployment-details)
- [Deploying Code Updates](#deploying-code-updates)
- [Fargate (Side-by-Side with Lambda)](#fargate-side-by-side-with-lambda)
- [CDN Architecture](#cdn-architecture)
- [Cost Estimates](#cost-estimates)
- [Monitoring](#monitoring)
- [Maintenance](#maintenance)
- [Troubleshooting](#troubleshooting)

---

## Quick Start

### Using the Deploy Script

```bash
# Deploy to AWS dev environment
./scripts/tf-deploy.sh aws dev

# Plan only (dry run)
./scripts/tf-deploy.sh aws dev plan

# Deploy to other providers/environments
./scripts/tf-deploy.sh azure dev
./scripts/tf-deploy.sh gcp dev
./scripts/tf-deploy.sh aws prod
```

The script runs in the provider's single root, `terraform/environments/<provider>`, with the profile's variables from `terraform/profiles/<provider>/<profile>.tfvars` and its backend from `terraform/environments/<provider>/backends/<profile>.tfbackend` (copy both from the `.example` files next to them).

### Manual Terraform

```bash
cd terraform/environments/aws
cp dev.tfvars.example dev.tfvars                          # edit with your values (replace credential_encryption_key or omit to auto-generate)
cp backends/dev.tfbackend.example backends/dev.tfbackend  # edit with your state bucket and key

terraform init -backend-config=backends/dev.tfbackend
terraform plan -var-file=dev.tfvars
terraform apply -var-file=dev.tfvars
```

Terraform handles Docker image build/push (via the build module, with the frontend bundled into `/app/static`), optional CloudFront CDN provisioning (`enable_cdn = true`), and infrastructure wiring. Database migrations create or activate the admin user when `ADMIN_EMAIL` is set.

### Prerequisites

- Docker with buildx support
- Terraform >= 1.10.0
- Go 1.26.12+
- Cloud CLI configured: `aws`, `az`, or `gcloud`
- PostgreSQL 15 or later. The migrations use PostgreSQL 15 features
  (`UNIQUE NULLS NOT DISTINCT`), so each environment's version input rejects
  an older major at plan time: `database_engine_version` (AWS, `"15"` or
  later), `postgres_version` (Azure, `"15"` or `"16"`) and `database_version`
  (GCP, `POSTGRES_15` or `POSTGRES_16`). Every shipped tfvars file pins 16.

---

## Platform Comparison

| Provider | Serverless | Containers/Kubernetes | Status |
| -------- | --------- | --------------------- | ------ |
| **AWS** | Lambda | Fargate (ECS) | Fully implemented |
| **Azure** | Container Apps | AKS | Container Apps implemented |
| **GCP** | Cloud Run | GKE | Cloud Run implemented |

| | Lambda | Fargate | Container Apps | Cloud Run |
| --- | --- | --- | --- | --- |
| **Timeout** | 15 min max | Unlimited | Unlimited | 60 min max |
| **Memory** | 128-10240 MB | 512-30720 MB | 0.5-4 GB | 128 MB-32 GB |
| **CPU** | Tied to memory | 256-4096 units | 0.25-2 vCPU | 1-8 vCPU |
| **Scaling** | Auto (1000 concurrent) | Auto (1-N tasks) | Auto (0-N) | Auto (0-1000) |
| **Cold Start** | ~1-2s | No (always warm) | ~1-2s | ~0.5-1s |
| **Cost (idle)** | $0 | ~$30/mo (1 task) | $0 (scale to zero) | $0 (scale to zero) |
| **Load Balancer** | Not needed | Required (ALB) | Built-in | Built-in |

---

## Terraform Deployment

### Directory Structure

```text
terraform/
├── environments/
│   ├── aws/           # main.tf, variables.tf, outputs.tf, backend.tf,
│   │                  # networking.tf, database.tf, compute.tf, frontend.tf,
│   │                  # secrets.tf, build.tf, ses.tf, route53.tf, acm.tf,
│   │                  # dev.tfvars.example, backends/
│   ├── azure/         # similar structure
│   └── gcp/           # similar structure
├── modules/
│   ├── build/          # Docker build (docker-build.tf)
│   ├── compute/
│   │   ├── aws/lambda/
│   │   ├── aws/fargate/
│   │   ├── azure/container-apps/
│   │   └── gcp/cloud-run/
│   ├── database/       # aws/ (RDS PostgreSQL), azure/ (Flexible Server), gcp/ (Cloud SQL)
│   ├── frontend/       # aws/ (CloudFront), azure/ (CDN/Front Door), gcp/ (Global HTTPS LB)
│   ├── monitoring/     # aws/, azure/, gcp/
│   ├── networking/     # aws/ (VPC), azure/ (VNet), gcp/ (VPC)
│   ├── registry/       # aws/ (ECR), azure/ (ACR), gcp/ (Artifact Registry)
│   └── secrets/        # aws/ (Secrets Manager), azure/ (Key Vault), gcp/ (Secret Manager)
└── profiles/
    ├── aws/            # dev.tfvars.example, prod.tfvars.example, fargate-dev.tfvars.example
    ├── azure/          # dev.tfvars.example
    └── gcp/            # dev.tfvars.example
```

### Manual Terraform Operations

```bash
cd terraform/environments/aws

terraform init -backend-config=backends/dev.tfbackend
terraform plan -var-file=../../profiles/aws/dev.tfvars
terraform apply -var-file=../../profiles/aws/dev.tfvars
terraform output
terraform destroy -var-file=../../profiles/aws/dev.tfvars
```

### Example dev.tfvars (AWS)

See `terraform/environments/aws/dev.tfvars.example` (replace the `credential_encryption_key` placeholder or omit it to auto-generate) or `terraform/profiles/aws/dev.tfvars.example`. Key variables:

```hcl
project_name = "cudly"
environment  = "dev"
stack_name   = "cudly-dev"
region       = "us-east-1"
aws_profile  = "default"

# Compute platform: "lambda" or "fargate"
compute_platform = "lambda"

# Lambda configuration
lambda_architecture        = "arm64"
lambda_memory_size         = 512
lambda_timeout             = 300 # 300-900: covers the 270s exchange/purchase budget

# Database configuration (RDS PostgreSQL)
database_engine_version        = "16" # major only; see variables.tf
database_name                  = "cudly"
database_username              = "cudly"
database_instance_class        = "db.t4g.micro"
database_backup_retention_days = 7

# Admin user
admin_email = "admin@example.com"

# Docker image build (false: deploy the pre-built image_uri instead)
enable_docker_build = true

# Frontend CDN (optional; the frontend itself is built into the image)
enable_cdn           = false
frontend_price_class = "PriceClass_100"
```

### State Management

Each provider root (`terraform/environments/{aws,azure,gcp}/backend.tf`) declares a remote backend (`s3`, `azurerm`, or `gcs`), so `terraform init` requires a `-backend-config` file (copy from `backends/*.tfbackend.example`):

```bash
# Initialize with a specific backend config
terraform init -backend-config=backends/prod.tfbackend
```

Example backend config (`backends/prod.tfbackend`):

```hcl
bucket         = "cudly-terraform-state-prod"
key            = "prod/terraform.tfstate"
region         = "us-east-1"
encrypt        = true
use_lockfile   = true
```

---

## AWS Deployment Details

### Infrastructure Created

- **Compute:** Lambda (ARM64, container image) with Function URL, or Fargate (ECS) with ALB. Both serve the bundled frontend (`/app/static`) and API from the same image.
- **Database:** Single RDS PostgreSQL instance (`aws_db_instance`, default `db.t4g.micro`, PostgreSQL `16`, 20-100 GB autoscaling storage)
- **Network:** VPC (`10.0.0.0/16`) with IPv6 dual-stack, private/public subnets, and a `fck-nat` NAT instance for private IPv4 egress (ECR pulls and IPv4-only AWS APIs)
- **Proxy:** Optional RDS Proxy (`enable_rds_proxy = false` by default in `terraform/environments/aws/database.tf`)
- **Frontend CDN (optional):** CloudFront (`enable_cdn = false` by default) fronting the compute endpoint as a single origin (Lambda Function URL with OAC, or Fargate ALB); no S3 frontend bucket is created
- **Secrets:** Secrets Manager (DB password, admin password, JWT secret, session secret, scheduled-task bearer secret, credential encryption key)
- **Monitoring:** CloudWatch log groups, EventBridge scheduled tasks, and optional CloudWatch alarms/dashboard (when `enable_monitoring = true`; default `false`)

### Deploy with Script

```bash
# Deploy to dev
./scripts/tf-deploy.sh aws dev

# Plan only
./scripts/tf-deploy.sh aws dev plan

# Deploy to staging/prod
./scripts/tf-deploy.sh aws prod
```

### Verify Deployment

```bash
cd terraform/environments/aws

FUNCTION_URL=$(terraform output -raw lambda_function_url)
curl "$FUNCTION_URL/health"
# Expected:
# {"timestamp":"...","checks":{"auth_store":{"status":"healthy"},"config_store":{"status":"healthy"},"migrations":{"status":"healthy","message":"..."},"scheduled_auth_jwks":{"status":"disabled","message":"Scheduled-task OIDC is not enabled"}},"status":"healthy","version":"..."}

# Monitor logs (Terraform creates the log group with name_prefix "/aws/lambda/<stack>-api-")
LOG_GROUP=$(terraform output -raw lambda_log_group_name)
aws logs tail "$LOG_GROUP" --follow
aws logs tail "$LOG_GROUP" --filter-pattern "ERROR"
```

In `/health`, `migrations.status` is `"disabled"` when `DB_AUTO_MIGRATE=false` (migrations run at deploy time or by hand), and `scheduled_auth_jwks.status` is `"healthy"` in OIDC mode (GCP) or `"disabled"` in bearer mode (AWS).

Without local Terraform state, look up the exact Lambda log group name via the AWS CLI:

```bash
# By prefix
aws logs describe-log-groups --log-group-name-prefix "/aws/lambda/" \
  --query 'logGroups[].logGroupName' --output text

# Or directly from the Lambda function configuration
aws lambda get-function-configuration --function-name "<function-name>" \
  --query 'LoggingConfig.LogGroup' --output text
```

### Post-deploy gate

`scripts/wait-for-healthy.sh URL` gates the container deploy workflows in two
phases. Phase 1 polls `URL/ready` until it answers 2xx several times in a row.
Phase 2 (OIDC mode only, i.e. GCP) calls `URL/health?jwks=refresh` and reads
`checks.scheduled_auth_jwks.status`. `degraded` means the scheduled-task JWKS
endpoint was unreachable at startup and a bounded re-probe did not clear it, so
`/api/scheduled/*` may answer 401. The gate retries up to 8 rounds, then
fails with the reason code (`jwks_fetch_failed`, `jwks_http_error` or
`jwks_invalid_payload`). Any other readable value passes. A `/health` that
cannot be read never fails the gate by itself; the last readable verdict
decides.

- `?jwks=refresh` is opt-in: it re-probes a degraded JWKS endpoint (at most
  once per 10s per instance) and waits up to 2s. Plain `/health`, `/ready` and
  every liveness or uptime probe never probe or wait.
- The check is a deploy-config signal, not a monitor. It does not change the
  top-level `status`, so the GCP uptime check never pages on it, and healthy is
  terminal: a JWKS break after a good start is not shown.
- Knobs: `HEALTH_JWKS_CHECK=0` skips phase 2, `HEALTH_JWKS_MAX_ATTEMPTS`
  (default 8) sets the rounds, spaced by `HEALTH_INTERVAL_SECONDS`. Phase 2
  needs `jq`.
- On a persistent degraded reason, fix `SCHEDULED_TASK_OIDC_JWKS_URL` or the
  egress path and re-run the deploy.

### Frontend Serving and CDN Cache Invalidation

The frontend is built during `docker build` and bundled into the container image at `/app/static`. Lambda and Fargate serve both static assets and `/api/*` directly, so no separate S3 upload is needed.

If you have CloudFront enabled (`enable_cdn = true`) and want to force-clear cached edge assets after a deployment:

```bash
cd terraform/environments/aws
CF_DIST_ID=$(terraform output -raw cloudfront_distribution_id)
aws cloudfront create-invalidation --distribution-id "$CF_DIST_ID" --paths "/*"
```

---

## Azure Deployment Details

### Infrastructure Created

- **Compute:** Azure Container Apps (serverless containers serving both the bundled frontend and API)
- **Database:** Azure PostgreSQL Flexible Server
- **Frontend CDN (optional):** Azure CDN or Front Door fronting Container Apps as a single origin
- **Secrets:** Azure Key Vault
- **Monitoring:** Azure Monitor alerts

```bash
# Deploy with script
./scripts/tf-deploy.sh azure dev
```

---

## GCP Deployment Details

### Infrastructure Created

- **Compute:** Cloud Run service (serverless containers serving both the bundled frontend and API)
- **Database:** Cloud SQL PostgreSQL
- **Frontend Load Balancer (optional):** Global HTTPS Load Balancer with serverless NEG fronting Cloud Run
- **Secrets:** Secret Manager
- **Monitoring:** Cloud Monitoring alerts
- **Optional:** Cloud Armor (WAF/DDoS protection)

```bash
# Deploy with script
./scripts/tf-deploy.sh gcp dev
```

### Experimental: GCP Compute CUD term from the recommendation plan

The global setting `experimental_gcp_plan_term` (Settings, "Experimental" card; migration 000173) is off by default. When on, GCP Compute Engine recommendations take their term from each recommendation's root plan instead of defaulting to 1 year. The plan payload shape is unverified against a live Recommender, so leave it off unless you are testing it.

Recommendations are not marked with where their term came from, so after you flip the flag, rows stored under the old and new behavior can mix terms and the UI cannot tell them apart (#857, decided to document rather than add a per-recommendation marker). With the flag on, a recommendation that has neither a root plan term nor an explicit term is skipped instead of defaulted to 1 year. Keep the flag off in production.

---

## Archera insured-commitment comparison (optional)

The explicit "Compare with Archera" feature is off by default. It is enabled only when all three settings are set; with none set, the platform makes no Archera request.

| Terraform variable (environment) | Runtime setting | Meaning |
|---|---|---|
| `archera_org_id` | `ARCHERA_ORG_ID` | Archera organization UUID |
| `archera_plan_id` | `ARCHERA_PLAN_ID` | Archera commitment plan UUID (an Archera ID, not a CUDly plan ID) |
| `archera_api_key_secret_arn` (AWS), `archera_api_key_secret_id` (GCP), `archera_api_key_secret_name` (Azure) | `ARCHERA_API_KEY_SECRET` | Reference to the secret holding the Archera API key |

The Beta catalog quote (`GET /api/insurance/catalog-quote`) is a separate, default-off feature: it answers 404 unless the runtime environment sets `ARCHERA_BETA_CATALOG_ENABLED=true`. Its contract is spec-derived and pending live verification (#798); there is no Terraform variable for it yet, so set it directly on the runtime.

Create the secret yourself, outside Terraform, so the key never enters Terraform state; Terraform only passes the reference. The platform resolves the key lazily on the first comparison request through the configured secret provider.

Runtime access is scoped to that one secret:

- AWS (Lambda and Fargate): `secretsmanager:GetSecretValue` on the secret ARN only.
- GCP (Cloud Run and GKE): a per-secret `roles/secretmanager.secretAccessor` binding on that secret only.
- Azure (Container Apps and AKS): no new role assignment. The secret lives in the platform Key Vault, where the runtime identity already holds the vault-wide Key Vault Secrets User role. For a secret in a different vault, add a secret-scoped role assignment for the runtime identity on that secret; narrowing the vault-wide grant is a separate owner decision.

Required disclosures, shown verbatim wherever Archera is offered (pkg/common `ArcheraNonGatingDisclosure` and `ArcheraSponsorshipDisclosure`):

> This is entirely optional. CUDly's purchase and management features work fully without Archera.
>
> For full disclosure, Archera sponsors CUDly's Open Source development from a fraction of their insurance premiums.

The GCP secret variable takes the short secret ID, not the `projects/<number>/secrets/<id>` resource name: the per-secret binding sets the project, and the full name makes the binding be replaced on every apply.

The comparison shows Archera's own figures as returned by its API. Amounts carry no currency (Archera provides none), premiums are already included in totals, and an unknown value is shown as unknown, never as zero. Products Archera does not document as supported are shown as "not known to be supported by Archera". Nothing in this view is a guarantee or a purchase; the existing Archera disclosures stay in place.

### Per-recommendation and purchase-time quotes (v1)

When all three Archera settings are configured, users can also request an explicit per-row Archera quote from Opportunities rows (the row info button), the single-bucket purchase modal (`Check Archera quote`), and the Purchase History approval dialog (`Check Archera quote`). Requests happen only on click, never on load, and are strictly fail-open: a slow, failing, or unavailable quote never blocks, delays, or alters a purchase or approval request.

- **Scope and eligibility:** AWS EC2 Instance Savings Plans only (1-year or 3-year term, with stored source account, offering ID, region, instance family, plan type, payment option, and positive hourly commitment). Everything else is ineligible (`422`) with no vendor call.
- **Plan-membership requirement:** v1 reads the configured Archera commitment plan (`ARCHERA_PLAN_ID`) and returns figures only when that plan already contains a single exact matching line item. Zero matches return `200` with `status: "unavailable"` (no figures); multiple matches return `409`.
- **UI limits:** Purchase modal quotes are available at 100% capacity only (below 100%, the purchase amount is scaled and floored to cents and no request is sent). The multi-bucket fan-out modal does not show inline quotes; its buckets can be quoted during approval in Purchase History. Approvals opened via an email deep link do not show a quote control because the approval token authorizes approval details only, not the insurance routes. Emails never include Archera figures.
- **Caveat and identity check:** Shown figures are Archera's own hypothetical figures from your Archera plan, not a bindable quote or a guarantee, may differ from the price you pay, and carry no currency. Both purchase and approval views compare the quoted hourly commitment (exact decimal), duration, plan type, instance family, and payment option against the row being bought or approved, and hide the figures on any mismatch.
- **API routes and authorization:**
  - `GET /api/insurance/recommendations/{id}` quotes a stored recommendation. Requires session or API key auth with `view:recommendations`, unrestricted account scope, and global constraints (scoped callers receive `404` before any lookup or vendor call).
  - `GET /api/insurance/executions/{executionId}/recommendations/{recId}` quotes a selected, persisted recommendation on a purchase execution at its sized commitment. Requires the same insurance access check plus `view:purchases` with the execution in the caller's account scope (session or API key only; approval tokens receive `401`).
- **Rate limit and timeout:** Both quote routes share the per-user `insurance_quote` bucket (30 requests per 60 seconds; `429` with `Retry-After: 60` when exceeded) and a 20-second server request budget (`504` on timeout); Archera's own `429` responses are also passed through with the vendor's `Retry-After` when positive. Each quote pages through the plan's line items (100 per page) and calls the comparison endpoint only when a single matching line item is found. The bucket is per user rather than a deployment-wide vendor cap (`known_issues/46_archera_quote_rate_limit_scope.md`).
- **Verification status:** v1 is fixture-verified against the documented Archera API schema; no live Archera response has been recorded yet, and the feature stays off by default.

## Deploying Code Updates

When infrastructure already exists and you only need to update application code:

### Using the Deploy Script

```bash
./scripts/tf-deploy.sh aws dev                  # dev
./scripts/tf-deploy.sh aws prod                  # production
./scripts/tf-deploy.sh aws dev plan              # dry run
```

The script: initializes Terraform if needed, runs `terraform apply` with the profile-specific tfvars, and shows outputs on success.

### Manual Steps

```bash
# 1. Build image
GIT_COMMIT=$(git rev-parse --short HEAD)
AWS_ACCOUNT_ID=$(aws sts get-caller-identity --query Account --output text)
IMAGE_URI="${AWS_ACCOUNT_ID}.dkr.ecr.us-east-1.amazonaws.com/cudly:${GIT_COMMIT}"

docker build --platform linux/arm64 --build-arg VERSION="$GIT_COMMIT" -t "$IMAGE_URI" .

# 2. Push to ECR
aws ecr get-login-password --region us-east-1 | \
  docker login --username AWS --password-stdin ${AWS_ACCOUNT_ID}.dkr.ecr.us-east-1.amazonaws.com
docker push "$IMAGE_URI"

# 3. Force replace Lambda
cd terraform/environments/aws
terraform apply -replace="module.compute_lambda[0].aws_lambda_function.main" -auto-approve
```

### Database migrations

Schema migrations also run in a one-shot step at deploy time, off the request
path (#31). On AWS dev and staging, `.github/workflows/deploy-aws-lambda.yml`
runs the step "Run database migrations" right after `terraform apply`. It
invokes the Lambda function with the payload `{"action":"migrate"}`. The
function handles that event before it opens its lazy database connection, runs
the runner once and returns `{"status":"ok","from":N,"to":M}`.
`scripts/check-lambda-migrate-result.sh` fails the step when the invoke
reports a `FunctionError` or the payload status is not `ok`. A successful run
writes `migrations ok: from N to M` to the job summary. The step has a
20-minute timeout. Production is excluded from the step: it migrates only on
demand (see below). The production rollout is not done (#1967), and the
Fargate workflow (`deploy-aws-fargate.yml`) has no migrate step.

GCP and Azure run the same binary mode as a job (#1966). The compute modules
create a Cloud Run job (`<service>-migrate`, `migrate-job.tf`) and a Container
Apps job (`<app>-migrate`) that use the same image, database settings,
secrets and identity as the service and run `/app/cudly --migrate`, bypassing
`/entrypoint.sh`. After `terraform apply`, `deploy-gcp.yml` executes the Cloud
Run job with `gcloud run jobs execute --wait`, and `deploy-azure.yml` starts a
Container Apps job execution and polls it. Both steps ("Run database
migrations") fail the deploy unless the execution succeeds, skip production
like the AWS step, and time out after 25 minutes (the job itself after 20).
The Azure deploy identity needs the `Microsoft.App/jobs` actions added to
`terraform/environments/azure/ci-cd-permissions/locals_compute.tf`; a human
must re-apply that bootstrap stack before the first deploy that creates the
job. The GCP deploy identity already holds `roles/run.admin`. These workflows
are paused, so none of this has run against a real cloud yet. The flip of
`auto_migrate` to `false` on GCP and Azure is pending: it is the owner's step
after a verified apply (#31 D4), and until then the lazy path below still
runs there.

The lazy path still exists as a safety net. When `DB_AUTO_MIGRATE=true`
(Terraform variable `database_auto_migrate`: `false` in `github-dev.tfvars`,
`github-staging.tfvars` and `github-prod.tfvars` for Lambda; non-prod Fargate
keeps `auto_migrate = true` in `compute.tf` because `deploy-aws-fargate.yml`
has no deploy-time migrate step; defaults to `true` for standalone applies),
`ensureDB` also
runs the migrations on the first database connection of each instance. The
golang-migrate advisory lock serializes the two paths. The lazy path is
fail-open: a migration error is logged, reported by the `migrations` check of
`/health`, and the app keeps serving. Its time limit is
`CUDLY_MIGRATION_TIMEOUT` (a Go duration such as `180s`, default `120s`); it
does not apply to the deploy-time runner. With `DB_AUTO_MIGRATE` off, the
`migrations` check reports `disabled`. GCP and Azure keep `auto_migrate = true`
until the owner flips it (see above). The lazy
path still honors `CUDLY_FORCE_MIGRATION_VERSION` without the validation the
deploy-time event applies to `force_version`, so do not set it there.

#### Run the migrations by hand

Run the same invoke against a dev or staging environment. Before invoking
against production, confirm the AWS account and region
(`aws sts get-caller-identity`, `aws configure get region`) match the
production environment, and take a database snapshot first. The sample uses
the `aws` CLI's current credentials and the Terraform state in your checkout,
so verify both point at the environment you intend:

```bash
FUNCTION_NAME=$(cd terraform/environments/aws && terraform output -raw lambda_function_name)
OUT=$(mktemp -d)
aws lambda invoke --function-name "$FUNCTION_NAME" --cli-read-timeout 0 \
  --cli-binary-format raw-in-base64-out --payload '{"action":"migrate"}' \
  "$OUT/payload.json" > "$OUT/invoke.json"
scripts/check-lambda-migrate-result.sh "$OUT/invoke.json" "$OUT/payload.json"
```

The payload accepts two optional fields: `timeout_seconds` (1 up to 900, and
never more than the invoke time left) and `force_version` (see "Dirty
migration state" below). Without `timeout_seconds`, the run is bounded by 15
minutes or by the time left before the Lambda deadline minus a 20-second
margin, whichever is shorter. The run is refused when less than 30 seconds of
budget remain.

On GCP and Azure, run the job by hand. Confirm the project or subscription
first (`gcloud config get-value project`, `az account show`), and take a
database snapshot before running against production. The job names are the
Terraform outputs `cloud_run_migrate_job_name` (with `region`) and
`container_app_migrate_job_name` (with `resource_group_name`):

```bash
# GCP: exits non-zero when the execution fails
gcloud run jobs execute "<service>-migrate" --region "<region>" --wait

# Azure: start, then poll the execution until it is Succeeded or Failed
az containerapp job start --name "<app>-migrate" --resource-group "<resource-group>"
az containerapp job execution show --name "<app>-migrate" \
  --resource-group "<resource-group>" --job-execution-name "<execution-name>" \
  --query properties.status --output tsv
```

The job has no `--migrate-force-version`; to clear a dirty row, follow the
manual procedure under "Dirty migration state" with the binary from a shell
that has the database environment.

From a shell that has the app's database environment (`DB_HOST`,
`DB_PASSWORD` or the secret settings, and so on), the binary runs the same
code. Check which database endpoint, account and region that environment
points at before you run it; do not run it from a laptop against production
unless that is intended.

```bash
go run ./cmd/server --migrate
```

Besides the schema, `--migrate` (and the Lambda event) creates or activates
the admin user when `ADMIN_EMAIL` is set, and then requires
`ADMIN_PASSWORD_SECRET` to resolve. Unset `ADMIN_EMAIL` to skip the admin
step. In the container image the binary is `/app/cudly`. The process exits 0 on
success and 1 on failure. `--migrate` cannot be combined with `--task`.

#### Failure modes

- **Deploy fails at "Run database migrations".** The log shows the reason from
  `check-lambda-migrate-result.sh`, truncated to 500 bytes. Read the function
  log for the full error, fix the migration, and re-run the workflow.
- **Dirty migration state.** If a run fails or is killed mid-file,
  `schema_migrations.dirty` stays `true` and every later run refuses to
  start. The runner never heals this on its own. The lazy `ensureDB` path
  behaves the same way: it reports the dirty row as a failed migration, does
  not clear it, and the app keeps serving on the existing schema. Each new
  instance retries and fails again. Each migration file runs in one
  transaction, so a dirty row at version N normally means N's SQL rolled back
  and none of its changes exist. Rarely, N's SQL committed and only the
  clean-flag update failed, so all of its changes exist. Recover in this
  order:
  1. Take a database snapshot.
  2. Stop writers and traffic, or accept downtime, before you touch the row.
  3. Read the state with `SELECT version, dirty FROM schema_migrations;`.
  4. Open the file for N, the `N_*.up.sql` file in
     `internal/database/postgres/migrations/`, and check every object it
     creates, alters or drops (tables, columns, indexes, constraints,
     functions) against the live schema. For example, check a table with
     `\d <table>`.
  5. If none of its objects exist, N rolled back. Find and fix the cause of
     the failure first: the migration file in the deployed image, or the data
     it failed on. Forcing the previous version re-runs N in the same invoke,
     so an unfixed cause fails N again and leaves the row dirty again.
  6. If all of its objects exist, N committed. Force N itself. Forcing N on a
     rolled-back migration marks it applied and loses its DDL permanently
     while the schema looks fine.
  7. If only some of its objects exist, stop and escalate to the owner. A
     rolled-back file leaves none of its objects, so partial presence means
     the file was not transactional or someone applied it by hand.
  8. Force the version: the previous version for step 5 (the highest version
     below N that has a migration file; numbering has gaps, so it is not
     always N minus 1), or N for step 6.

  Force with `force_version` in the Lambda payload
  (`{"action":"migrate","force_version":V}`) or with
  `go run ./cmd/server --migrate --migrate-force-version V`. A forced run
  also applies every pending migration in the same invoke: forcing the
  previous version re-applies N, forcing N skips it for good. Any other
  value, or a clean database, is refused. In production, `force_version` is
  owner-only and needs a second reviewer. `CUDLY_FORCE_MIGRATION_VERSION` is
  refused by the runner when no `force_version` is given with it.
- **Timeout.** A run that reaches its budget is cancelled, which can leave
  the row dirty (see above). Raise `timeout_seconds` for a long migration, or
  run `--migrate` from a host without the Lambda ceiling.
- **Lazy path failing.** A failed lazy attempt does not stop the app. It shows
  as `failed` in the `migrations` check of `/health`.

### Release ordering: Redshift re-drive (#1832) after the attempt journal (#1824)

A Redshift purchase dispatched before the attempt journal existed in an
environment has no journal record. If AWS changes that tuple's offering within
the 24h re-drive horizon, a Retry of such a row could buy a second reserved
node. So in every environment (dev, staging, prod, any other):

- Deploy the release that contains #1832 (it lifts the Redshift re-drive and
  Retry refusal) no earlier than 24h after the release that contains #1824 and
  migration 000161 is live there.
- Never ship #1824 and #1832 in the same release, or #1832 within 24h of #1824.
- Start the 24h clock when migration 000161 is confirmed applied in that
  environment, not when the deploy finishes. On dev and staging the deploy-time
  step runs them and fails the deploy on error (see "Database migrations");
  where `DB_AUTO_MIGRATE` is on they run at app start and a failed run is only
  reported by the `migrations` check of `/health` (see "Post-deploy gate" for
  the deploy gate's other `/health` check). In production, `DB_AUTO_MIGRATE`
  is off (`github-prod.tfvars`), nothing migrates at app start, the check
  reads `disabled`, and migrations run only by hand. A finished deploy is
  not proof. Confirm with `SELECT version, dirty FROM
  schema_migrations;` (version 161 or higher and `dirty` false). Confirming
  later only lengthens the wait. The oldest `purchase_attempts` row is not
  proof either: the table stays empty until the first Redshift purchase after
  the deploy.

Both changes are already on `main` (#1824 is `71b5e29a`, #1832 is `af8f5434`),
so an environment still running a build from before #1824 cannot take both from
one deploy of `main`. Do it in two deploys:

1. Deploy `6fd9a2ef` (the parent of `af8f5434`: it has #1824 but not #1832).
   Use the Rollback section below (`git checkout 6fd9a2ef`, then
   `./scripts/tf-deploy.sh <cloud> <environment>`, for example `aws prod`).
   The CI deploy workflow deploys the ref it is dispatched on, and whether a
   ref at that commit passes an environment's deploy trust conditions depends
   on the environment, so check before relying on it.
2. Wait 24h from the moment 000161 is confirmed applied, then `git checkout main`
   and deploy it the same way.

An environment with no Redshift row in `purchase_executions` has no such rows
and can skip the wait. Check with:

```sql
SELECT count(*) FROM purchase_executions e,
  jsonb_array_elements(CASE WHEN jsonb_typeof(e.recommendations) = 'array'
                            THEN e.recommendations ELSE '[]'::jsonb END) r
 WHERE r->>'service' IN ('redshift', 'data-warehouse');
```

A count of 0 means the exemption applies; anything else means wait.

Rolling back to a build without #1824 (see Rollback below) leaves Redshift rows
dispatched in the meantime without a journal record. After such a rollback the
24h wait restarts from the next deploy of #1824.

Dev was handled by merge timing (#1824 went live there at 2026-11-06T23:38:42Z).
See `known_issues/39_redshift_dedupe_window.md`.

### Release ordering: interactive RI exchanges count toward the daily cap (#145)

Interactive RI exchanges (`POST /api/ri-exchange/execute` for AWS, the Azure
instance exchange) are recorded in `ri_exchange_direct_executions`, and from
this release the RI exchange daily cap counts them. Every unresolved AWS row
that is `submitted` or `unknown` starts holding its `max_payment_due` against
the global cap at the moment of deploy, whatever its age, so stuck rows from
before the release can block automated and approved exchanges immediately.

Before deploying (the operator who runs the deploy, in every environment):

1. List the unresolved rows, up to what they would hold (read-only):

   ```sql
   SELECT id, provider, status, created_at, max_payment_due, max_payment_currency
     FROM ri_exchange_direct_executions
    WHERE status IN ('submitted', 'unknown')
      AND resolved_at IS NULL
    ORDER BY created_at;
   -- Total AWS hold (USD rows only): add
   --   SELECT sum(max_payment_due) ... AND provider = 'aws' AND upper(max_payment_currency) = 'USD'
   ```

   On a database that does not have migration 000163 yet, drop the
   `resolved_at IS NULL` line: every row is unresolved there.
2. Resolve each AWS row you can verify at AWS with
   `runbooks/ri-exchange-direct-execution-settle.md` (the API list and
   resolve endpoints, `/api/ri-exchange/direct-executions`). A row resolved
   `failed` holds nothing; resolved `completed` counts its amount only on the
   day it happened.

What is counted:

- Completed rows count `net_payable` (or `max_payment_due` when the provider
  reported none) on the UTC day of completion. Refunds (negative amounts) count 0.
- Unresolved AWS holds count at any age until an operator resolves them.
- Azure holds count only for a rolling 24 hours after creation, because the
  resolve endpoint is AWS-only. Azure counting is best effort relative to a
  concurrent reservation, since the Azure save takes no advisory lock.
- Only USD amounts count; rows in another currency are not counted.

### Re-arming an expired approval step (migration 000164)

An approval-needed plan step whose unapproved root expired within the last
30 days is re-armed once by the notification tick (#1785). The feature is
inert until migration 000164 (`purchase_executions.approval_readopted_at`)
is applied. To size what the first tick may email (at most one email per
plan), run this read-only. It is an upper bound: it omits the single-row,
once-marker and auto-plan/4-eyes clauses, so the real count can be lower:

```sql
SELECT count(*) FROM purchase_executions e JOIN purchase_plans p ON p.id = e.plan_id
 WHERE e.status = 'expired' AND e.updated_at >= now() - interval '30 days'
   AND e.cloud_account_id IS NULL AND e.retry_attempt_n = 0
   AND e.retry_execution_id IS NULL AND e.ladder_run_id IS NULL
   AND e.step_number = COALESCE((p.ramp_schedule->>'current_step')::int, 0) + 1
   AND p.enabled AND NOT COALESCE((p.ramp_schedule->>'dates_managed')::boolean, false);
```

The down migration drops the column and so discards every once-marker.

### CI/CD Integration

The repository's AWS deploy workflows (`.github/workflows/deploy-aws-lambda.yml` and `.github/workflows/deploy-aws-fargate.yml`) authenticate to AWS with keyless GitHub Actions OIDC rather than long-lived `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` secrets.

Bootstrap the OIDC provider and least-privilege deploy role (`cudly-terraform-deploy`) once by hand with `terraform/environments/aws/ci-cd-permissions/` (see `terraform/environments/aws/ci-cd-permissions/README.md`), then configure the repository/environment variable `AWS_ROLE_TO_ASSUME` and grant `id-token: write` only on jobs that assume the role:

```yaml
jobs:
  build-and-deploy:
    runs-on: ubuntu-24.04-arm
    environment: dev
    permissions:
      id-token: write
      contents: read
    steps:
      - uses: actions/checkout@v4
        with:
          persist-credentials: false
      - uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: ${{ vars.AWS_ROLE_TO_ASSUME }}
          aws-region: ${{ vars.AWS_REGION }}
```

In production workflows, pin GitHub Actions to full commit SHAs as done in `.github/workflows/deploy-aws-lambda.yml`.

---

## Fargate (Side-by-Side with Lambda)

You can run Fargate alongside an existing Lambda deployment for comparison testing. The Terraform setup uses the single root `terraform/environments/aws` with separate `.tfvars` profiles under `terraform/profiles/aws/` and separate `.tfbackend` state files under `terraform/environments/aws/backends/`. Each state gets a random suffix (`local.stack_name`) and its own VPC, ECR repository, and RDS PostgreSQL instance.

### Architecture

| | Lambda (`dev`) | Fargate (`fargate-dev`) |
| --- | --- | --- |
| **VPC** | `10.0.0.0/16` (default `vpc_cidr`) | `10.0.0.0/16` (separate VPC; customize `vpc_cidr` if peering) |
| **Compute** | Lambda + Function URL | ECS Fargate + ALB |
| **Database** | RDS PostgreSQL (`aws_db_instance`) | RDS PostgreSQL (`aws_db_instance`) |
| **Frontend** | Bundled in image (optional CloudFront via `enable_cdn`) | Bundled in image (optional CloudFront via `enable_cdn`) |

### Deploy Fargate

Copy the example profile and backend files first:

```bash
cp terraform/profiles/aws/fargate-dev.tfvars.example terraform/profiles/aws/fargate-dev.tfvars
cp terraform/environments/aws/backends/dev.tfbackend.example terraform/environments/aws/backends/fargate-dev.tfbackend
# Edit fargate-dev.tfbackend to use a distinct state key (e.g. fargate-dev/terraform.tfstate)
# and edit fargate-dev.tfvars with your values
```

Then deploy with `./scripts/tf-deploy.sh aws fargate-dev` or run Terraform manually:

```bash
cd terraform/environments/aws

# Initialize with fargate-dev backend
terraform init -backend-config=backends/fargate-dev.tfbackend

# Plan and apply with fargate-dev profile
terraform plan -var-file=../../profiles/aws/fargate-dev.tfvars
terraform apply -var-file=../../profiles/aws/fargate-dev.tfvars    # ~10-15 minutes

# Get URLs
terraform output fargate_api_url
terraform output frontend_url
```

### Compare Performance

```bash
cd terraform/environments/aws

# Lambda (1-2s cold start, then fast)
time curl "$(terraform output -raw lambda_function_url)/health"

# Fargate (consistent ~100-200ms)
time curl "$(terraform output -raw fargate_api_url)/health"
```

### Fargate Configuration (tfvars)

See `terraform/profiles/aws/fargate-dev.tfvars.example` and `terraform/environments/aws/variables.tf`:

```hcl
compute_platform = "fargate"

fargate_cpu                    = 512     # 256, 512, 1024, 2048, 4096
fargate_memory                 = 1024
fargate_desired_count          = 1
fargate_min_capacity           = 1
fargate_max_capacity           = 4
# fargate_certificate_arn      = "arn:aws:acm:..." # Optional; ACM cert is auto-wired when subdomain_zone_name + frontend_domain_names are set
fargate_enable_execute_command = false   # ECS Exec for debugging
```

ALB HTTPS is enabled automatically when both `frontend_domain_names` and `subdomain_zone_name` are set (`terraform/environments/aws/compute.tf`), using the provisioned ACM certificate or `fargate_certificate_arn`.

### Switching Between Platforms

Change `compute_platform` in your tfvars and redeploy. When `enable_cdn = true`, the frontend module automatically targets the active compute endpoint (Lambda Function URL or Fargate ALB). Update custom domain DNS if applicable.

### Cleanup

```bash
# Destroy the Fargate stack (uses its own state file, leaving a separate Lambda state intact)
cd terraform/environments/aws
terraform destroy -var-file=../../profiles/aws/fargate-dev.tfvars
```

---

## CDN Architecture

The frontend is bundled into the container image (`/app/static`) and served directly by the compute backend (Lambda, Fargate, Container Apps, or Cloud Run). Adding a CDN is optional (`enable_cdn = false` by default on AWS) and is primarily needed for custom domains and edge caching.

When enabled, the CDN sits in front of a single compute origin for both static assets and `/api/*` requests:

```text
User Request
    |
CDN / Load Balancer (CloudFront / Azure CDN / GCP Global HTTPS LB)
    |
    +--> Compute Backend (Lambda / Fargate / Container Apps / Cloud Run)
           +-- /api/*  --> API handlers
           +-- /*      --> Bundled static files (/app/static)
```

Caching is driven by the origin's `Cache-Control` headers (`min_ttl = 0`, `default_ttl = 0`, `max_ttl = 31536000` in `terraform/modules/frontend/aws/main.tf`). Because the frontend uses relative `/api` paths on the same origin, CORS is not needed when fronted by the CDN or served directly from the compute URL.

### Per-Provider CDN Features

**AWS CloudFront (`terraform/modules/frontend/aws`):** Single compute origin (Lambda Function URL or Fargate ALB), Origin Access Control (OAC) SigV4-signing requests to the Lambda Function URL (`AWS_IAM` auth when `enable_cdn = true`), CloudFront Function for security headers (HSTS, `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`), custom 404-to-`/index.html` SPA routing, and optional WAF (`frontend_waf_acl_arn`).

**Azure CDN (`terraform/modules/frontend/azure`):** Single Container Apps origin via Standard CDN or Front Door, managed SSL certificates, and URL rewrite rules.

**GCP Global HTTPS Load Balancer (`terraform/modules/frontend/gcp`):** Serverless NEG pointing to Cloud Run, managed SSL certificates, security response headers, and optional Cloud Armor.

### Verify CloudFront

Only applicable when `enable_cdn = true`:

```bash
cd terraform/environments/aws
CF_DIST_ID=$(terraform output -raw cloudfront_distribution_id)

# Check origin (shows the single compute origin: Lambda Function URL or Fargate ALB)
aws cloudfront get-distribution --id "$CF_DIST_ID" \
  --query 'Distribution.DistributionConfig.Origins' --output json

# Test routing through CloudFront
CF_URL=$(terraform output -raw frontend_url)
curl -I "$CF_URL/"
curl "$CF_URL/health"
```

---

## Cost Estimates

### AWS Lambda (low traffic, ~100K requests/month, default dev config)

| Resource | Monthly Cost |
| -------- | ------------ |
| Lambda | ~$0.20 |
| RDS PostgreSQL (`db.t4g.micro`, 20 GB storage) | ~$15 |
| `fck-nat` NAT instance (`t4g.nano`) | ~$3-4 |
| Secrets Manager | ~$2-3 |
| CloudFront (optional, `enable_cdn = true`) | ~$1 |
| **Total** | **~$20-23/month** |

### AWS Fargate (1-2 tasks, 24/7)

| Resource | Monthly Cost |
| -------- | ------------ |
| Fargate (0.5 vCPU, 1 GB x 1 task) | ~$18 |
| ALB | ~$16-18 |
| RDS PostgreSQL (`db.t4g.micro`, 20 GB storage) | ~$15 |
| `fck-nat` NAT instance (`t4g.nano`) | ~$3-4 |
| **Total** | **~$52-55/month** |

### Multi-Cloud Comparison (Serverless, Dev)

| Platform | Estimated Monthly Cost |
| -------- | --------------------- |
| AWS Lambda | ~$20-23 |
| GCP Cloud Run | ~$13-27 |
| Azure Container Apps | ~$18-32 |

### Cost Optimization

- ARM64 Lambda/Fargate: ~20% cheaper than x86
- Single `db.t4g.micro` RDS instance with `enable_rds_proxy = false` keeps baseline database costs low in low-concurrency setups
- Lambda/Cloud Run/Container Apps scale to zero
- `fck-nat` instance avoids managed NAT Gateway hourly costs while keeping private IPv4 egress for ECR pulls
- Leave `enable_cdn = false` unless you need a custom domain or edge caching (`PriceClass_100` limits edge locations to US/Europe when enabled)
- Fargate Spot: up to 70% discount for non-critical workloads

---

## Monitoring

### AWS Lambda

```bash
cd terraform/environments/aws
LOG_GROUP=$(terraform output -raw lambda_log_group_name)
aws logs tail "$LOG_GROUP" --follow
aws logs tail "$LOG_GROUP" --filter-pattern "ERROR" --since 10m
```

### AWS Fargate

```bash
cd terraform/environments/aws
CLUSTER=$(terraform output -raw fargate_cluster_name)
SERVICE=$(terraform output -raw fargate_service_name)
LOG_GROUP=$(terraform output -raw fargate_log_group_name)

# Service status
aws ecs describe-services --cluster "$CLUSTER" --services "$SERVICE" \
  --query 'services[0].{Status:status,Running:runningCount,Desired:desiredCount}'

# Logs
aws logs tail "$LOG_GROUP" --follow

# ECS Exec (if fargate_enable_execute_command = true)
aws ecs execute-command --cluster "$CLUSTER" --task <task-id> \
  --container app --interactive --command "/bin/sh"
```

### Azure Container Apps

```bash
az containerapp logs show --name cudly-dev --resource-group cudly-rg
```

### GCP Cloud Run

```bash
gcloud run services logs read cudly-dev --region us-central1
```

---

## Maintenance

### Container Registry Cleanup

Each cloud provider has lifecycle policies configured via Terraform (`terraform/modules/registry/{aws,azure,gcp}/`):

- **AWS ECR:** Keep last 10 tagged images, delete untagged after 7 days, vulnerability scanning on push
- **GCP Artifact Registry:** Cleanup policies for untagged and old images
- **Azure ACR:** ACR tasks for automated cleanup

### Database Cleanup Jobs

The server's `cleanup` task deletes expired sessions and, via `CleanupOldExecutions(30)`, purchase executions that are completed with `scheduled_date` older than 30 days, canceled with `updated_at` older than 30 days, or in any status other than failed or canceled with `expires_at` older than 30 days. Failed executions are kept, as is any execution that a fired ladder tranche still references. Azure Container Apps schedules it by default; AWS Lambda, AWS Fargate, GCP Cloud Run, GKE and AKS can schedule it on request:

- **Azure Container Apps (when `enable_scheduled_tasks` is true):** a Logic App calls `/api/scheduled/cleanup` daily (`terraform/modules/compute/azure/container-apps/scheduled-tasks.tf`)
- **AWS Lambda (opt-in):** set `enable_cleanup_schedule = true` (default false; `cleanup_schedule` defaults to `rate(1 day)`) in `terraform/environments/aws`. The first run deletes the whole backlog older than 30 days, so export any history you want to keep first.
- **AWS Fargate (opt-in):** the same `enable_cleanup_schedule` / `cleanup_schedule` variables in `terraform/environments/aws` add a `<stack>-fargate-sweep-cleanup` EventBridge rule that runs `./cudly --task cleanup` as a one-off ECS task (`terraform/modules/compute/aws/fargate/sweeps.tf`). The same backlog warning applies.
- **GCP Cloud Run and GKE (opt-in):** set `enable_cleanup_schedule = true` (default false; `cleanup_schedule` defaults to `0 3 * * *`) in `terraform/environments/gcp`. It runs as a Cloud Scheduler job (`scheduled-tasks.tf` in each module) only when the module's `enable_scheduled_tasks` is true; that environment passes it to Cloud Run but not to GKE. The same backlog warning applies.
- **AKS (opt-in):** set `enable_cleanup_schedule = true` (default false; `cleanup_schedule` defaults to `0 3 * * *`) on the AKS module. Like the module's other scheduled tasks, it runs as a Kubernetes CronJob (`terraform/modules/compute/azure/aks/scheduled-tasks.tf`) only when `deploy_kubernetes_resources` is true.

Alternatively, use pg_cron for database-native scheduling.

### RI Marketplace Listing Poll

CUDly learns that an RI listed on the AWS Reserved Instance Marketplace sold, closed or was canceled on AWS, and records its estimated proceeds and AWS fee, only through the marketplace listing poll. The poll has no schedule of its own: it runs inside the server's `finalize_revocations` task, after the revocation repair. It therefore runs only where `finalize_revocations` is scheduled, and turning that schedule off also stops the poll:

- **AWS Lambda:** hourly by default. `enable_finalize_revocations_schedule` (default `true`) and `finalize_revocations_schedule` (default `rate(1 hour)`) in `terraform/environments/aws`.
- **AWS Fargate:** hourly by default, as a one-off ECS task. The same `enable_finalize_revocations_schedule` (default `true`) and `finalize_revocations_schedule` (default `rate(1 hour)`) variables in `terraform/environments/aws`.
- **AKS:** hourly by default, as a Kubernetes CronJob, when `deploy_kubernetes_resources` is true. `enable_finalize_revocations_schedule` (default `true`) and `finalize_revocations_schedule` (default `30 * * * *`) on the AKS module.
- **GCP Cloud Run, GKE and Azure Container Apps:** hourly by default, as a Cloud Scheduler job (GCP) or a Logic App (Container Apps), when the module's `enable_scheduled_tasks` is true. `enable_finalize_revocations_schedule` (default `true`) and `finalize_revocations_schedule` (default `30 * * * *`) in `terraform/environments/gcp` and `terraform/environments/azure`. `terraform/environments/gcp` does not pass `enable_scheduled_tasks` or `app_url` to GKE, so a GKE deployment from there has no Cloud Scheduler jobs.

### Ladder Reconcile Sweep

The `ladder_reconcile` task settles fired ladder tranches: it marks a tranche active once its purchase completes and releases it when the purchase fails or goes stale (6 hours). It is not gated by the ladder switches and does nothing when no tranche is fired, so it is on by default on every platform. Run it well inside the 6-hour window.

- **AWS Lambda and Fargate:** hourly. `enable_ladder_reconcile_schedule` (default `true`) and `ladder_reconcile_schedule` (default `rate(1 hour)`) in `terraform/environments/aws`.
- **AKS, GCP Cloud Run, GKE and Azure Container Apps:** hourly at minute 15. `enable_ladder_reconcile_schedule` (default `true`) and `ladder_reconcile_schedule` (default `15 * * * *`) in `terraform/environments/gcp` and `terraform/environments/azure`, under the same `enable_scheduled_tasks` / `deploy_kubernetes_resources` conditions as the finalize sweep above.

### Deployments without a fire sweep

A deployment with `FIRE_SWEEP_SCHEDULED=false` runs no `fire_scheduled_purchases` sweep, so a delayed purchase would never execute. It refuses delayed approvals (409) and refuses any `PUT /api/config` that sets a non-zero `purchase_delay_hours` (400). One request fixes both: `PUT /api/config` with `{"purchase_delay_hours": 0}`. Retry the approval afterwards.

GKE deployed from `terraform/environments/gcp` is always a no-sweep deployment. That root passes no `enable_scheduled_tasks` and no `app_url` to the GKE module, so it schedules no fire sweep, and delayed purchases are refused there. This is deliberate: no Cloud Scheduler URL has been chosen for that root, so none is guessed. To enable delayed purchases on GKE, pick the URL Cloud Scheduler should call, then pass `enable_scheduled_tasks = true` and that `app_url` in `terraform/environments/gcp/compute.tf`.

---

## Troubleshooting

### Docker Build Fails

```bash
docker ps                   # is Docker running?
docker system df            # disk space
go build ./cmd/server       # syntax errors?
go mod tidy                 # dependency issues?
```

### Lambda Function Not Updating

Terraform may show "No changes" if the image tag didn't change. Force replace:

```bash
terraform apply -replace="module.compute_lambda[0].aws_lambda_function.main" -auto-approve
```

### Database Connection Failed

```bash
cd terraform/environments/aws

# Check Lambda is in VPC
FUNCTION_NAME=$(terraform output -raw lambda_function_name)
aws lambda get-function-configuration --function-name "$FUNCTION_NAME" --query 'VpcConfig'

# Check RDS PostgreSQL instance
DB_ID=$(terraform output -raw database_instance_identifier)
aws rds describe-db-instances --db-instance-identifier "$DB_ID" \
  --query 'DBInstances[0].{Status:DBInstanceStatus,Endpoint:Endpoint.Address,Class:DBInstanceClass}'

# If enable_rds_proxy = true in terraform/environments/aws/database.tf, also check RDS Proxy
aws rds describe-db-proxies --query 'DBProxies[].{Name:DBProxyName,Status:Status,Endpoint:Endpoint}'
```

### Multi-Account Cross-Account Access

Declare every AWS account the deployment will call `sts:AssumeRole` against. Nothing is reachable
cross-account until you do.

| Deployment shape | Setting |
| ---------------- | ------- |
| Terraform (`terraform/environments/aws`) | `cross_account_target_account_ids = ["111111111111", ...]` in your tfvars |

It renders an `aws:ResourceAccount` condition onto the grant. An account that is not listed is
denied by IAM, not merely by the app's account selection. Leaving the setting empty creates **no
cross-account grant at all**, which is the intended fail-closed default rather than an oversight.

For accounts using `bastion` auth mode, list the **bastion's** account ID rather than the target's.
Only the first hop runs on the deployment's own identity; the bastion assumes into the target on its
own identity policy, which this setting does not govern.

> **Upgrading an existing multi-account deployment**: the grant used to be scoped by role name only
> (`arn:aws:iam::*:role/CUDly*`), which matched a CUDly role in *every* AWS account rather than in
> yours (#1636). List your linked accounts **in the same change that picks up this version**. The
> Terraform apply removes `aws_iam_role_policy.cross_account_sts` and exits 0, so the first symptom
> otherwise is a runtime `AccessDenied` during collection, not a failed deploy.

### Multi-Account Credential Encryption

Multi-account support requires an AES-256-GCM encryption key for stored cloud account credentials. Terraform creates the key secret automatically (`terraform/environments/aws/secrets.tf` and `terraform/modules/secrets/aws/main.tf`).

**New environment variables (AWS Lambda):**

| Variable | Source | Purpose |
| -------- | ------ | ------- |
| `CREDENTIAL_ENCRYPTION_KEY_SECRET_ARN` | Terraform → Lambda env | ARN of Secrets Manager secret holding the 32-byte AES key |
| `CREDENTIAL_ENCRYPTION_KEY` | Direct (local dev only) | 64-char hex key; bypasses Secrets Manager |
| `CUDLY_MAX_ACCOUNT_PARALLELISM` | Terraform → Lambda env | Fan-out goroutine cap for parallel account execution (default: `10`) |

**Migration 000011** (`000011_cloud_accounts`) adds:

- `cloud_accounts` — central registry for all managed accounts (AWS/Azure/GCP)
- `account_credentials` — encrypted credential material
- `account_service_overrides` — sparse per-account service config overrides
- `plan_accounts` — M2M join: which accounts a purchase plan targets
- `cloud_account_id` FK column on `purchase_executions`, `purchase_history`, `savings_snapshots`, `ri_exchange_history`

**Migration 000012** (`000012_global_config_fields`) adds `auto_collect`, `collection_schedule`, and `notification_days_before` columns to the `global_config` table.

**Migration 000013** (`000013_add_running_status`) adds a `running` status value to the `purchase_executions` status enum.

**Migration 000014** (`000014_azure_auth_mode`) adds `azure_auth_mode` column to `cloud_accounts`. Supported values: `client_secret`, `managed_identity`, `workload_identity_federation`.

**Migration 000015** (`000015_gcp_auth_mode`) adds `gcp_auth_mode` column to `cloud_accounts`. Supported values: `service_account_key`, `application_default`, `workload_identity_federation`.

**Migration 000016** (`000016_aws_wif`) adds `aws_web_identity_token_file` column to `cloud_accounts`, used for AWS Workload Identity Federation (token file path on the host platform).

If `DB_AUTO_MIGRATE=true` (the Terraform default; the Go default is false), migration 000011 runs automatically on Lambda cold start. To run manually:

> The URL scheme is `pgx5://`, not `postgres://`. golang-migrate selects its
> driver by scheme, and `migrate` is built here with `-tags pgx5` so it does not
> link `lib/pq` (issue #1849). A `postgres://` URL fails with
> `unknown driver postgres`.
>
> Pass the password in `PGPASSWORD`, not in the URL. Left raw in the URL, a
> password containing `@`, `:`, `/`, `%`, `#`, `?` or spaces breaks it; through
> `PGPASSWORD` it needs no encoding, and it stays out of the command line.

```bash
DB_SECRET_ARN=$(cd terraform/environments/aws && terraform output -raw database_password_secret_arn)
DB_PASSWORD=$(aws secretsmanager get-secret-value --secret-id "$DB_SECRET_ARN" --query SecretString --output text | jq -r .password)
RDS_ENDPOINT=$(cd terraform/environments/aws && terraform output -raw database_endpoint)

PGPASSWORD="$DB_PASSWORD" migrate -path internal/database/postgres/migrations \
  -database "pgx5://cudly@${RDS_ENDPOINT}:5432/cudly?sslmode=require" up
```

Without Terraform outputs, look up the exact secret ARN first (`get-secret-value` does not accept wildcards, and the secret uses `name_prefix`):

```bash
DB_SECRET_ARN=$(aws secretsmanager list-secrets --filters Key=name,Values=cudly-dev- \
  --query 'SecretList[?contains(Name, `db-password-`)].ARN | [0]' --output text)
```

---

### Migrations Not Running

See "Database migrations" above for the deploy-time runner and its failure modes. Check: `DB_AUTO_MIGRATE=true`, `DB_MIGRATIONS_PATH=/app/migrations` (in the production container image), and correct credentials. To run manually:

```bash
DB_SECRET_ARN=$(cd terraform/environments/aws && terraform output -raw database_password_secret_arn)
DB_PASSWORD=$(aws secretsmanager get-secret-value --secret-id "$DB_SECRET_ARN" --query SecretString --output text | jq -r .password)
RDS_ENDPOINT=$(cd terraform/environments/aws && terraform output -raw database_endpoint)

PGPASSWORD="$DB_PASSWORD" migrate -path internal/database/postgres/migrations \
  -database "pgx5://cudly@${RDS_ENDPOINT}:5432/cudly?sslmode=require" up
```

### Terraform State Lock

Before clearing a lock, confirm no live Terraform or CI run is still holding it; removing an active lock risks state corruption. Follow [`runbooks/terraform-stuck-lock.md`](../runbooks/terraform-stuck-lock.md) for the safe verification and recovery steps (workflow dispatch or S3 `.tflock` removal). For local CLI locks after confirming the owning process is dead:

```bash
terraform force-unlock <LOCK_ID>
```

### Fargate Tasks Not Starting

```bash
aws ecs describe-services --cluster "$CLUSTER" --services "$SERVICE" --query 'services[0].events[:5]'
# Common: image pull errors, resource limits, health check failures
```

### ALB Returns 502/504 Through CloudFront

Test ALB directly to isolate:

```bash
ALB_DNS=$(terraform output -raw fargate_alb_dns_name)
curl "http://${ALB_DNS}/health"
# If ALB works but CloudFront doesn't: check origin settings, custom header, security groups
```

### Rollback

Deploy the previous git commit:

```bash
git log --oneline -5
git checkout <previous-commit>
./scripts/tf-deploy.sh aws dev
git checkout main
```

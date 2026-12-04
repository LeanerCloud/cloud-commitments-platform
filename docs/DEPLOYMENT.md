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
cp dev.tfvars.example dev.tfvars  # edit with your values

terraform init -backend-config=backends/dev.tfbackend
terraform plan -var-file=dev.tfvars
terraform apply -var-file=dev.tfvars
```

Terraform automatically handles: Docker image build/push (via build module), frontend build/deploy to CDN, CDN cache invalidation, and admin user creation.

### Prerequisites

- Docker with buildx support
- Terraform >= 1.6.0
- Go 1.26.11+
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
│   ├── database/       # aws/ (Aurora), azure/ (Flexible Server), gcp/ (Cloud SQL)
│   ├── frontend/       # aws/ (CloudFront+S3), azure/ (CDN+Blob), gcp/ (Cloud CDN+GCS)
│   ├── monitoring/     # aws/, azure/, gcp/
│   ├── networking/     # aws/ (VPC), azure/ (VNet), gcp/ (VPC)
│   ├── registry/       # aws/ (ECR), azure/ (ACR), gcp/ (Artifact Registry)
│   └── secrets/        # aws/ (Secrets Manager), azure/ (Key Vault), gcp/ (Secret Manager)
└── profiles/
    ├── aws/            # dev.tfvars, prod.tfvars, fargate-dev.tfvars, *.example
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

See `terraform/environments/aws/dev.tfvars.example` for a complete reference. Key variables:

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

**Local (dev):** State stored in `terraform.tfstate` (default).

**Remote (production):** Configure backend using `backends/*.tfbackend` files:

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

- **Compute:** Lambda (ARM64, container image) with Function URL, or Fargate (ECS) with ALB
- **Database:** Aurora Serverless v2 PostgreSQL 16.4 (0.5-2.0 ACU)
- **Network:** VPC (10.0.0.0/16) with IPv6 dual-stack, private/public subnets, no NAT Gateway
- **Proxy:** RDS Proxy for Lambda connection pooling
- **Frontend:** CloudFront (dual-origin: S3 for static, Lambda/ALB for API) + S3
- **Secrets:** Secrets Manager (DB password, JWT secret, session secret)
- **Monitoring:** CloudWatch log groups, alarms, EventBridge scheduled tasks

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
# Expected: {"status":"healthy","version":"...","timestamp":"...","checks":{"config_store":{"status":"healthy"},"auth_store":{"status":"healthy"}}}

# Monitor logs
aws logs tail /aws/lambda/cudly-dev-api --follow
aws logs tail /aws/lambda/cudly-dev-api --filter-pattern "ERROR"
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

### Deploy Frontend

```bash
cd terraform/environments/aws
S3_BUCKET=$(terraform output -raw frontend_bucket)
CF_DIST_ID=$(terraform output -raw cloudfront_distribution_id)

# Build and upload
cd ../../../../frontend && npm install && npm run build

aws s3 sync dist/ "s3://${S3_BUCKET}/" --delete \
  --cache-control "public,max-age=3600"

aws cloudfront create-invalidation --distribution-id "$CF_DIST_ID" \
  --paths "/*"
```

---

## Azure Deployment Details

### Infrastructure Created

- **Compute:** Azure Container Apps (serverless containers)
- **Database:** Azure PostgreSQL Flexible Server
- **Frontend:** Azure Blob Storage (static website) + Azure CDN
- **Secrets:** Azure Key Vault
- **Monitoring:** Azure Monitor alerts

```bash
# Deploy with script
./scripts/tf-deploy.sh azure dev
```

### Deploy Frontend

```bash
az storage blob upload-batch \
  --account-name cudlyfrontendprod \
  --destination '$web' --source dist/ --overwrite

az cdn endpoint purge \
  --resource-group cudly-prod-rg \
  --profile-name cudly-cdn-profile \
  --name cudly-cdn-endpoint --content-paths "/*"
```

---

## GCP Deployment Details

### Infrastructure Created

- **Compute:** Cloud Run service (serverless containers)
- **Database:** Cloud SQL PostgreSQL
- **Frontend:** Cloud Storage + Global HTTPS Load Balancer + Cloud CDN
- **Secrets:** Secret Manager
- **Monitoring:** Cloud Monitoring alerts
- **Optional:** Cloud Armor (WAF/DDoS protection)

```bash
# Deploy with script
./scripts/tf-deploy.sh gcp dev
```

### Deploy Frontend

```bash
gsutil -m rsync -r -d -x ".*\.map$" dist/ gs://cudly-frontend-prod/

gsutil -m setmeta -h "Cache-Control:public, max-age=31536000, immutable" \
  gs://cudly-frontend-prod/js/**

gcloud compute url-maps invalidate-cdn-cache cudly-url-map --path "/*"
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

```yaml
# .github/workflows/deploy.yml
name: Deploy to AWS
on:
  push:
    branches: [main]
jobs:
  deploy:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: aws-actions/configure-aws-credentials@v4
        with:
          aws-access-key-id: ${{ secrets.AWS_ACCESS_KEY_ID }}
          aws-secret-access-key: ${{ secrets.AWS_SECRET_ACCESS_KEY }}
          aws-region: us-east-1
      - run: ./scripts/tf-deploy.sh aws dev
```

---

## Fargate (Side-by-Side with Lambda)

You can run Fargate alongside an existing Lambda deployment for comparison testing. Both connect to the same Aurora database. The terraform setup uses a single directory with different `.tfvars` and `.tfbackend` files per environment.

### Architecture

| | Lambda (`dev`) | Fargate (`fargate-dev`) |
| --- | --- | --- |
| **VPC** | 10.0.0.0/16 | 10.1.0.0/16 (separate) |
| **Compute** | Lambda + Function URL | ECS Fargate + ALB |
| **Database** | Aurora via RDS Proxy | Aurora via direct endpoint |
| **Frontend** | (none yet) | CloudFront + S3 |

### Deploy Fargate

```bash
cd terraform/environments/aws

# Initialize with fargate-dev backend
terraform init -backend-config=backends/fargate-dev.tfbackend

# Plan and apply with fargate-dev vars
terraform plan -var-file=fargate-dev.tfvars
terraform apply -var-file=fargate-dev.tfvars    # ~10-15 minutes

# Get URLs
terraform output fargate_api_url
terraform output frontend_url
```

### Compare Performance

```bash
cd terraform/environments/aws

# Lambda (1-2s cold start, then fast)
time curl $(terraform output -raw lambda_function_url)/health

# Fargate (consistent ~100-200ms)
time curl $(terraform output -raw fargate_api_url)/health
```

### Fargate Configuration (tfvars)

```hcl
compute_platform = "fargate"

fargate_cpu                    = 512     # 256, 512, 1024, 2048, 4096
fargate_memory                 = 1024
fargate_desired_count          = 2
fargate_min_capacity           = 1
fargate_max_capacity           = 10
fargate_enable_https           = false
fargate_enable_execute_command = false   # ECS Exec for debugging
```

### Switching Between Platforms

Change `compute_platform` in your tfvars and redeploy. The frontend module automatically adapts the API endpoint (Function URL vs ALB DNS). Update custom domain DNS if applicable.

### Cleanup

```bash
# Destroy only Fargate (leaves Lambda and database intact)
cd terraform/environments/aws
terraform destroy -var-file=fargate-dev.tfvars
```

---

## CDN Architecture

The frontend is served through CDN with dual-origin routing:

```text
User Request
    |
CDN (CloudFront / Azure CDN / Cloud CDN)
    |
    +-- /api/*  --> Backend (Lambda / Container Apps / Cloud Run)
    +-- /*      --> Static Files (S3 / Blob Storage / Cloud Storage)
```

**Static assets** (JS, CSS, images): Cached 1 year (content-hashed filenames). Compression enabled.
**HTML files**: No cache (`no-cache, no-store, must-revalidate`).
**API requests** (`/api/*`): No caching. All headers, cookies, and query strings forwarded.

The frontend uses relative paths (`/api`) by default. Since the CDN proxies `/api/*` to the backend, requests are same-origin and CORS is not needed.

### Per-Provider CDN Features

**AWS CloudFront:** Origin Access Control (OAC) for S3, CloudFront Function for security headers (HSTS, X-Frame-Options), custom error pages for SPA routing, optional WAF, `X-CloudFront-Secret` header for origin verification.

**Azure CDN:** Static website hosting via Blob Storage, Standard CDN or Front Door, managed SSL certificates, delivery rules for URL rewriting.

**GCP Cloud CDN:** Global HTTPS Load Balancer, Cloud Armor for WAF/DDoS protection, automatic managed SSL certificates.

### Verify CloudFront

```bash
CF_DIST_ID=$(terraform output -raw cloudfront_distribution_id)

# Check origins (should show S3 + Lambda/ALB)
aws cloudfront get-distribution --id "$CF_DIST_ID" \
  --query 'Distribution.DistributionConfig.Origins' --output json

# Test path routing
CF_URL=$(terraform output -raw frontend_url)
curl -I "$CF_URL/"           # X-Cache: Hit from cloudfront (static)
curl "$CF_URL/api/health"    # X-Cache: Miss from cloudfront (API)
```

---

## Cost Estimates

### AWS Lambda (low traffic, ~100K requests/month)

| Resource | Monthly Cost |
| -------- | ------------ |
| Lambda | ~$0.20 |
| Aurora Serverless v2 (0.5 ACU) | ~$43.80 |
| RDS Proxy | ~$10.95 |
| CloudFront + S3 | ~$1 |
| Secrets Manager | ~$1 |
| **Total** | **~$57/month** |

### AWS Fargate (2 tasks, 24/7)

| Resource | Monthly Cost |
| -------- | ------------ |
| Fargate (0.25 vCPU, 0.5GB x 2) | ~$21.90 |
| ALB | ~$16.20 |
| Aurora Serverless v2 (0.5 ACU) | ~$43.80 |
| CloudFront + S3 | ~$1 |
| **Total** | **~$83/month** |

### Multi-Cloud Comparison (Serverless, Dev)

| Platform | Estimated Monthly Cost |
| -------- | --------------------- |
| AWS Lambda | ~$57 |
| GCP Cloud Run | ~$13-27 |
| Azure Container Apps | ~$18-32 |

### Cost Optimization

- ARM64 Lambda/Fargate: 20% cheaper than x86
- Aurora scales to 0.5 ACU when idle
- Lambda/Cloud Run/Container Apps scale to zero
- IPv6 dual-stack eliminates NAT Gateway costs
- CloudFront PriceClass_100: US/Europe only for lower costs
- Fargate Spot: up to 70% discount for non-critical workloads

---

## Monitoring

### AWS Lambda

```bash
aws logs tail /aws/lambda/cudly-dev-api --follow
aws logs tail /aws/lambda/cudly-dev-api --filter-pattern "ERROR" --since 10m
```

### AWS Fargate

```bash
# Service status
aws ecs describe-services --cluster cudly-dev-fargate --services cudly-dev-fargate \
  --query 'services[0].{Status:status,Running:runningCount,Desired:desiredCount}'

# Logs
aws logs tail /ecs/cudly-dev-fargate --follow

# ECS Exec (if enabled)
aws ecs execute-command --cluster cudly-dev-fargate --task <task-id> \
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

The server's `cleanup` task deletes expired sessions and, via `CleanupOldExecutions(30)`, purchase executions that are completed with `scheduled_date` older than 30 days, canceled with `updated_at` older than 30 days, or in any status other than failed or canceled with `expires_at` older than 30 days. Failed executions are kept. Azure Container Apps schedules it by default; AWS Lambda, AWS Fargate, GCP Cloud Run, GKE and AKS can schedule it on request:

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
# Check Lambda is in VPC
aws lambda get-function-configuration --function-name cudly-dev-api --query 'VpcConfig'

# Check RDS Proxy
aws rds describe-db-proxies --db-proxy-name cudly-dev-proxy
# Check database cluster
aws rds describe-db-clusters --db-cluster-identifier cudly-dev-postgres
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

Multi-account support requires an AES-256-GCM encryption key for stored cloud account credentials. Terraform creates the key secret automatically (see `specs/multi-account-execution/iac.md`).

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
DB_PASSWORD=$(aws secretsmanager get-secret-value --secret-id cudly-dev-db-password-* --query SecretString --output text | jq -r .password)
RDS_ENDPOINT=$(cd terraform/environments/aws && terraform output -raw database_proxy_endpoint)

PGPASSWORD="$DB_PASSWORD" migrate -path internal/database/postgres/migrations \
  -database "pgx5://cudly@${RDS_ENDPOINT}:5432/cudly?sslmode=require" up
```

---

### Migrations Not Running

See "Database migrations" above for the deploy-time runner and its failure modes. Check: `DB_AUTO_MIGRATE=true`, `DB_MIGRATIONS_PATH=/app/internal/database/postgres/migrations`, correct credentials. Run manually:

```bash
DB_PASSWORD=$(aws secretsmanager get-secret-value --secret-id cudly-dev-db-password-* --query SecretString --output text | jq -r .password)
RDS_ENDPOINT=$(cd terraform/environments/aws && terraform output -raw database_proxy_endpoint)

PGPASSWORD="$DB_PASSWORD" migrate -path internal/database/postgres/migrations \
  -database "pgx5://cudly@${RDS_ENDPOINT}:5432/cudly?sslmode=require" up
```

### Terraform State Lock

```bash
terraform force-unlock <LOCK_ID>
```

### CloudFront Returns 403

S3 bucket is empty. Deploy frontend or add a placeholder:

```bash
S3_BUCKET=$(terraform output -raw frontend_bucket)
echo "<h1>CUDly</h1>" | aws s3 cp - "s3://${S3_BUCKET}/index.html"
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

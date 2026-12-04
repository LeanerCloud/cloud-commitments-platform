# Monitoring Modules

Comprehensive monitoring infrastructure for CUDly across AWS, GCP, and Azure cloud providers.

## Overview

These Terraform modules provide observability infrastructure including:

- **Dashboards** - Visual representation of platform and database metrics
- **Alerts** - Proactive notifications for compute, database, and application failure markers
- **Log aggregation and filters** - Log metric filters, log sinks, and saved queries
- **Health checks** - External `/health` availability checks (GCP and Azure)
- **Optional X-Ray sampling rule** - AWS sampling rule only (`enable_xray = false` by default; the Go binary does not ship the X-Ray SDK)

---

## AWS CloudWatch Module

**Path:** `terraform/modules/monitoring/aws/`

### Features

- **SNS Topics** - Email and optional Slack webhook notifications, with optional KMS encryption (`enable_sns_encryption = true`, default `false`)
- **CloudWatch Dashboard** - Unified view of Lambda/Fargate, RDS, and log error widgets
- **CloudWatch Alarms** - Automated alerts for:
  - Lambda errors, throttles, duration (when `compute_platform = "lambda"`)
  - RDS PostgreSQL instance CPU and connections (`aws_db_instance`)
  - Application errors (`[ERROR]` log metric filter)
  - Failure markers (`failure_alerts.tf`): `purchase_execution_failed` and `scheduled_task_failed`
  - Optional ladder notice/settle failure alarm (`ladder_alerts.tf`, when `enable_ladder_failure_alarm = true`)
- **Log Metric Filters** - Extract error counts and failure-marker counts from the compute log group
- **Optional X-Ray Sampling Rule** - Creates `aws_xray_sampling_rule` when `enable_xray = true` (default `false`); does not enable active Lambda tracing or bundle the X-Ray SDK
- **Optional Security Services** - GuardDuty (`enable_guardduty`) and Security Hub (`enable_security_hub`), both `false` by default
- **CloudWatch Insights Queries** - Pre-built saved queries (`errors-by-type`, `slow-requests`, `request-volume`)

### Usage

```hcl
module "monitoring" {
  source = "../../modules/monitoring/aws"

  stack_name       = local.stack_name
  environment      = "prod"
  aws_region       = "us-east-1"
  compute_platform = "lambda" # or "fargate"

  # Lambda configuration (if compute_platform is lambda)
  function_name = module.compute_lambda[0].function_name

  # Database and log group (Lambda uses name_prefix "/aws/lambda/<stack>-api-")
  db_instance_identifier = module.database.instance_identifier
  log_group_name         = module.compute_lambda[0].log_group_name

  # Alert destinations
  alert_email_addresses = ["ops@example.com", "oncall@example.com"]
  slack_webhook_url     = var.slack_webhook_url

  # Optional: Customize thresholds
  lambda_error_threshold    = 10
  lambda_duration_threshold = 10000 # ms
  db_cpu_threshold          = 80
  db_connection_threshold   = 80

  # Optional: X-Ray sampling rule only (default false)
  enable_xray        = false
  xray_sampling_rate = 0.1

  tags = {
    Environment = "prod"
    ManagedBy   = "terraform"
  }
}
```

### Outputs

```hcl
# SNS topic ARN for alerts
output "sns_topic_arn" {
  value = module.monitoring.sns_topic_arn
}

# CloudWatch dashboard name
output "dashboard_name" {
  value = module.monitoring.dashboard_name
}

# Key alarm ARNs
output "alarm_arns" {
  value = {
    lambda_errors      = module.monitoring.lambda_errors_alarm_arn
    db_cpu             = module.monitoring.db_cpu_alarm_arn
    application_errors = module.monitoring.application_errors_alarm_arn
    failure_alarms     = module.monitoring.failure_alarm_arns
  }
}
```

### Alarms

| Alarm | Threshold | Evaluation Period | Action |
|-------|-----------|-------------------|--------|
| Lambda Errors | > 10 errors (`lambda_error_threshold`) | 5 minutes (2 periods) | SNS notification |
| Lambda Throttles | > 10 throttles | 5 minutes (1 period) | SNS notification |
| Lambda Duration | > 10 seconds avg (`lambda_duration_threshold`) | 5 minutes (2 periods) | SNS notification |
| DB CPU | > 80% (`db_cpu_threshold`) | 5 minutes (2 periods) | SNS notification |
| DB Connections | > 80 connections (`db_connection_threshold`) | 5 minutes (2 periods) | SNS notification |
| Application Errors | > 20 `[ERROR]` lines (`app_error_threshold`) | 5 minutes (1 period) | SNS notification |
| Purchase Execution Failed | > 0 `purchase_execution_failed` log lines | 5 minutes (1 period) | SNS notification |
| Scheduled Task Failed | > 0 `scheduled_task_failed` log lines | 5 minutes (1 period) | SNS notification |
| Ladder Failure (opt-in) | > 0 matching lines (`enable_ladder_failure_alarm = true`) | 5 minutes (1 period) | SNS notification |

### CloudWatch Insights Queries

**Errors by Type:**

```text
fields @timestamp, @message
| filter @message like /ERROR/
| parse @message /ERROR: (?<error_type>.*?):/
| stats count() by error_type
| sort count desc
```

**Slow Requests:**

```text
fields @timestamp, @message, @duration
| filter @type = "REPORT"
| filter @duration > 5000
| sort @duration desc
| limit 20
```

**Request Volume:**

```text
fields @timestamp
| filter @type = "REPORT"
| stats count() as request_count by bin(5m)
```

---

## GCP Cloud Monitoring Module

**Path:** `terraform/modules/monitoring/gcp/`

### Features

- **Notification Channels** - Email and Slack notifications
- **Log Sinks** - Send error logs to Pub/Sub for processing
- **Log-based Metrics** - Extract metrics from structured logs
- **Cloud Monitoring Dashboard** - Comprehensive metrics visualization
- **Alert Policies** - Automated alerts for:
  - High error rate (5xx responses)
  - High latency (P95 response time)
  - High CPU/memory utilization
  - Database performance issues
- **Uptime Checks** - HTTP health check monitoring from multiple locations

### Usage

```hcl
module "monitoring" {
  source = "../../modules/monitoring/gcp"

  project_id   = var.project_id
  service_name = one(module.compute_cloud_run[*].service_name)
  environment  = "prod"

  # Database configuration (see terraform/environments/gcp/monitoring.tf)
  db_instance_id = module.database.instance_name

  # Service host for uptime checks (strip scheme and trailing slash for uptime_url)
  service_url = trimsuffix(trimprefix(one(module.compute_cloud_run[*].service_uri), "https://"), "/")

  # Alert destinations
  alert_email_addresses = ["ops@example.com"]
  slack_webhook_url     = var.slack_webhook_url

  # Optional: Customize thresholds
  error_rate_threshold = 5 # requests per second
  latency_threshold = 5000 # ms
  cpu_threshold = 80 # %
  memory_threshold = 85 # %
  db_cpu_threshold = 80 # %
  db_connection_threshold = 80

  labels = {
    environment = "prod"
    managed_by  = "terraform"
  }
}
```

### Outputs

```hcl
# Notification channel IDs
output "notification_channels" {
  value = {
    email = module.monitoring.email_notification_channel_ids
    slack = module.monitoring.slack_notification_channel_id
  }
}

# Dashboard ID
output "dashboard_id" {
  value = module.monitoring.dashboard_id
}

# Alert policy IDs
output "alert_policies" {
  value = {
    high_error_rate = module.monitoring.high_error_rate_policy_id
    high_latency    = module.monitoring.high_latency_policy_id
    db_high_cpu     = module.monitoring.db_high_cpu_policy_id
  }
}
```

### Alert Policies

| Alert | Threshold | Duration | Action |
|-------|-----------|----------|--------|
| High Error Rate | 5 req/s | 5 minutes | Notification |
| High Latency | 5000ms P95 | 5 minutes | Notification |
| High CPU | 80% | 5 minutes | Notification |
| High Memory | 85% | 5 minutes | Notification |
| DB High CPU | 80% | 5 minutes | Notification |
| DB High Connections | 80 connections | 5 minutes | Notification |
| Application Errors | 10/min | 5 minutes | Notification |
| Purchase Execution Failed | > 0 `purchase_execution_failed` log lines | Immediate (5 min alignment) | Notification |
| Scheduled Task Failed | > 0 `scheduled_task_failed` log lines | Immediate (5 min alignment) | Notification |
| Service Unavailable | Health check fails | 3 minutes | Notification |

### Uptime Check

The module creates an uptime check that:

- Sends HTTPS GET requests to `/health` endpoint
- Runs every 60 seconds (10s timeout) from default Cloud Monitoring probe locations
- Expects HTTP 200 status and JSONPath `$.status` exact match `"healthy"`
- Alerts (`service_unavailable`) after 180 seconds (3 minutes) of failing checks

---

## Azure Application Insights Module

**Path:** `terraform/modules/monitoring/azure/`

### Features

- **Application Insights** - Full-stack application monitoring
- **Log Analytics Workspace** - Centralized log aggregation
- **Action Groups** - Email and Slack notification delivery
- **Metric Alerts** - Automated alerts for:
  - High error rate
  - High response time
  - Container App CPU/memory
  - Database performance issues
- **Query Alerts** - Log-based alerts for application errors
- **Availability Tests** - Multi-region health checks
- **Workbook** - Interactive dashboard with custom visualizations

### Usage

```hcl
module "monitoring" {
  source = "../../modules/monitoring/azure"

  app_name            = "cudly-prod"
  environment         = "prod"
  location            = "eastus"
  resource_group_name = azurerm_resource_group.main.name

  # Resource IDs (see terraform/environments/azure/monitoring.tf)
  container_app_id = one(module.compute_container_apps[*].container_app_id)
  db_server_id     = module.database.server_id

  # Workspace holding the Container Apps console logs; the failure alerts query it
  app_log_analytics_workspace_id = module.networking.log_analytics_workspace_id

  # Application URL for availability tests
  app_url = one(module.compute_container_apps[*].container_app_url)

  # Alert destinations
  alert_email_addresses = ["ops@example.com"]
  slack_webhook_url     = var.slack_webhook_url

  # Optional: Log retention
  log_retention_days = 30

  # Optional: Customize thresholds
  error_rate_threshold = 10
  latency_threshold = 5000 # ms
  cpu_threshold = 0.8 # cores
  memory_threshold = 400 # MB
  db_cpu_threshold = 80 # %
  db_connection_threshold = 80

  tags = {
    Environment = "prod"
    ManagedBy   = "terraform"
  }
}
```

### Outputs

```hcl
# Application Insights details
output "app_insights" {
  value = {
    id                 = module.monitoring.application_insights_id
    name               = module.monitoring.application_insights_name
    connection_string  = module.monitoring.application_insights_connection_string
  }
  sensitive = true
}

# Action group IDs
output "action_groups" {
  value = {
    email = module.monitoring.email_action_group_id
    slack = module.monitoring.slack_action_group_id
  }
}

# Alert IDs
output "alerts" {
  value = {
    high_error_rate    = module.monitoring.high_error_rate_alert_id
    high_response_time = module.monitoring.high_response_time_alert_id
    db_high_cpu        = module.monitoring.db_high_cpu_alert_id
  }
}
```

### Metric Alerts

| Alert | Threshold | Window | Frequency | Severity |
|-------|-----------|--------|-----------|----------|
| High Error Rate | 10 exceptions | 5 min | 5 min | 2 (Warning) |
| High Response Time | 5000ms avg | 5 min | 5 min | 2 (Warning) |
| High CPU | 0.8 cores | 5 min | 5 min | 2 (Warning) |
| High Memory | 400 MB | 5 min | 5 min | 2 (Warning) |
| DB High CPU | 80% | 5 min | 5 min | 2 (Warning) |
| DB High Memory | 85% | 5 min | 5 min | 2 (Warning) |
| DB High Connections | 80 connections | 5 min | 5 min | 2 (Warning) |
| Application Errors | 20 errors | 5 min | 5 min | 2 (Warning) |
| Purchase Execution Failed | > 0 `purchase_execution_failed` lines in `ContainerAppConsoleLogs_CL` | 5 min | 5 min | 1 (Error) |
| Scheduled Task Failed | > 0 `scheduled_task_failed` lines in `ContainerAppConsoleLogs_CL` | 5 min | 5 min | 1 (Error) |
| Service Unavailable | 2 location failures | 5 min | 1 min | 1 (Error) |

### Availability Test

The module creates an availability test that:

- Sends HTTPS GET requests to `/health` endpoint
- Checks from 3 Azure regions: Texas, Illinois, California
- Runs every 5 minutes
- Expects HTTP 200 status
- Expects response body to contain "healthy"
- Alerts if 2 or more locations fail

### Workbook Dashboard

The workbook includes:

- **Request Rate and Failures** - Total requests and failed requests over time
- **Response Time** - P50/P95/P99 latency trends
- **Database Performance** - CPU, memory, active connections
- **Error Trend** - Error count by severity level over time

---

## Common Configuration Patterns

### Basic Configuration (All Clouds)

**Minimal:**

```hcl
module "monitoring" {
  source = "../../modules/monitoring/{aws|gcp|azure}"

  # Cloud-specific naming
  stack_name         = "cudly-prod"  # AWS
  service_name       = "cudly-prod"  # GCP
  app_name           = "cudly-prod"  # Azure

  environment = "prod"

  # Alert destinations (required)
  alert_email_addresses = ["ops@example.com"]
}
```

**Recommended:**

```hcl
module "monitoring" {
  source = "../../modules/monitoring/{aws|gcp|azure}"

  # ... basic config ...

  # Email and Slack notifications
  alert_email_addresses = [
    "ops@example.com",
    "oncall@example.com"
  ]
  slack_webhook_url = var.slack_webhook_url

  # Customize key thresholds
  error_rate_threshold = 10
  latency_threshold = 3000 # Lower for production
  db_cpu_threshold = 70    # Lower for production

  # Tags/labels
  tags = {
    Environment = "prod"
    Team        = "platform"
    ManagedBy   = "terraform"
  }
}
```

### Multi-Environment Setup

The AWS environment uses a single root (`terraform/environments/aws/monitoring.tf`) controlled by per-profile variables and secrets:

```hcl
# In your environment tfvars (for example terraform/profiles/aws/prod.tfvars)
enable_monitoring           = true
enable_ladder_failure_alarm = false # enable once ladder schedules are active
```

Pass comma-separated recipients through the `ALERT_EMAILS` secret (wired to `var.alert_emails`). Monitoring is off by default (`enable_monitoring = false`) because enabling it requires the SNS, CloudWatch dashboard, and Logs permissions provisioned by `terraform/environments/aws/ci-cd-permissions/`.

---

## Application Telemetry Contract

CUDly does **not** bundle the AWS X-Ray SDK, `cloudwatch.PutMetricData`, `cloud.google.com/go/logging`, or the Azure Application Insights Go SDK. Instead, the server writes plain-text logs to stdout/stderr and exposes `/health` for uptime checks:

- **Error logs:** lines containing `[ERROR]` drive the AWS `ErrorCount` metric filter.
- **Failure markers (all three clouds):** the Go server emits stable marker tokens checked by `terraform/modules/monitoring/log_marker_contract_test.go`:
  - `purchase_execution_failed` (`internal/purchase/failure_notify.go`)
  - `scheduled_task_failed` (`internal/server/scheduled_tasks.go`)
- **Health checks:** `/health` returns HTTP 200 with JSON `{"status":"healthy", ...}` when stores are healthy and `"degraded"` otherwise.
- **Unemitted legacy widgets/metrics:** the CloudWatch/GCP dashboard widgets for `RecommendationsFetched`, `PurchasesExecuted`, and `SavingsGenerated`, the AWS `aws_xray_sampling_rule`, and the Azure Application Insights `traces`/`exceptions` queries are provisioned in Terraform as placeholders, but the current Go binary does not emit those structured fields or SDK telemetry. On Azure, the failure-marker alerts query `ContainerAppConsoleLogs_CL` in `app_log_analytics_workspace_id` directly.

---

## Troubleshooting

### AWS CloudWatch

**Alarms not triggering:**

- Check CloudWatch Logs for Lambda/Fargate errors
- Verify SNS topic subscriptions are confirmed (check email)
- Test SNS topic: `aws sns publish --topic-arn <arn> --message "Test"`

**Missing metrics:**

- Verify log metric filter patterns match log format
- Check CloudWatch Logs Insights: Run test queries
- Ensure application is logging in expected format

**X-Ray not showing traces:**

- `enable_xray = true` only provisions an `aws_xray_sampling_rule`. Capturing traces additionally requires instrumenting the Go service with an X-Ray/OTel exporter and enabling active tracing on the Lambda function.

### GCP Cloud Monitoring

**Alert policies not firing:**

- Check notification channel verification (email confirmation)
- Test notification: `gcloud alpha monitoring policies test <policy-name>`
- Verify metric exists: Use Metrics Explorer in console

**Log-based metrics not working:**

- Verify the log filter matches Cloud Run plain-text stderr/stdout logs (`textPayload`, `severity >= ERROR`, or the `purchase_execution_failed` / `scheduled_task_failed` marker tokens)
- Check Logs Explorer with the same filter

**Uptime check failing:**

- Verify service URL is publicly accessible
- Check `/health` endpoint returns 200 with "healthy"
- Review uptime check configuration in console

### Azure Application Insights

**No telemetry data in Application Insights:**

- The current Go server does not emit Application Insights SDK telemetry; Container Apps console logs go to `ContainerAppConsoleLogs_CL` in `app_log_analytics_workspace_id`, which backs the `purchase-failed` and `scheduled-task-failed` alerts.
- Platform metrics (Container App CPU/memory, PostgreSQL CPU/memory/connections) and availability tests work without SDK instrumentation.

**Alerts not sending notifications:**

- Check action group email addresses are verified
- Test action group: Use "Test" button in Azure portal
- Verify alert rule is enabled
- Check alert rule query returns data

**Availability test failing:**

- Verify app URL is publicly accessible
- Check app returns 200 status for `/health`
- Ensure response body contains "healthy"
- Review test results in Azure portal

---

## Cost Optimization

### AWS CloudWatch Costs

| Resource | Estimated Cost (per month) |
|----------|---------------------------|
| CloudWatch Logs (5 GB ingestion) | $2.50 |
| CloudWatch Logs (5 GB storage) | $0.25 |
| CloudWatch Alarms (~8-9 alarms) | ~$0.90 |
| CloudWatch Dashboard | $3.00 |
| SNS (1000 notifications) | $0.50 |
| **Total (default config)** | **~$7.15** |

**Cost savings tips:**

- Use log metric filters instead of custom metrics where possible
- Reduce X-Ray sampling rate in non-production environments
- Set appropriate log retention (default: 7 days for Lambda)
- Delete unused dashboards and alarms

### GCP Cloud Monitoring Costs

| Resource | Estimated Cost (per month) |
|----------|---------------------------|
| Cloud Logging (5 GB ingestion) | $2.50 |
| Cloud Logging (5 GB storage, >30 days) | Free (first 50 GB) |
| Cloud Monitoring (50 metrics) | Free (first 150 metrics) |
| Alert Policies | Free |
| Uptime Checks (1 check) | Free (first 1M checks) |
| **Total** | **~$2.50** |

**Cost savings tips:**

- Use log sinks to export logs to cheaper storage (GCS)
- Set log retention to 30 days or less
- Use log exclusion filters to drop noisy logs
- Leverage free tier (first 50 GB logs, 150 metrics)

### Azure Application Insights Costs

| Resource | Estimated Cost (per month) |
|----------|---------------------------|
| Application Insights (5 GB ingestion) | $11.50 |
| Log Analytics (5 GB storage) | $12.50 |
| Availability Tests (1 test, 3 locations) | $3.00 |
| Action Groups | Free |
| **Total** | **~$27.00** |

**Cost savings tips:**

- Use sampling to reduce telemetry volume
- Set appropriate data retention (default: 90 days)
- Use adaptive sampling in Application Insights SDK
- Delete unused availability tests in non-production

---

## Best Practices

### Alerting Philosophy

1. **Alert on symptoms, not causes**
   - Bad: "Database CPU > 80%"
   - Good: "Error rate > threshold AND response time > threshold"

2. **Make alerts actionable**
   - Include runbook links in alert descriptions
   - Provide context (recent deployments, related metrics)
   - Use severity levels appropriately

3. **Avoid alert fatigue**
   - Set appropriate thresholds (start conservative, tune over time)
   - Use evaluation periods to filter transient issues
   - Auto-close alarms when conditions return to normal

4. **Test alerts regularly**
   - Trigger test alerts monthly
   - Verify notification delivery
   - Practice incident response procedures

### Dashboard Design

1. **Top-level metrics first**
   - Request rate, error rate, latency (RED metrics)
   - CPU, memory, disk (USE metrics)

2. **Business metrics visible**
   - Purchases executed
   - Savings generated
   - Recommendations fetched

3. **Time ranges**
   - Default: Last hour
   - Quick links: Last 5 min, last day, last week

4. **Correlate metrics**
   - Show related metrics together (CPU + memory, requests + errors)
   - Use consistent time ranges across widgets

### Log Management

1. **Use structured logging**
   - JSON format for easy parsing
   - Include request ID for tracing
   - Add context (account ID, user ID, etc.)

2. **Set appropriate retention**
   - Production: 30-90 days
   - Development: 7-14 days
   - Compliance: As required by regulations

3. **Use log levels correctly**
   - ERROR: Requires immediate attention
   - WARN: Potential issues
   - INFO: Significant business events
   - DEBUG: Detailed diagnostic information (disable in production)

---

## Next Steps

1. **Deploy monitoring modules** for your environment
2. **Configure notification channels** (verify email, test Slack)
3. **Review and tune thresholds** based on baseline metrics
4. **Set up runbooks** for common alerts
5. **Test alert delivery** monthly
6. **Review dashboards** weekly with team
7. **Analyze trends** to prevent issues before they occur

For more information, see:

- [AWS CloudWatch Documentation](https://docs.aws.amazon.com/cloudwatch/)
- [GCP Cloud Monitoring Documentation](https://cloud.google.com/monitoring/docs)
- [Azure Application Insights Documentation](https://docs.microsoft.com/en-us/azure/azure-monitor/app/app-insights-overview)

package api

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// Page sizes for GET /api/registrations. The caps below count characters but
// the response counts JSON bytes: a "<" is escaped to six bytes, so a row with
// every field at its cap, plus a rejection reason, is about 55 KB (checked by
// TestRegistrationsPage_WorstCaseStaysUnderLambdaLimit). 50 such rows are
// about 2.7 MB, leaving room for the escaping Lambda adds to the body under its
// 6 MiB response limit; 500 rows would be tens of MiB.
const (
	defaultRegistrationsPageSize = 50
	maxRegistrationsPageSize     = 50
)

// registrationField is one free-text field of the public POST /api/register
// body with its maximum character count. Most limits match the column widths
// in migration 000017, so an over-long value is a 400 here instead of a 500
// from the INSERT.
type registrationField struct {
	name  string
	value string
	limit int
}

func registrationFieldLimits(req *RegistrationRequest) []registrationField {
	return []registrationField{
		{"external_id", req.ExternalID, 255},
		{"contact_email", req.ContactEmail, 255},
		{"description", req.Description, config.MaxRegistrationDescriptionLen},
		{"source_provider", req.SourceProvider, 32},
		{"aws_role_arn", req.AWSRoleARN, 2048},
		{"aws_auth_mode", req.AWSAuthMode, 64},
		{"aws_external_id", req.AWSExternalID, 255},
		{"azure_subscription_id", req.AzureSubscriptionID, 255},
		{"azure_tenant_id", req.AzureTenantID, 255},
		{"azure_client_id", req.AzureClientID, 255},
		{"azure_auth_mode", req.AzureAuthMode, 64},
		{"gcp_project_id", req.GCPProjectID, 255},
		{"gcp_client_email", req.GCPClientEmail, 255},
		{"gcp_auth_mode", req.GCPAuthMode, 64},
		{"gcp_wif_audience", req.GCPWIFAudience, 512},
	}
}

// validateRegistrationFieldLengths returns a 400 naming the first field longer
// than its limit.
func validateRegistrationFieldLengths(req *RegistrationRequest) error {
	for _, f := range registrationFieldLimits(req) {
		if strings.ContainsRune(f.value, 0) {
			return NewClientError(400, f.name+" must not contain control characters such as NUL")
		}
		if utf8.RuneCountInString(f.value) > f.limit {
			return NewClientError(400, fmt.Sprintf("%s must be at most %d characters", f.name, f.limit))
		}
	}
	return nil
}

// parseRegistrationsPage reads the optional limit and offset query
// parameters. Out-of-range values are rejected rather than clamped.
func parseRegistrationsPage(params map[string]string) (limit, offset int, err error) {
	limit = defaultRegistrationsPageSize
	if raw, ok := params["limit"]; ok {
		n, convErr := strconv.Atoi(raw)
		if convErr != nil || n < 1 || n > maxRegistrationsPageSize {
			return 0, 0, NewClientError(400, fmt.Sprintf("invalid limit: must be an integer between 1 and %d", maxRegistrationsPageSize))
		}
		limit = n
	}
	if raw, ok := params["offset"]; ok {
		n, convErr := strconv.Atoi(raw)
		if convErr != nil || n < 0 {
			return 0, 0, NewClientError(400, "invalid offset: must be a non-negative integer")
		}
		offset = n
	}
	return limit, offset, nil
}

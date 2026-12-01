package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

func validRegistrationRequest() RegistrationRequest {
	return RegistrationRequest{
		Provider:     "aws",
		ExternalID:   "123456789012",
		AccountName:  "Prod",
		ContactEmail: "owner@example.com",
	}
}

func TestValidateRegistrationRequest_FieldLengthCaps(t *testing.T) {
	t.Parallel()
	setters := map[string]func(*RegistrationRequest, string){
		"external_id":           func(r *RegistrationRequest, v string) { r.ExternalID = v },
		"description":           func(r *RegistrationRequest, v string) { r.Description = v },
		"source_provider":       func(r *RegistrationRequest, v string) { r.SourceProvider = v },
		"aws_role_arn":          func(r *RegistrationRequest, v string) { r.AWSRoleARN = v },
		"aws_auth_mode":         func(r *RegistrationRequest, v string) { r.AWSAuthMode = v },
		"aws_external_id":       func(r *RegistrationRequest, v string) { r.AWSExternalID = v },
		"azure_subscription_id": func(r *RegistrationRequest, v string) { r.AzureSubscriptionID = v },
		"azure_tenant_id":       func(r *RegistrationRequest, v string) { r.AzureTenantID = v },
		"azure_client_id":       func(r *RegistrationRequest, v string) { r.AzureClientID = v },
		"azure_auth_mode":       func(r *RegistrationRequest, v string) { r.AzureAuthMode = v },
		"gcp_project_id":        func(r *RegistrationRequest, v string) { r.GCPProjectID = v },
		"gcp_client_email":      func(r *RegistrationRequest, v string) { r.GCPClientEmail = v },
		"gcp_auth_mode":         func(r *RegistrationRequest, v string) { r.GCPAuthMode = v },
		"gcp_wif_audience":      func(r *RegistrationRequest, v string) { r.GCPWIFAudience = v },
	}
	// Literal expected limits, independent of the table under test.
	limits := map[string]int{
		"external_id": 255, "description": 2000, "source_provider": 32,
		"aws_role_arn": 2048, "aws_auth_mode": 64, "aws_external_id": 255,
		"azure_subscription_id": 255, "azure_tenant_id": 255, "azure_client_id": 255,
		"azure_auth_mode": 64, "gcp_project_id": 255, "gcp_client_email": 255,
		"gcp_auth_mode": 64, "gcp_wif_audience": 512,
	}
	require.Len(t, setters, len(limits))
	// contact_email must stay a valid address, so it is exercised below.
	require.Len(t, registrationFieldLimits(&RegistrationRequest{}), len(limits)+1, "every capped field needs a case")
	assert.Equal(t, 2000, config.MaxRegistrationDescriptionLen)
	assert.Equal(t, 50, defaultRegistrationsPageSize)
	assert.Equal(t, 50, maxRegistrationsPageSize)

	for name, set := range setters {
		limit := limits[name]
		t.Run(name+" over limit is a 400 naming the field", func(t *testing.T) {
			req := validRegistrationRequest()
			set(&req, strings.Repeat("a", limit+1))
			err := validateRegistrationRequest(&req)
			ce, ok := IsClientError(err)
			require.True(t, ok, "got %v", err)
			assert.Equal(t, 400, ce.code)
			assert.Contains(t, ce.message, name)
			assert.Contains(t, ce.message, "at most")
		})
		t.Run(name+" with NUL is a 400", func(t *testing.T) {
			req := validRegistrationRequest()
			set(&req, "a\x00b")
			ce, ok := IsClientError(validateRegistrationFieldLengths(&req))
			require.True(t, ok)
			assert.Equal(t, 400, ce.code)
			assert.Contains(t, ce.message, name)
		})
		t.Run(name+" at limit passes the length check", func(t *testing.T) {
			req := validRegistrationRequest()
			set(&req, strings.Repeat("a", limit))
			assert.NoError(t, validateRegistrationFieldLengths(&req))
		})
	}

	t.Run("contact_email over limit", func(t *testing.T) {
		req := validRegistrationRequest()
		req.ContactEmail = strings.Repeat("a", 250) + "@example.com"
		ce, ok := IsClientError(validateRegistrationRequest(&req))
		require.True(t, ok)
		assert.Equal(t, 400, ce.code)
		assert.Contains(t, ce.message, "contact_email")
	})
	t.Run("limits count characters, not bytes", func(t *testing.T) {
		req := validRegistrationRequest()
		req.Description = strings.Repeat("é", config.MaxRegistrationDescriptionLen)
		assert.NoError(t, validateRegistrationFieldLengths(&req))
	})
}

func TestSubmitRegistration_OversizeDescriptionRejectedBeforeStore(t *testing.T) {
	t.Parallel()
	store := new(MockConfigStore)
	h := &Handler{config: store}
	body, err := json.Marshal(map[string]string{
		"provider": "aws", "external_id": "123456789012", "account_name": "Prod",
		"contact_email": "owner@example.com", "description": strings.Repeat("x", 1<<20-1024),
	})
	require.NoError(t, err)

	_, err = h.submitRegistration(context.Background(), &events.LambdaFunctionURLRequest{Body: string(body)})

	ce, ok := IsClientError(err)
	require.True(t, ok, "got %v", err)
	assert.Equal(t, 400, ce.code)
	store.AssertNotCalled(t, "CreateAccountRegistration", mock.Anything, mock.Anything)
}

func TestParseRegistrationsPage(t *testing.T) {
	t.Parallel()
	limit, offset, err := parseRegistrationsPage(nil)
	require.NoError(t, err)
	assert.Equal(t, defaultRegistrationsPageSize, limit)
	assert.Zero(t, offset)

	limit, offset, err = parseRegistrationsPage(map[string]string{"limit": "50", "offset": "1000"})
	require.NoError(t, err)
	assert.Equal(t, 50, limit)
	assert.Equal(t, 1000, offset)

	for _, params := range []map[string]string{
		{"limit": "0"}, {"limit": "51"}, {"limit": "abc"}, {"limit": ""},
		{"offset": "-1"}, {"offset": "x"},
	} {
		_, _, err := parseRegistrationsPage(params)
		ce, ok := IsClientError(err)
		require.True(t, ok, "%v", params)
		assert.Equal(t, 400, ce.code, "%v", params)
	}
}

func TestListRegistrations_PassesPageToStore(t *testing.T) {
	t.Parallel()
	store := new(MockConfigStore)
	h := &Handler{config: store}
	t.Cleanup(func() { store.AssertExpectations(t) })
	store.On("ListAccountRegistrations", mock.Anything, mock.MatchedBy(func(f config.AccountRegistrationFilter) bool {
		return f.Limit == 2 && f.Offset == 4
	})).Return([]config.AccountRegistration{{ID: "a"}}, nil).Once()
	store.On("ListAccountRegistrations", mock.Anything, mock.MatchedBy(func(f config.AccountRegistrationFilter) bool {
		return f.Limit == defaultRegistrationsPageSize && f.Offset == 0
	})).Return([]config.AccountRegistration(nil), nil).Once()
	ctx := context.Background()

	got, err := h.listRegistrations(ctx, &events.LambdaFunctionURLRequest{
		QueryStringParameters: map[string]string{"limit": "2", "offset": "4"}})
	require.NoError(t, err)
	assert.Len(t, got, 1)

	got, err = h.listRegistrations(ctx, &events.LambdaFunctionURLRequest{})
	require.NoError(t, err)
	assert.Empty(t, got)

	_, err = h.listRegistrations(ctx, &events.LambdaFunctionURLRequest{
		QueryStringParameters: map[string]string{"limit": "51"}})
	ce, ok := IsClientError(err)
	require.True(t, ok)
	assert.Equal(t, 400, ce.code)
}

// TestRegistrationsPage_WorstCaseStaysUnderLambdaLimit builds the largest row
// the submit and reject caps allow, using "<" (six bytes once JSON-escaped),
// and checks one maximum page marshals well under the 6 MiB Lambda limit.
func TestRegistrationsPage_WorstCaseStaysUnderLambdaLimit(t *testing.T) {
	t.Parallel()
	fill := map[string]string{}
	for _, f := range registrationFieldLimits(&RegistrationRequest{}) {
		fill[f.name] = strings.Repeat("<", f.limit)
	}
	req := RegistrationRequest{
		Provider: "aws", AccountName: strings.Repeat("<", maxAccountNameLen),
		ExternalID: fill["external_id"], ContactEmail: fill["contact_email"], Description: fill["description"],
		SourceProvider: fill["source_provider"], AWSRoleARN: fill["aws_role_arn"], AWSAuthMode: fill["aws_auth_mode"],
		AWSExternalID: fill["aws_external_id"], AzureSubscriptionID: fill["azure_subscription_id"],
		AzureTenantID: fill["azure_tenant_id"], AzureClientID: fill["azure_client_id"],
		AzureAuthMode: fill["azure_auth_mode"], GCPProjectID: fill["gcp_project_id"],
		GCPClientEmail: fill["gcp_client_email"], GCPAuthMode: fill["gcp_auth_mode"],
		GCPWIFAudience: fill["gcp_wif_audience"],
	}
	reg := registrationFromRequest(req, "tok")
	reg.RejectionReason = strings.Repeat("<", config.MaxRegistrationDescriptionLen)
	row, err := json.Marshal(reg)
	require.NoError(t, err)

	page := len(row) * maxRegistrationsPageSize
	assert.Less(t, page, 5<<20, "row is %d bytes", len(row))
	assert.Greater(t, len(row), 50_000, "fixture must really be near worst case")
}

func TestRejectRegistration_OverlongReasonIs400(t *testing.T) {
	t.Parallel()
	store := new(MockConfigStore)
	h := &Handler{config: store}
	id := "22222222-2222-2222-2222-222222222222"
	store.On("GetAccountRegistration", mock.Anything, id).Return(&config.AccountRegistration{ID: id, Status: "pending"}, nil)
	body, err := json.Marshal(RejectRequest{Reason: strings.Repeat("r", 2001)})
	require.NoError(t, err)

	_, err = h.rejectRegistration(context.Background(), &events.LambdaFunctionURLRequest{Body: string(body)}, id)

	ce, ok := IsClientError(err)
	require.True(t, ok, "got %v", err)
	assert.Equal(t, 400, ce.code)
	assert.Contains(t, ce.message, "reason")
	store.AssertNotCalled(t, "UpdateAccountRegistration", mock.Anything, mock.Anything)
}

func TestRejectRegistration_ReasonAtLimitIsAccepted(t *testing.T) {
	t.Parallel()
	store := new(MockConfigStore)
	h := &Handler{config: store}
	id := "22222222-2222-2222-2222-222222222222"
	store.On("GetAccountRegistration", mock.Anything, id).Return(&config.AccountRegistration{ID: id, Status: "pending"}, nil)
	// A conflict from the transition proves the reason passed the length check.
	store.On("TransitionRegistrationStatus", mock.Anything, mock.Anything, "pending", mock.Anything).
		Return(config.ErrRegistrationConflict)
	body, err := json.Marshal(RejectRequest{Reason: strings.Repeat("r", 2000)})
	require.NoError(t, err)

	_, err = h.rejectRegistration(context.Background(), &events.LambdaFunctionURLRequest{Body: string(body)}, id)

	ce, ok := IsClientError(err)
	require.True(t, ok, "got %v", err)
	assert.Equal(t, 409, ce.code)
	store.AssertCalled(t, "TransitionRegistrationStatus", mock.Anything, mock.Anything, "pending", mock.Anything)
}

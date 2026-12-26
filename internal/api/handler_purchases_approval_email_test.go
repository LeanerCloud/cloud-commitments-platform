package api

import (
	"context"
	"errors"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newApprovalEmailHandler(t *testing.T, contacts map[string]string, errs map[string]error, sessionEmail string) (*Handler, *MockConfigStore) {
	t.Helper()
	ctx := context.Background()
	mockConfig := new(MockConfigStore)
	mockConfig.GetCloudAccountFn = func(_ context.Context, id string) (*config.CloudAccount, error) {
		if err := errs[id]; err != nil {
			return nil, err
		}
		email, ok := contacts[id]
		if !ok {
			return nil, nil
		}
		return &config.CloudAccount{ID: id, ContactEmail: email}, nil
	}
	mockAuth := new(MockAuthService)
	mockAuth.On("ValidateSession", ctx, "sess-tok").Return(&Session{Email: sessionEmail}, nil)
	return &Handler{config: mockConfig, auth: mockAuth}, mockConfig
}

func TestAuthorizeApprovalAction_MultiAccountEnforcement(t *testing.T) {
	req := &events.LambdaFunctionURLRequest{Headers: map[string]string{"authorization": "Bearer sess-tok"}}
	ctx := context.Background()

	t.Run("multi_account_different_contacts_rejects_partial_owner", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-1": "alice@example.com",
			"acct-2": "bob@example.com",
		}, nil, "alice@example.com")
		exec := &config.PurchaseExecution{
			Recommendations: []config.RecommendationRecord{
				{ID: "r1", CloudAccountID: strPtr("acct-1")},
				{ID: "r2", CloudAccountID: strPtr("acct-2")},
			},
		}
		_, err := h.authorizeApprovalAction(ctx, req, exec)
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 403, ce.code)
		assert.Contains(t, ce.Error(), "not the authorized approver")
	})

	t.Run("mixed_account_missing_contact_fails_closed", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-1": "alice@example.com",
			"acct-2": "   ",
		}, nil, "alice@example.com")
		exec := &config.PurchaseExecution{
			Recommendations: []config.RecommendationRecord{
				{ID: "r1", CloudAccountID: strPtr("acct-1")},
				{ID: "r2", CloudAccountID: strPtr("acct-2")},
			},
		}
		_, err := h.authorizeApprovalAction(ctx, req, exec)
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 403, ce.code)
		assert.Contains(t, ce.Error(), "no per-account contact email configured")
	})

	t.Run("multi_account_same_contact_case_insensitive_succeeds", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-1": " Alice@Example.COM ",
			"acct-2": "alice@example.com",
		}, nil, "ALICE@example.com")
		exec := &config.PurchaseExecution{
			Recommendations: []config.RecommendationRecord{
				{ID: "r1", CloudAccountID: strPtr("acct-1")},
				{ID: "r2", CloudAccountID: strPtr("acct-2")},
			},
		}
		actor, err := h.authorizeApprovalAction(ctx, req, exec)
		require.NoError(t, err)
		assert.Equal(t, "ALICE@example.com", actor)
	})

	t.Run("multi_account_lookup_error_returns_generic_500", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-1": "alice@example.com",
		}, map[string]error{
			"acct-2": errors.New("pq: secret db details"),
		}, "alice@example.com")
		exec := &config.PurchaseExecution{
			Recommendations: []config.RecommendationRecord{
				{ID: "r1", CloudAccountID: strPtr("acct-1")},
				{ID: "r2", CloudAccountID: strPtr("acct-2")},
			},
		}
		_, err := h.authorizeApprovalAction(ctx, req, exec)
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 500, ce.code)
		assert.Equal(t, "failed to resolve contact emails", ce.Error())
		assert.NotContains(t, err.Error(), "acct-2")
		assert.NotContains(t, err.Error(), "secret db details")
	})

	t.Run("nil_rec_account_id_without_exec_fallback_fails_closed", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-1": "alice@example.com",
		}, nil, "alice@example.com")
		exec := &config.PurchaseExecution{
			Recommendations: []config.RecommendationRecord{
				{ID: "r1", CloudAccountID: strPtr("acct-1")},
				{ID: "r2", CloudAccountID: nil},
			},
		}
		_, err := h.authorizeApprovalAction(ctx, req, exec)
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 403, ce.code)
		assert.Contains(t, ce.Error(), "no per-account contact email configured")
	})

	t.Run("empty_recs_with_exec_fallback_checks_exec_account", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-exec": "alice@example.com",
		}, nil, "alice@example.com")
		exec := &config.PurchaseExecution{
			CloudAccountID: strPtr("acct-exec"),
		}
		actor, err := h.authorizeApprovalAction(ctx, req, exec)
		require.NoError(t, err)
		assert.Equal(t, "alice@example.com", actor)
	})

	t.Run("exec_account_mismatching_rec_account_must_also_match", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-rec":  "alice@example.com",
			"acct-exec": "bob@example.com",
		}, nil, "alice@example.com")
		exec := &config.PurchaseExecution{
			CloudAccountID: strPtr("acct-exec"),
			Recommendations: []config.RecommendationRecord{
				{ID: "r1", CloudAccountID: strPtr("acct-rec")},
			},
		}
		_, err := h.authorizeApprovalAction(ctx, req, exec)
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 403, ce.code)
		assert.Contains(t, ce.Error(), "not the authorized approver")
	})

	t.Run("whitespace_rec_and_exec_ids_fail_closed", func(t *testing.T) {
		h, _ := newApprovalEmailHandler(t, map[string]string{
			"acct-1": "alice@example.com",
		}, nil, "alice@example.com")
		for _, exec := range []*config.PurchaseExecution{
			{CloudAccountID: strPtr("   "), Recommendations: []config.RecommendationRecord{{ID: "r1", CloudAccountID: strPtr("  ")}}},
			{},
			{CloudAccountID: strPtr("   ")},
		} {
			_, err := h.authorizeApprovalAction(ctx, req, exec)
			require.Error(t, err)
			ce, ok := IsClientError(err)
			require.True(t, ok)
			assert.Equal(t, 403, ce.code)
			assert.Contains(t, ce.Error(), "no per-account contact email configured")
		}
	})

	t.Run("unauthenticated_returns_401", func(t *testing.T) {
		h := &Handler{config: new(MockConfigStore), auth: new(MockAuthService)}
		_, err := h.authorizeApprovalAction(ctx, &events.LambdaFunctionURLRequest{}, &config.PurchaseExecution{})
		require.Error(t, err)
		ce, ok := IsClientError(err)
		require.True(t, ok)
		assert.Equal(t, 401, ce.code)
	})
}

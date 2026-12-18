package api

import (
	"context"
	"math"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// The $10M sanity cap must apply to the whole commitment (upfront plus the
// recurring cost over the term), not upfront alone: a no-upfront reservation has
// zero upfront cost, so a count typo scaled its recurring cost past any bound.
func TestExecutePurchase_SanityCapCoversRecurringCost(t *testing.T) {
	t.Parallel()
	monthly := func(v float64) *float64 { return &v }
	cases := []struct {
		name       string
		currency   string
		storedMo   float64
		storedUp   float64
		wantRefuse bool
	}{
		{"count 3000 on a 3000-count no-upfront rec exceeds the cap", "USD", 300_000, 0, true},
		{"just under the cap passes", "USD", 250_000, 0, false},
		{"upfront plus recurring crossing the cap is refused", "USD", 250_000, 1_200_000, true},
		{"exactly the cap passes", "USD", 250_000, 1_000_000, false},
		{"one cent over the cap is refused", "USD", 250_000, 1_000_000.01, true},
		{"an unset currency counts in full and is refused", "", 300_000, 0, true},
		{"a non-USD recurring leg keeps the upfront leg only", "JPY", 300_000, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			mockStore := new(MockConfigStore)
			mockAuth := new(MockAuthService)
			mockAuth.On("ValidateSession", ctx, "admin-token").Return(&Session{UserID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", Email: "admin@example.com"}, nil)
			mockAuth.grantAdminPurchaser()
			mockStore.On("SavePurchaseExecution", ctx, mock.AnythingOfType("*config.PurchaseExecution")).Return(nil).Maybe()
			mockStore.On("GetGlobalConfig", ctx).Return(&config.GlobalConfig{}, nil).Maybe()
			mockStore.On("GetPendingExecutions", ctx).Return([]config.PurchaseExecution{}, nil).Maybe()
			expectStoredRecs(mockStore, config.RecommendationRecord{
				Provider: "aws", Service: "ec2", ResourceType: "m5.large", Count: 3000, Term: 3,
				Payment: "no-upfront", CommitmentCurrency: tc.currency, UpfrontCost: tc.storedUp, MonthlyCost: monthly(tc.storedMo), Savings: 20_000,
			})

			h := &Handler{config: mockStore, auth: mockAuth}
			_, err := h.executePurchase(ctx, &events.LambdaFunctionURLRequest{
				Headers: map[string]string{"Authorization": "Bearer admin-token"},
				Body:    `{"recommendations": [{"id": "", "provider": "aws", "service": "ec2", "resource_type": "m5.large", "term": 3, "payment": "no-upfront", "count": 3000}]}`,
			})
			if !tc.wantRefuse {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			ce, ok := IsClientError(err)
			require.True(t, ok, "want a client error, got %v", err)
			assert.Equal(t, 400, ce.code)
			assert.Contains(t, err.Error(), "total commitment")
			assert.Contains(t, err.Error(), "10000000.00")
		})
	}
}

func TestValidateAndTotalRecommendations_RefusesNonFiniteTotal(t *testing.T) {
	t.Parallel()
	mo := math.NaN()
	_, _, err := validateAndTotalRecommendations([]config.RecommendationRecord{
		{Term: 1, CommitmentCurrency: "USD", MonthlyCost: &mo},
	})
	ce, ok := IsClientError(err)
	require.True(t, ok, "want a client error, got %v", err)
	assert.Equal(t, 400, ce.code)
}

// A persisted row above the cap cannot be retried; the retry handler must run
// the same cap, since a retry mints a successor from the stored amounts.
func TestRetryPurchase_SanityCapCoversRecurringCost(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		monthly float64
		refused bool
	}{
		{"persisted total above the cap is refused", 300_000, true},
		{"persisted total under the cap passes", 250_000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failed := unsentRow("aws", "ec2")
			failed.Recommendations[0].UpfrontCost = 0
			failed.Recommendations[0].Term = 3
			failed.Recommendations[0].CommitmentCurrency = "USD"
			failed.Recommendations[0].MonthlyCost = &tc.monthly
			handler, store := retryWithLinkMocks(t, failed)
			store.On("LinkUnsentRetryExecutionAtomic", mock.Anything, mock.Anything, failed.ExecutionID, mock.AnythingOfType("string")).Return(true, nil).Maybe()

			_, err := handler.retryPurchase(context.Background(), sessionRetryReq(), failed.ExecutionID)
			if !tc.refused {
				require.NoError(t, err)
				return
			}
			ce, ok := IsClientError(err)
			require.True(t, ok, "want a client error, got %v", err)
			assert.Equal(t, 400, ce.code)
			assert.Contains(t, err.Error(), "total commitment")
		})
	}
}

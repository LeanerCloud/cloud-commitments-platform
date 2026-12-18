package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

func netHandlerRecs() []config.RecommendationRecord {
	acct := "c0a80101-0000-4000-8000-000000000001"
	ri := 100.0
	sp := 300.0
	return []config.RecommendationRecord{
		{ID: "ri", Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large", CloudAccountID: &acct, Savings: 10, CoveredOnDemandCost: &ri},
		{ID: "sp", Provider: "aws", Service: "savings-plans-compute", CloudAccountID: &acct, Savings: 60, CoveredOnDemandCost: &sp,
			Details: json.RawMessage(`{"plan_type":"Compute"}`)},
	}
}

// The backend sets net_savings only when the request leaves the reservation
// pools whole: service, region and the savings floors drop reservations the
// plan overlaps, so they get filtered_scope instead of an over-netted figure.
func TestGetRecommendations_NetSavingsScope(t *testing.T) {
	tests := []struct {
		params     map[string]string
		wantReason string
		wantNet    float64
	}{
		{params: map[string]string{}, wantNet: 40},
		{params: map[string]string{"provider": "aws"}, wantNet: 40},
		{params: map[string]string{"account_ids": "c0a80101-0000-4000-8000-000000000001"}, wantNet: 40},
		{params: map[string]string{"service": "ec2"}, wantReason: netReasonFilteredScope},
		{params: map[string]string{"region": "us-east-1"}, wantReason: netReasonFilteredScope},
		{params: map[string]string{"min_savings_usd": "5"}, wantReason: netReasonFilteredScope},
		{params: map[string]string{"min_savings_pct": "5"}, wantReason: netReasonFilteredScope},
	}
	for _, tt := range tests {
		t.Run(paramsName(tt.params), func(t *testing.T) {
			sched := new(MockScheduler)
			sched.On("ListRecommendations", mock.Anything, mock.Anything).Return(netHandlerRecs(), nil)
			handler := &Handler{scheduler: sched, apiKey: "test-key"}
			req := &events.LambdaFunctionURLRequest{Headers: map[string]string{"x-api-key": "test-key"}}

			resp, err := handler.getRecommendations(context.Background(), req, tt.params)
			require.NoError(t, err)
			require.Len(t, resp.Recommendations, 2)

			ri, sp := resp.Recommendations[0], resp.Recommendations[1]
			assert.Nil(t, ri.NetSavings, "a reservation is never netted")
			assert.Empty(t, ri.NetSavingsReason)
			assert.Equal(t, tt.wantReason, sp.NetSavingsReason)
			assert.Equal(t, 60.0, sp.Savings, "gross savings is never rewritten")
			assert.Equal(t, 70.0, resp.Summary.TotalMonthlySavings, "the summary stays gross")
			if tt.wantReason == "" {
				require.NotNil(t, sp.NetSavings)
				assert.InDelta(t, tt.wantNet, *sp.NetSavings, 1e-9)
			} else {
				assert.Nil(t, sp.NetSavings)
			}
		})
	}
}

func paramsName(p map[string]string) string {
	for k, v := range p {
		return k + "=" + v
	}
	return "no filter"
}

// Nets are computed over the whole filtered set, so a page that holds only the
// plan rec still nets against the reservation on another page.
func TestSummarizeRecommendations_NetsOverAllNotThePage(t *testing.T) {
	all := netHandlerRecs()
	page := []config.RecommendationRecord{all[1]}

	resp := summarizeRecommendations(all, page, false)

	require.Len(t, resp.Recommendations, 1)
	require.NotNil(t, resp.Recommendations[0].NetSavings)
	assert.InDelta(t, 40.0, *resp.Recommendations[0].NetSavings, 1e-9)
}

func TestRecommendationNetSavingsIsNeverStored(t *testing.T) {
	net := 12.0
	rec := config.RecommendationRecord{ID: "x", NetSavings: &net, NetSavingsReason: "zero_covered"}
	raw, err := json.Marshal(rec)
	require.NoError(t, err)
	assert.Contains(t, string(raw), `"net_savings":12`)
	assert.Contains(t, string(raw), `"net_savings_reason":"zero_covered"`)
}

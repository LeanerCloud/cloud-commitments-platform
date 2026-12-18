package api

import (
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Invented numbers: 1 yr, upfront 1200, net savings 100 -> gross 200 -> 6 months.
func TestSummarizeRecommendations_AvgPaybackMonths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		recs []config.RecommendationRecord
		want float64
	}{
		{"aws all-upfront", []config.RecommendationRecord{
			{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200},
		}, 6},
		{"aws partial-upfront", []config.RecommendationRecord{
			{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 600},
		}, 600.0 / 150},
		{"no upfront has no payback", []config.RecommendationRecord{
			{Provider: "aws", Service: "ec2", Term: 1, Savings: 100},
		}, 0},
		{"mixed terms and a no-upfront row", []config.RecommendationRecord{
			{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200},
			{Provider: "aws", Service: "rds", Term: 3, Savings: 100, UpfrontCost: 3600},
			{Provider: "aws", Service: "ec2", Term: 1, Savings: 100},
		}, 4800.0 / 500},
		{"gross-savings provider keeps upfront / savings", []config.RecommendationRecord{
			{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 1200},
		}, 12},
		{"negative savings never pays back, reported as none", []config.RecommendationRecord{
			{Provider: "aws", Service: "ec2", Term: 1, Savings: -500, UpfrontCost: 1200},
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := summarizeRecommendations(tt.recs, tt.recs, false).Summary.AvgPaybackMonths
			assert.InDelta(t, tt.want, got, 1e-9)
		})
	}
}

// The SQL page path totals without rows, so the amortized upfront travels too.
func TestPageCollector_AvgPaybackMonthsFromPageTotals(t *testing.T) {
	t.Parallel()
	c := newRecommendationsPageCollector(recommendationsPage{limit: 10})
	require.NoError(t, c.setPage(&config.RecommendationPage{
		TotalCount: 1, TotalSavings: 100, TotalUpfront: 1200, TotalAmortizedUpfront: 100,
	}))
	resp, err := c.response(1 << 20)
	require.NoError(t, err)
	assert.InDelta(t, 6.0, resp.Summary.AvgPaybackMonths, 1e-9)
	assert.False(t, resp.Summary.PaybackUnverified)
}

func TestSummarizeRecommendations_PaybackBreakEvenAndUnverifiedLabel(t *testing.T) {
	t.Parallel()
	ri := summarizeRecommendations([]config.RecommendationRecord{
		{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200, BreakEvenMonths: new(5.5)},
	}, nil, false)
	assert.InDelta(t, 5.5, ri.Summary.AvgPaybackMonths, 1e-9)
	assert.False(t, ri.Summary.PaybackUnverified)
	assert.Empty(t, ri.Summary.PaybackNote)

	spUpfront := summarizeRecommendations([]config.RecommendationRecord{
		{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 1200},
	}, nil, false)
	assert.InDelta(t, 12.0, spUpfront.Summary.AvgPaybackMonths, 1e-9)
	assert.True(t, spUpfront.Summary.PaybackUnverified)
	assert.Contains(t, spUpfront.Summary.PaybackNote, "unverified")

	spNoUpfront := summarizeRecommendations([]config.RecommendationRecord{
		{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 0},
	}, nil, false)
	assert.Zero(t, spNoUpfront.Summary.AvgPaybackMonths)
	assert.False(t, spNoUpfront.Summary.PaybackUnverified)
}

func TestPageCollector_PaybackUnverifiedFromPageTotals(t *testing.T) {
	t.Parallel()
	c := newRecommendationsPageCollector(recommendationsPage{limit: 10})
	require.NoError(t, c.setPage(&config.RecommendationPage{
		TotalCount: 1, TotalSavings: 100, TotalUpfront: 1200, HasUnverifiedPayback: true,
	}))
	resp, err := c.response(1 << 20)
	require.NoError(t, err)
	assert.InDelta(t, 12.0, resp.Summary.AvgPaybackMonths, 1e-9)
	assert.True(t, resp.Summary.PaybackUnverified)
	assert.Contains(t, resp.Summary.PaybackNote, "unverified")
}

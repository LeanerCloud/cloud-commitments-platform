package config

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

// Invented numbers: term 1 yr (12 months), upfront 1200, net savings 100, so
// gross monthly savings = 100 + 1200/12 = 200 and payback = 1200/200 = 6 months.
func TestRecommendationRecord_AmortizedUpfrontMonthly(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		rec  RecommendationRecord
		want float64
	}{
		{"aws ec2 all-upfront, term in years", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200}, 100},
		{"aws partial-upfront", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 600}, 50},
		{"azure reservation", RecommendationRecord{Provider: "azure", Service: "compute", Term: 1, Savings: 100, UpfrontCost: 1200}, 100},
		{"aws no-upfront", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100}, 0},
		{"aws savings plan stays as reported", RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 1200}, 0},
		{"gcp stays as reported", RecommendationRecord{Provider: "gcp", Service: "computeengine", Term: 1, Savings: 100, UpfrontCost: 1200}, 0},
		{"missing term stays as reported", RecommendationRecord{Provider: "aws", Service: "ec2", Savings: 100, UpfrontCost: 1200}, 0},
		{"negative upfront is not amortized", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: -12}, 0},
		{"provider break-even overrides term amortization for RI", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200, BreakEvenMonths: new(8.0)}, 50},
		{"provider break-even overrides exclusion for SP", RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 1200, BreakEvenMonths: new(6.0)}, 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.InDelta(t, tt.want, tt.rec.AmortizedUpfrontMonthly(), 1e-9)
		})
	}
}

func TestRecommendationRecord_PaybackMonths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		rec    RecommendationRecord
		want   float64
		wantOK bool
	}{
		{"provider break-even wins", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200, BreakEvenMonths: new(5.5)}, 5.5, true},
		{"ri falls back to upfront over gross", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200}, 6, true},
		{"sp falls back to upfront over reported savings", RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 1200}, 12, true},
		{"no upfront has no payback", RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100}, 0, false},
		{"non-positive gross never pays back", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: -500, UpfrontCost: 1200}, 0, false},
		{"nan upfront is rejected", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: math.NaN()}, 0, false},
		{"inf upfront is rejected", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: math.Inf(1)}, 0, false},
		{"nan savings is rejected", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: math.NaN(), UpfrontCost: 1200}, 0, false},
		{"inf savings is rejected", RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: math.Inf(-1), UpfrontCost: 1200}, 0, false},
		{"overflow ratio is rejected", RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 1e-10, UpfrontCost: 1e308}, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.rec.PaybackMonths()
			assert.Equal(t, tt.wantOK, ok)
			assert.InDelta(t, tt.want, got, 1e-9)
		})
	}
}

func TestPageAmortizedUpfront_GuardsAllFloat8Casts(t *testing.T) {
	t.Parallel()
	assert.Contains(t, pageAmortizedUpfront, pageSafe(pageUpfront))
	assert.Contains(t, pageAmortizedUpfront, pageSafe("a.n_be"))
	assert.Contains(t, pageAmortizedUpfront, pageSafe(pageSavings))
}

func TestRecommendationRecord_HasUnverifiedPayback(t *testing.T) {
	t.Parallel()
	assert.True(t, (&RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 1200}).HasUnverifiedPayback())
	assert.True(t, (&RecommendationRecord{Provider: "aws", Service: "savingsplans", Term: 1, Savings: 100, UpfrontCost: 1200}).HasUnverifiedPayback())
	assert.False(t, (&RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 1200, BreakEvenMonths: new(6.0)}).HasUnverifiedPayback())
	assert.False(t, (&RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", Term: 1, Savings: 100, UpfrontCost: 0}).HasUnverifiedPayback())
	assert.False(t, (&RecommendationRecord{Provider: "aws", Service: "ec2", Term: 1, Savings: 100, UpfrontCost: 1200}).HasUnverifiedPayback())
	assert.False(t, (&RecommendationRecord{Provider: "azure", Service: "savingsplans", Term: 1, Savings: 100, UpfrontCost: 0}).HasUnverifiedPayback())
}

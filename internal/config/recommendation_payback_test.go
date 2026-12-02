package config

import (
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.InDelta(t, tt.want, tt.rec.AmortizedUpfrontMonthly(), 1e-9)
		})
	}
}

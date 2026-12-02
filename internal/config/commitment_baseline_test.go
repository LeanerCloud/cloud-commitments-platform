package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOnDemandBaseline(t *testing.T) {
	t.Parallel()
	f := func(v float64) *float64 { return &v }
	cases := []struct {
		name string
		rec  RecommendationRecord
		want float64
		ok   bool
	}{
		{"aws uses on-demand", RecommendationRecord{Provider: "aws", Term: 1, OnDemandCost: f(100), MonthlyCost: f(60)}, 100, true},
		{"aws never rebuilt", RecommendationRecord{Provider: "aws", Term: 1, MonthlyCost: f(60), Savings: 10}, 0, false},
		{"non-aws rebuilt", RecommendationRecord{Provider: "azure", Term: 1, MonthlyCost: f(60), Savings: 10, UpfrontCost: 120}, 80, true},
		{"non-aws without monthly cost", RecommendationRecord{Provider: "azure", Term: 1, Savings: 10}, 0, false},
		{"on-demand wins without monthly cost", RecommendationRecord{Provider: "azure", Term: 1, OnDemandCost: f(50)}, 50, true},
		{"zero term", RecommendationRecord{Provider: "azure", Term: 0, OnDemandCost: f(50)}, 0, false},
		{"zero rebuilt", RecommendationRecord{Provider: "azure", Term: 1, MonthlyCost: f(0)}, 0, false},
		{"negative rebuilt", RecommendationRecord{Provider: "azure", Term: 1, MonthlyCost: f(5), Savings: -20}, 0, false},
		{"zero on-demand falls back", RecommendationRecord{Provider: "azure", Term: 1, OnDemandCost: f(0), MonthlyCost: f(60), Savings: 10}, 70, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := c.rec.OnDemandBaseline()
			assert.Equal(t, c.ok, ok)
			if ok {
				assert.Equal(t, c.want, got)
			}
		})
	}
}

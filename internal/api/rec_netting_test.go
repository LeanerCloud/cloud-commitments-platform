package api

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

type nettingGoldenWant struct {
	NetSavings *float64 `json:"net_savings"`
	Reason     string   `json:"net_savings_reason"`
}

type nettingGoldenCase struct {
	Want map[string]nettingGoldenWant  `json:"want"`
	Name string                        `json:"name"`
	Recs []config.RecommendationRecord `json:"recs"`
}

// The golden fixture is the contract for the netting arithmetic: pools per
// account, instance plans before Compute, one pool draw per alternative group.
func TestNetRecommendationsGolden(t *testing.T) {
	raw, err := os.ReadFile("testdata/rec_netting_golden.json")
	require.NoError(t, err)
	var fixture struct {
		Cases []nettingGoldenCase `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(raw, &fixture))
	require.NotEmpty(t, fixture.Cases)

	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			got := netRecommendations(tc.Recs, false)
			require.Len(t, got, len(tc.Recs))
			for i := range tc.Recs {
				want := tc.Want[tc.Recs[i].ID]
				id := tc.Recs[i].ID
				assert.Equal(t, want.Reason, got[i].Reason, "reason of %s", id)
				if want.NetSavings == nil {
					assert.Nil(t, got[i].Net, "net of %s", id)
					continue
				}
				require.NotNil(t, got[i].Net, "net of %s", id)
				assert.InDelta(t, *want.NetSavings, *got[i].Net, 1e-9, "net of %s", id)
			}
		})
	}
}

func TestNetRecommendationsRejectsOddFigures(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	plan := func(id string, savings float64, covered *float64) config.RecommendationRecord {
		return config.RecommendationRecord{ID: id, Provider: "aws", Service: "savings-plans-compute", CloudAccountID: nettingStr("a1"),
			Savings: savings, CoveredOnDemandCost: covered, Details: []byte(`{"plan_type":"Compute"}`)}
	}
	ri := func(covered *float64) config.RecommendationRecord {
		return config.RecommendationRecord{ID: "ri", Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large", CloudAccountID: nettingStr("a1"), CoveredOnDemandCost: covered}
	}
	for name, tc := range map[string]struct {
		wantReason string
		recs       []config.RecommendationRecord
	}{
		"NaN plan figure":       {netReasonZeroCovered, []config.RecommendationRecord{plan("sp", 10, f(math.NaN()))}},
		"Inf plan figure":       {netReasonZeroCovered, []config.RecommendationRecord{plan("sp", 10, f(math.Inf(1)))}},
		"NaN reservation":       {netReasonNoCoveredFigure, []config.RecommendationRecord{ri(f(math.NaN())), plan("sp", 10, f(100))}},
		"Inf reservation":       {netReasonNoCoveredFigure, []config.RecommendationRecord{ri(f(math.Inf(1))), plan("sp", 10, f(100))}},
		"net never above gross": {"", []config.RecommendationRecord{ri(f(50)), plan("sp", -10, f(100))}},
	} {
		t.Run(name, func(t *testing.T) {
			got := netRecommendations(tc.recs, false)
			sp := got[len(got)-1]
			assert.Equal(t, tc.wantReason, sp.Reason)
			if tc.wantReason == "" {
				require.NotNil(t, sp.Net)
				assert.InDelta(t, -10.0, *sp.Net, 1e-9)
			} else {
				assert.Nil(t, sp.Net)
			}
		})
	}
}

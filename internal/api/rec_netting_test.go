package api

import (
	"encoding/json"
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
			got := netRecommendations(tc.Recs)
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

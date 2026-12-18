package purchase

import (
	"context"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/provider"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// The Azure library refuses a purchase with an empty Source, and
// platform-originated executions (scheduler, plan steps) carry none. They
// default to PurchaseSourceWeb for Azure recs only; AWS/GCP tags stay as
// they were.
func TestPurchaseSourceDefaultsForAzureOnly(t *testing.T) {
	cases := map[string]struct {
		provider, execSource, want string
	}{
		"azure empty defaults to web": {"azure", "", common.PurchaseSourceWeb},
		"azure explicit cli":          {"azure", common.PurchaseSourceCLI, common.PurchaseSourceCLI},
		"azure explicit mcp":          {"azure", common.PurchaseSourceMCP, common.PurchaseSourceMCP},
		"azure explicit web":          {"azure", common.PurchaseSourceWeb, common.PurchaseSourceWeb},
		"azure invalid stays empty":   {"azure", "cudly-evil", ""},
		"aws empty stays untagged":    {"aws", "", ""},
		"aws explicit cli":            {"aws", common.PurchaseSourceCLI, common.PurchaseSourceCLI},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			store, sender, factory, prov, client := new(MockConfigStore), new(MockEmailSender), new(MockProviderFactory), new(MockProvider), new(MockServiceClient)
			store.SavePurchaseExecutionFn = func(context.Context, *config.PurchaseExecution) error { return nil }
			store.On("SavePurchaseHistory", mock.Anything, mock.Anything).Return(nil).Maybe()
			factory.On("CreateAndValidateProvider", mock.Anything, c.provider, mock.Anything).Return(prov, nil)
			prov.On("GetServiceClient", mock.Anything, mock.Anything, mock.Anything).Return(provider.ServiceClient(client), nil)
			var got []string
			client.On("PurchaseCommitment", mock.Anything, mock.Anything, mock.Anything).
				Run(func(args mock.Arguments) { got = append(got, args.Get(2).(common.PurchaseOptions).Source) }).
				Return(common.PurchaseResult{Success: true, CommitmentID: "c-1"}, nil)

			svc := "compute"
			if c.provider == "aws" {
				svc = "ec2"
			}
			exec := &config.PurchaseExecution{ExecutionID: "e", IdempotencyKey: "l", Source: c.execSource, Recommendations: []config.RecommendationRecord{
				{ID: "r", Provider: c.provider, Service: svc, ResourceType: "x", Region: "us-east-1", Count: 1, Term: 1, Payment: "upfront", Selected: true}}}
			m := &Manager{config: store, email: sender, providerFactory: factory, credStore: awsAccessKeyCredStore()}
			_, _, _, _, err := m.processPurchaseRecommendations(context.Background(), exec, &config.PurchasePlan{Name: "p"}, "acct", (*provider.Config)(nil), "")
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, c.want, got[0])
			assert.Equal(t, c.execSource, exec.Source, "the persisted execution source is not rewritten")
		})
	}
}

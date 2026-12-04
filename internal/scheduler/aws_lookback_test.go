package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/provider"
	awsprovider "github.com/LeanerCloud/cloud-commitments-go/providers/aws"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type lookbackSpyRecClient struct {
	lookbackPeriod string
	periodAtGetAll string
	recs           []common.Recommendation
	calls          []string
	mu             sync.Mutex
}

func (c *lookbackSpyRecClient) SetRecLookbackPeriod(period string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lookbackPeriod = period
	c.calls = append(c.calls, "set:"+period)
}

func (c *lookbackSpyRecClient) GetRecommendations(_ context.Context, _ *common.RecommendationParams) ([]common.Recommendation, error) {
	return nil, nil
}

func (c *lookbackSpyRecClient) GetRecommendationsForService(_ context.Context, _ common.ServiceType) ([]common.Recommendation, error) {
	return nil, nil
}

func (c *lookbackSpyRecClient) GetAllRecommendations(_ context.Context) ([]common.Recommendation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.periodAtGetAll = c.lookbackPeriod
	c.calls = append(c.calls, "get_all")
	return c.recs, nil
}

func sampleAWSRec() []common.Recommendation {
	return []common.Recommendation{{
		Provider:      common.ProviderAWS,
		Service:       common.ServiceEC2,
		Region:        "us-east-1",
		ResourceType:  "m5.large",
		Count:         1,
		Term:          "1yr",
		PaymentOption: "no-upfront",
	}}
}

func newSpyRecProvider(t *testing.T, client provider.RecommendationsClient) *MockProvider {
	t.Helper()
	prov := new(MockProvider)
	t.Cleanup(func() { prov.AssertExpectations(t) })
	prov.On("GetRecommendationsClient", mock.Anything).Return(client, nil).Once()
	return prov
}

func TestFetchAndConvert_SetsRecLookbackPeriodBeforeSweep(t *testing.T) {
	cases := []struct {
		globalCfg *config.GlobalConfig
		name      string
		want      string
	}{
		{
			name:      "configured 30 days",
			globalCfg: &config.GlobalConfig{DefaultTerm: 1, DefaultPayment: "no-upfront", RecommendationsLookbackDays: 30},
			want:      "30d",
		},
		{
			name:      "configured 60 days",
			globalCfg: &config.GlobalConfig{DefaultTerm: 1, DefaultPayment: "no-upfront", RecommendationsLookbackDays: 60},
			want:      "60d",
		},
		{
			name:      "configured 7 days",
			globalCfg: &config.GlobalConfig{DefaultTerm: 1, DefaultPayment: "no-upfront", RecommendationsLookbackDays: 7},
			want:      "7d",
		},
		{
			name:      "zero defaults to 7 days",
			globalCfg: &config.GlobalConfig{DefaultTerm: 1, DefaultPayment: "no-upfront", RecommendationsLookbackDays: 0},
			want:      "7d",
		},
		{
			name:      "nil global config defaults to 7 days",
			globalCfg: nil,
			want:      "7d",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spy := &lookbackSpyRecClient{recs: sampleAWSRec()}
			s := &Scheduler{}
			recs, gap, err := s.fetchAndConvert(context.Background(), newSpyRecProvider(t, spy), "aws", nil, "", tc.globalCfg)
			require.NoError(t, err)
			assert.Nil(t, gap)
			require.Len(t, recs, 1)
			assert.Equal(t, tc.want, spy.periodAtGetAll, "SetRecLookbackPeriod must run before GetAllRecommendations")
			assert.Equal(t, []string{"set:" + tc.want, "get_all"}, spy.calls)
		})
	}
}

func newLookbackTestSTS() *fakeSTSClient {
	return &fakeSTSClient{
		accountID: "123456789012",
	}
}

func TestCollectAWSRecommendations_WiresLookbackAllPaths(t *testing.T) {
	cases := []struct {
		name         string
		want         string
		lookbackDays int
	}{
		{name: "30 days", lookbackDays: 30, want: "30d"},
		{name: "60 days", lookbackDays: 60, want: "60d"},
		{name: "zero defaults to 7d", lookbackDays: 0, want: "7d"},
	}

	for _, tc := range cases {
		t.Run("ambient_"+tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := new(MockConfigStore)
			factory := new(MockProviderFactory)
			t.Cleanup(func() {
				store.AssertExpectations(t)
				factory.AssertExpectations(t)
			})
			store.On("ListCloudAccounts", ctx, mock.Anything).Return([]config.CloudAccount{}, nil).Once()
			store.On("GetCloudAccountByExternalID", ctx, "aws", "123456789012").Return((*config.CloudAccount)(nil), nil).Maybe()

			spy := &lookbackSpyRecClient{recs: sampleAWSRec()}
			factory.On("CreateAndValidateProvider", ctx, "aws", (*provider.Config)(nil)).Return(newSpyRecProvider(t, spy), nil).Once()

			s := &Scheduler{config: store, providerFactory: factory, stsClient: newLookbackTestSTS()}
			globalCfg := &config.GlobalConfig{DefaultTerm: 1, DefaultPayment: "no-upfront", RecommendationsLookbackDays: tc.lookbackDays}
			recs, ids, gap, err := s.collectAWSRecommendations(ctx, globalCfg)
			require.NoError(t, err)
			assert.Nil(t, gap)
			assert.Equal(t, []string{""}, ids)
			require.Len(t, recs, 1)
			assert.Equal(t, tc.want, spy.periodAtGetAll)
			assert.Equal(t, []string{"set:" + tc.want, "get_all"}, spy.calls)
		})

		t.Run("multi_account_"+tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := new(MockConfigStore)
			factory := new(MockProviderFactory)
			t.Cleanup(func() {
				store.AssertExpectations(t)
				factory.AssertExpectations(t)
			})
			accounts := []config.CloudAccount{
				{
					ID:          "acct-self",
					Name:        "host-self",
					Provider:    "aws",
					ExternalID:  "123456789012",
					Enabled:     true,
					AWSAuthMode: "role_arn",
				},
				{
					ID:          "acct-federated",
					Name:        "member-role",
					Provider:    "aws",
					ExternalID:  "123456789012",
					Enabled:     true,
					AWSAuthMode: "role_arn",
					AWSRoleARN:  "arn:aws:iam::123456789012:role/cudly-member",
				},
			}
			store.On("ListCloudAccounts", ctx, mock.Anything).Return(accounts, nil).Once()

			selfSpy := &lookbackSpyRecClient{recs: sampleAWSRec()}
			fedSpy := &lookbackSpyRecClient{recs: sampleAWSRec()}
			factory.On("CreateAndValidateProvider", mock.Anything, "aws", (*provider.Config)(nil)).Return(newSpyRecProvider(t, selfSpy), nil).Once()
			factory.On("CreateAndValidateProvider", mock.Anything, "aws", mock.MatchedBy(func(cfg *provider.Config) bool {
				return cfg != nil && cfg.AWSCredentialsProvider != nil
			})).Return(newSpyRecProvider(t, fedSpy), nil).Once()

			s := &Scheduler{config: store, providerFactory: factory, stsClient: newLookbackTestSTS()}
			globalCfg := &config.GlobalConfig{DefaultTerm: 1, DefaultPayment: "no-upfront", RecommendationsLookbackDays: tc.lookbackDays}
			recs, ids, gap, err := s.collectAWSRecommendations(ctx, globalCfg)
			require.NoError(t, err)
			assert.Nil(t, gap)
			assert.ElementsMatch(t, []string{"acct-self", "acct-federated"}, ids)
			require.Len(t, recs, 2)
			assert.Equal(t, tc.want, selfSpy.periodAtGetAll)
			assert.Equal(t, []string{"set:" + tc.want, "get_all"}, selfSpy.calls)
			assert.Equal(t, tc.want, fedSpy.periodAtGetAll)
			assert.Equal(t, []string{"set:" + tc.want, "get_all"}, fedSpy.calls)
		})
	}
}

type lookbackHTTPRequest struct {
	Operation            string
	Service              string
	LookbackPeriodInDays string
}

type lookbackCaptureHTTP struct {
	requests []lookbackHTTPRequest
	mu       sync.Mutex
}

func (f *lookbackCaptureHTTP) Do(req *http.Request) (*http.Response, error) {
	var input lookbackHTTPRequest
	if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
		return nil, err
	}
	input.Operation = req.Header.Get("X-Amz-Target")
	f.mu.Lock()
	f.requests = append(f.requests, input)
	f.mu.Unlock()

	var body any
	switch input.Operation {
	case "AWSInsightsIndexService.GetReservationPurchaseRecommendation":
		details := []any{}
		if input.Service == "Amazon Relational Database Service" {
			details = append(details, map[string]any{
				"RecommendedNumberOfInstancesToPurchase": "1",
				"EstimatedMonthlySavingsAmount":          "10",
				"EstimatedMonthlyOnDemandCost":           "30",
				"InstanceDetails": map[string]any{
					"RDSInstanceDetails": map[string]any{
						"InstanceType":     "db.t3.medium",
						"Region":           "us-east-1",
						"DeploymentOption": "Single-AZ",
					},
				},
			})
		}
		body = map[string]any{"Recommendations": []any{map[string]any{"RecommendationDetails": details}}}
	case "AWSInsightsIndexService.GetSavingsPlansPurchaseRecommendation":
		body = map[string]any{"SavingsPlansPurchaseRecommendation": map[string]any{
			"SavingsPlansPurchaseRecommendationDetails": []any{},
		}}
	case "AWSInsightsIndexService.GetReservationCoverage":
		body = map[string]any{}
	default:
		return nil, fmt.Errorf("unexpected AWS operation %s", input.Operation)
	}

	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/x-amz-json-1.1"}},
		Body:       io.NopCloser(strings.NewReader(string(raw))),
		Request:    req,
	}, nil
}

func newSyntheticAWSRecClient(httpStub *lookbackCaptureHTTP) provider.RecommendationsClient {
	return awsprovider.NewRecommendationsClient(aws.Config{
		Region:     "us-east-1",
		HTTPClient: httpStub,
		Retryer:    func() aws.Retryer { return aws.NopRetryer{} },
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "synthetic", SecretAccessKey: "synthetic"}, nil
		}),
	})
}

func TestFetchAndConvert_RealAWSAdapterForwardsLookbackToCostExplorer(t *testing.T) {
	cases := []struct {
		name         string
		wantCE       string
		lookbackDays int
	}{
		{name: "30 days", lookbackDays: 30, wantCE: "THIRTY_DAYS"},
		{name: "60 days", lookbackDays: 60, wantCE: "SIXTY_DAYS"},
		{name: "zero defaults to 7 days", lookbackDays: 0, wantCE: "SEVEN_DAYS"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpStub := &lookbackCaptureHTTP{}
			client := newSyntheticAWSRecClient(httpStub)
			s := &Scheduler{}
			globalCfg := &config.GlobalConfig{
				DefaultTerm:                 1,
				DefaultPayment:              "no-upfront",
				RecommendationsLookbackDays: tc.lookbackDays,
			}
			recs, gap, err := s.fetchAndConvert(context.Background(), newSpyRecProvider(t, client), "aws", nil, "", globalCfg)
			require.NoError(t, err)
			assert.Nil(t, gap)
			require.Len(t, recs, 6, "primary sweep must return RDS recs across all 6 term/payment combos without hitting empty fallback")

			var riCalls, spCalls int
			for _, req := range httpStub.requests {
				switch req.Operation {
				case "AWSInsightsIndexService.GetReservationPurchaseRecommendation":
					riCalls++
					assert.Equal(t, tc.wantCE, req.LookbackPeriodInDays, "RI request for %s", req.Service)
				case "AWSInsightsIndexService.GetSavingsPlansPurchaseRecommendation":
					spCalls++
					assert.Equal(t, tc.wantCE, req.LookbackPeriodInDays, "SP request")
				}
			}
			assert.Equal(t, 36, riCalls, "expected 6 RI services x 6 term/payment combos")
			assert.Equal(t, 24, spCalls, "expected 4 SP plan types x 6 term/payment combos")
		})
	}
}

func TestFetchAndConvert_RealAWSAdapterInvalidLookbackFailsLoud(t *testing.T) {
	cases := []struct {
		name         string
		wantPeriod   string
		lookbackDays int
	}{
		{name: "negative lookback", lookbackDays: -7, wantPeriod: "-7d"},
		{name: "unsupported positive lookback", lookbackDays: 14, wantPeriod: "14d"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpStub := &lookbackCaptureHTTP{}
			client := newSyntheticAWSRecClient(httpStub)
			s := &Scheduler{}
			globalCfg := &config.GlobalConfig{
				DefaultTerm:                 1,
				DefaultPayment:              "no-upfront",
				RecommendationsLookbackDays: tc.lookbackDays,
			}
			recs, gap, err := s.fetchAndConvert(context.Background(), newSpyRecProvider(t, client), "aws", nil, "", globalCfg)
			require.Error(t, err)
			assert.Nil(t, recs)
			assert.Nil(t, gap)
			assert.ErrorContains(t, err, fmt.Sprintf("unsupported lookback period %q", tc.wantPeriod))
			assert.Empty(t, httpStub.requests, "invalid lookback must fail before calling Cost Explorer")
		})
	}
}

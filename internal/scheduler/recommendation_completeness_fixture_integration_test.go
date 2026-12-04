//go:build integration

package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	awsprovider "github.com/LeanerCloud/cloud-commitments-go/providers/aws"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type completenessHTTP struct {
	seen         map[string]int
	resourceType string
	spMode       string
	spFallback   string
	accounts     []any
	details      []string
	fallback     []string
	requests     []completenessRequest
	mu           sync.Mutex
	rdsCalls     atomic.Int32
	unexpected   atomic.Int32
	failScope    bool
}

type completenessRequest struct {
	Operation            string
	Service              string
	LookbackPeriodInDays string
	TermInYears          string
	PaymentOption        string
	SavingsPlansType     string
	NextPageToken        string
	AccountScope         string
}

func completenessRequestKey(input completenessRequest) string {
	return strings.Join([]string{input.Operation, input.Service, input.SavingsPlansType, input.TermInYears, input.PaymentOption}, "|")
}

func (f *completenessHTTP) Do(req *http.Request) (*http.Response, error) {
	var input completenessRequest
	if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
		return nil, err
	}
	input.Operation = req.Header.Get("X-Amz-Target")
	f.mu.Lock()
	f.requests = append(f.requests, input)
	if f.seen == nil {
		f.seen = make(map[string]int)
	}
	key := completenessRequestKey(input)
	if input.NextPageToken == "" {
		f.seen[key]++
	}
	isFallback := f.seen[key] > 1
	f.mu.Unlock()
	body := any(map[string]any{})
	status := http.StatusOK
	switch req.Header.Get("X-Amz-Target") {
	case "AWSInsightsIndexService.GetReservationPurchaseRecommendation":
		allowed := map[string]bool{
			"Amazon Elastic Compute Cloud - Compute": true, "Amazon Relational Database Service": true,
			"Amazon ElastiCache": true, "Amazon OpenSearch Service": true, "Amazon Redshift": true, "Amazon MemoryDB Service": true,
		}
		if !allowed[input.Service] {
			f.unexpected.Add(1)
			return nil, fmt.Errorf("invalid Cost Explorer Service %q", input.Service)
		}
		details := []any{}
		if input.Service == "Amazon Relational Database Service" {
			call := f.rdsCalls.Add(1)
			quantities := f.details
			if isFallback {
				quantities = f.fallback
			}
			for i, quantity := range quantities {
				detail := map[string]any{
					"RecommendedNumberOfInstancesToPurchase": quantity,
					"EstimatedMonthlySavingsAmount":          "10", "EstimatedMonthlyOnDemandCost": "30",
					"InstanceDetails": map[string]any{"RDSInstanceDetails": map[string]any{
						"InstanceType": f.resourceType, "Region": "us-east-1", "DeploymentOption": "Single-AZ",
					}},
				}
				if i < len(f.accounts) {
					detail["AccountId"] = f.accounts[i]
				}
				details = append(details, detail)
			}
			if f.failScope && call == 1 {
				status = http.StatusBadRequest
			}
		}
		body = map[string]any{"Recommendations": []any{map[string]any{"RecommendationDetails": details}}}
	case "AWSInsightsIndexService.GetSavingsPlansPurchaseRecommendation":
		body, status = f.savingsPlansResponse(input, isFallback)
	case "AWSInsightsIndexService.GetReservationCoverage":
	default:
		f.unexpected.Add(1)
		return nil, fmt.Errorf("unexpected AWS operation %s", req.Header.Get("X-Amz-Target"))
	}
	if status != http.StatusOK {
		body = map[string]any{"__type": "AccessDeniedException", "message": "synthetic scope failure"}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/x-amz-json-1.1"}},
		Body: io.NopCloser(strings.NewReader(string(raw))), Request: req}, nil
}

func (f *completenessHTTP) savingsPlansResponse(input completenessRequest, isFallback bool) (any, int) {
	mode := f.spMode
	if isFallback {
		mode = f.spFallback
	}
	if mode == "failed type" && input.SavingsPlansType == "DATABASE_SP" ||
		mode == "late page" && input.NextPageToken == "next" {
		return nil, http.StatusBadRequest
	}
	details := []any{}
	if mode != "" && mode != "empty" {
		commitments := []string{"2"}
		if mode == "invalid" {
			commitments = []string{"invalid"}
		} else if mode == "mixed" && input.SavingsPlansType == "COMPUTE_SP" {
			commitments = append(commitments, "invalid")
		}
		for _, commitment := range commitments {
			detail := map[string]any{"HourlyCommitmentToPurchase": commitment,
				"EstimatedMonthlySavingsAmount": "10", "UpfrontCost": "3",
				"CurrentAverageHourlyOnDemandSpend": "4", "EstimatedSavingsPercentage": "25"}
			if input.SavingsPlansType == "EC2_INSTANCE_SP" {
				detail["SavingsPlansDetails"] = map[string]any{"InstanceFamily": "m5", "Region": "us-east-1"}
			}
			details = append(details, detail)
		}
	}
	body := map[string]any{"SavingsPlansPurchaseRecommendation": map[string]any{
		"SavingsPlansPurchaseRecommendationDetails": details}}
	if mode == "late page" && input.SavingsPlansType == "COMPUTE_SP" {
		body["NextPageToken"] = "next"
	}
	return body, http.StatusOK
}

func completenessProvider(t *testing.T, fixture *completenessHTTP) *MockProvider {
	t.Helper()
	client := awsprovider.NewRecommendationsClient(aws.Config{
		Region: "us-east-1", HTTPClient: spCoverageGuard{fixture}, Retryer: func() aws.Retryer { return aws.NopRetryer{} },
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "synthetic", SecretAccessKey: "synthetic"}, nil
		}),
	})
	prov := new(MockProvider)
	prov.On("GetRecommendationsClient", mock.Anything).Return(client, nil).Once()
	t.Cleanup(func() {
		prov.AssertExpectations(t)
		require.Zero(t, fixture.unexpected.Load())
		require.Positive(t, fixture.rdsCalls.Load())
	})
	return prov
}

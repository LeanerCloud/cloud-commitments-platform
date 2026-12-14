package api

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

func nettingStr(s string) *string { return &s }

// A Savings Plan rec is stored with a blank region and resource type
// (config.StoredRecommendationIdentity), so the group key must come from
// Details.
func TestSPNetGroupKey(t *testing.T) {
	tests := []struct {
		want   spNetGroup
		name   string
		rec    config.RecommendationRecord
		wantOK bool
	}{
		{
			name: "compute plan is global: family and region are dropped",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":"Compute","instance_family":"m5","region":"us-east-1"}`)},
			want:   spNetGroup{Account: "acct-1", PlanType: "Compute"},
			wantOK: true,
		},
		{
			name: "ec2 instance plan keys on family and details region",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-ec2instance", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":"EC2Instance","instance_family":"m5","region":"us-east-1"}`)},
			want:   spNetGroup{Account: "acct-1", PlanType: "EC2Instance", Family: "m5", Region: "us-east-1"},
			wantOK: true,
		},
		{
			name: "legacy service slug is normalised",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savingsplans-ec2instance", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":"EC2Instance","instance_family":"c6i","region":"eu-west-1"}`)},
			want:   spNetGroup{Account: "acct-1", PlanType: "EC2Instance", Family: "c6i", Region: "eu-west-1"},
			wantOK: true,
		},
		{
			name: "falls back to the source account when the cloud account is unset",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", SourceAccountID: nettingStr("src-acct"),
				Details: []byte(`{"plan_type":"Compute"}`)},
			want:   spNetGroup{Account: "src-acct", PlanType: "Compute"},
			wantOK: true,
		},
		{
			name: "ec2 instance plan without a family is not groupable",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-ec2instance", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":"EC2Instance","region":"us-east-1"}`)},
		},
		{
			name: "ec2 instance plan without a details region is not groupable",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-ec2instance", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":"EC2Instance","instance_family":"m5"}`)},
		},
		{
			name: "sagemaker plan is out of scope",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-sagemaker", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":"SageMaker"}`)},
		},
		{
			name: "no account",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-compute",
				Details: []byte(`{"plan_type":"Compute"}`)},
		},
		{
			name: "missing details",
			rec:  config.RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", CloudAccountID: nettingStr("acct-1")},
		},
		{
			name: "malformed details",
			rec: config.RecommendationRecord{Provider: "aws", Service: "savings-plans-compute", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":`)},
		},
		{
			name: "non-aws provider",
			rec: config.RecommendationRecord{Provider: "azure", Service: "savings-plans-compute", CloudAccountID: nettingStr("acct-1"),
				Details: []byte(`{"plan_type":"Compute"}`)},
		},
		{
			name: "ec2 reservation is not a savings plan",
			rec:  config.RecommendationRecord{Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large", CloudAccountID: nettingStr("acct-1")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := spNetGroupKey(&tt.rec)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRINetPoolKey(t *testing.T) {
	tests := []struct {
		want   riNetPool
		name   string
		rec    config.RecommendationRecord
		wantOK bool
	}{
		{
			name:   "family is the resource type before the size",
			rec:    config.RecommendationRecord{Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large", CloudAccountID: nettingStr("acct-1")},
			want:   riNetPool{Account: "acct-1", Region: "us-east-1", Family: "m5"},
			wantOK: true,
		},
		{
			name:   "multi-digit family keeps its suffix",
			rec:    config.RecommendationRecord{Provider: "aws", Service: "ec2", Region: "eu-west-1", ResourceType: "c6gn.16xlarge", CloudAccountID: nettingStr("acct-2")},
			want:   riNetPool{Account: "acct-2", Region: "eu-west-1", Family: "c6gn"},
			wantOK: true,
		},
		{name: "resource type without a size is not groupable", rec: config.RecommendationRecord{Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5", CloudAccountID: nettingStr("acct-1")}},
		{name: "no region", rec: config.RecommendationRecord{Provider: "aws", Service: "ec2", ResourceType: "m5.large", CloudAccountID: nettingStr("acct-1")}},
		{name: "no account", rec: config.RecommendationRecord{Provider: "aws", Service: "ec2", Region: "us-east-1", ResourceType: "m5.large"}},
		{name: "rds reservations never overlap a compute plan", rec: config.RecommendationRecord{Provider: "aws", Service: "rds", Region: "us-east-1", ResourceType: "db.r5.large", CloudAccountID: nettingStr("acct-1")}},
		{name: "azure vm reservation", rec: config.RecommendationRecord{Provider: "azure", Service: "ec2", Region: "eastus", ResourceType: "Standard_D2s_v3", CloudAccountID: nettingStr("acct-1")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := riNetPoolKey(&tt.rec)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

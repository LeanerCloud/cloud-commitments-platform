package config

import (
	"testing"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/stretchr/testify/assert"
)

func TestStoredRecommendationIdentity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		provider         string
		commitment       common.CommitmentType
		region, resource string
		wantRegion       string
		wantResource     string
	}{
		{"aws compute plan", "aws", common.CommitmentSavingsPlan, "", "Compute", "", ""},
		{"aws ec2 instance plan", "aws", common.CommitmentSavingsPlan, "us-east-1", "EC2Instance:m5", "", ""},
		{"aws plan already blank", "aws", common.CommitmentSavingsPlan, "", "", "", ""},
		{"aws reserved instance", "aws", common.CommitmentReservedInstance, "us-east-1", "m5.large", "us-east-1", "m5.large"},
		{"azure savings plan", "azure", common.CommitmentSavingsPlan, "westeurope", "Compute", "westeurope", "Compute"},
	}
	for _, c := range cases {
		gotRegion, gotResource := StoredRecommendationIdentity(c.provider, c.commitment, c.region, c.resource)
		assert.Equal(t, c.wantRegion, gotRegion, c.name)
		assert.Equal(t, c.wantResource, gotResource, c.name)
	}
}

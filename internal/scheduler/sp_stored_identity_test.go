package scheduler

import (
	"testing"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func spRec(service common.ServiceType, region, resourceType string, details common.ServiceDetails) common.Recommendation {
	return common.Recommendation{
		Provider: common.ProviderAWS, Account: "acct-1", Service: service,
		CommitmentType: common.CommitmentSavingsPlan, Region: region, ResourceType: resourceType,
		Count: 1, Term: "1yr", PaymentOption: "no-upfront", Details: details,
	}
}

// The library now sets the Savings Plan identity fields; the platform keeps
// its stored identity (ids, upsert key, suppressions) blank, so an old-shape and
// a new-shape recommendation must convert to the identical record.
func TestConvertRecommendations_SavingsPlanIdentityStableAcrossLibraryChange(t *testing.T) {
	s := &Scheduler{}
	ec2Details := &common.SavingsPlanDetails{PlanType: "EC2Instance", InstanceFamily: "m5", Region: "us-east-1", HourlyCommitment: 2}
	computeDetails := &common.SavingsPlanDetails{PlanType: "Compute", HourlyCommitment: 2}
	for _, tc := range []struct {
		name                   string
		wantFamily, wantRegion string
		oldShape, newShape     common.Recommendation
	}{
		{name: "ec2 instance",
			oldShape:   spRec(common.ServiceSavingsPlansEC2Instance, "", "", ec2Details),
			newShape:   spRec(common.ServiceSavingsPlansEC2Instance, "us-east-1", "EC2Instance:m5", ec2Details),
			wantFamily: "m5", wantRegion: "us-east-1"},
		{name: "compute",
			oldShape: spRec(common.ServiceSavingsPlansCompute, "", "", computeDetails),
			newShape: spRec(common.ServiceSavingsPlansCompute, "", "Compute", computeDetails)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldRecs := s.convertRecommendations([]common.Recommendation{tc.oldShape}, "aws")
			newRecs := s.convertRecommendations([]common.Recommendation{tc.newShape}, "aws")
			require.Len(t, oldRecs, 1)
			require.Len(t, newRecs, 1)
			assert.Equal(t, oldRecs[0], newRecs[0])
			assert.Empty(t, newRecs[0].Region)
			assert.Empty(t, newRecs[0].ResourceType)
			assert.Equal(t, "aws||"+newRecs[0].Service+"||||1|no-upfront", newRecs[0].ID)
			assert.Contains(t, string(newRecs[0].Details), `"plan_type"`)
			if tc.wantFamily != "" {
				assert.Contains(t, string(newRecs[0].Details), `"instance_family":"`+tc.wantFamily+`"`)
				assert.Contains(t, string(newRecs[0].Details), `"region":"`+tc.wantRegion+`"`)
			}
		})
	}
}

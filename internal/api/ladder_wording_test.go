package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/mocks"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/purchase"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// Pins the user-facing "ladder" wording of the client errors for the ladder
// endpoints (the Laddering tab's records are purchase plans in the API).

func clientMessage(t *testing.T, err error) string {
	t.Helper()
	require.Error(t, err)
	ce, ok := IsClientError(err)
	require.True(t, ok, "expected a client error, got %T: %v", err, err)
	return ce.message
}

func TestLadderWording_ClientErrors(t *testing.T) {
	empty, long := "", strings.Repeat("x", 256)

	assert.Equal(t, "ladder name cannot be empty",
		clientMessage(t, applyPatchFields(&config.PurchasePlan{}, PatchPlanRequest{Name: &empty})))
	assert.Equal(t, "ladder name too long (max 255 characters)",
		clientMessage(t, applyPatchFields(&config.PurchasePlan{}, PatchPlanRequest{Name: &long})))

	assert.Equal(t, "target_accounts is required: a ladder must be tied to at least one account",
		clientMessage(t, validateTargetAccounts(nil)))

	assert.Equal(t, "automatic ladders require max_step_commitment",
		clientMessage(t, (&Handler{}).requireAutomaticScheduling(context.Background(), &config.PurchasePlan{})))

	assert.Equal(t, "ladder changed; refresh the ladder and try again", clientMessage(t, errPlanGateContended))
	assert.Equal(t, "ladder changed; refresh the ladder and try again",
		clientMessage(t, mapCreatePlanStorageError(config.ErrPurchasePlanConflict, "ladder not found", "failed", "log")))
	assert.Equal(t, `ladder provider mismatch: account "az" has provider="azure", expected one of [aws]`,
		clientMessage(t, mapCreatePlanStorageError(
			fmt.Errorf(`%w: account "az" has provider="azure", expected one of [aws]`, config.ErrPlanProviderMismatch),
			"ladder not found", "failed", "log")))
	assert.Equal(t, "ladder provider mismatch",
		clientMessage(t, mapCreatePlanStorageError(config.ErrPlanProviderMismatch, "ladder not found", "failed", "log")))

	assert.Equal(t, "ladder not found",
		clientMessage(t, mapSetPlanAccountsError(fmt.Errorf("%w: plan 123", config.ErrNotFound))))
	assert.Equal(t, "not found: account 456",
		clientMessage(t, mapSetPlanAccountsError(fmt.Errorf("%w: account 456", config.ErrNotFound))))

	_, mergeErr := mergeRequestedServices(
		map[string]config.ServiceConfig{"aws/ec2": {}, "aws/rds": {}},
		map[string]config.ServiceConfig{"gcp/compute": {}},
		omittedFields{},
	)
	assert.Equal(t,
		"ladder has 2 services (aws/ec2, aws/rds) and the request names gcp/compute, which is not one of them; "+
			"pick one of the ladder's services to edit it, or use the ladder editor to change the service set",
		clientMessage(t, mergeErr))

	boundPlan := &config.PurchasePlan{
		RampSchedule: config.RampSchedule{AllocationMode: config.RampAllocationBoundGroups},
	}
	assert.Equal(t,
		"this ladder is bound to selected recommendations; provider, service, term, payment and target_coverage "+
			"cannot be edited on it, only its name, ramp, accounts and caps",
		clientMessage(t, refuseBoundServiceEdit(boundPlan, map[string]config.ServiceConfig{"aws/ec2": {}})))

	assert.Equal(t, "ladder step has no recommendations attached, so it cannot buy anything",
		purchase.ErrPlanStepNoRecommendations.Error())

	assert.Contains(t, clientMessage(t, errPlannedCancelPlanOutOfScope), "also disables its ladder")
}

func TestLadderWording_ResolveGroupErrors(t *testing.T) {
	store := &mocks.MockConfigStore{}
	acct := "11111111-1111-4111-8111-111111111111"
	wrongAcct := "22222222-2222-4222-8222-222222222222"
	store.On("ListStoredRecommendations", mock.Anything, mock.Anything).Return([]config.RecommendationRecord{
		{ID: "rec-mismatch", Provider: "aws", Service: "ec2", CloudAccountID: &wrongAcct},
	}, nil)
	h := &Handler{config: store}
	allowed := map[string]struct{}{acct: {}}

	term := 1
	payment := "no-upfront"
	_, notFoundErr := h.resolveGroup(context.Background(), 0, &PlanGroupRequest{
		Provider: "aws", Service: "ec2", Term: &term, Payment: &payment, RecommendationIDs: []string{"rec-missing"},
	}, []string{acct}, allowed)
	assert.Equal(t,
		`groups[0]: recommendation "rec-missing" was not found for aws/ec2 in the ladder's accounts`,
		clientMessage(t, notFoundErr))

	_, mismatchErr := h.resolveGroup(context.Background(), 0, &PlanGroupRequest{
		Provider: "aws", Service: "ec2", Term: &term, Payment: &payment, RecommendationIDs: []string{"rec-mismatch"},
	}, []string{acct}, allowed)
	assert.Equal(t,
		`groups[0]: recommendation "rec-mismatch" does not match the group's term and payment or the ladder's accounts`,
		clientMessage(t, mismatchErr))
}

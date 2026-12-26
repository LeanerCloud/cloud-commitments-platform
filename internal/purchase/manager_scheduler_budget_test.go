package purchase

import (
	"context"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestRecoverStrandedApprovals_DefersRedriveWhenBudgetLow(t *testing.T) {
	store := new(MockConfigStore)
	t.Cleanup(func() { store.AssertExpectations(t) })

	stranded := []config.PurchaseExecution{
		{
			ExecutionID: "exec-stranded-redrive",
			Status:      "approved",
			Recommendations: []config.RecommendationRecord{
				{Selected: true, Provider: "aws", Service: "rds", Region: "us-east-1", Count: 1},
			},
		},
	}
	store.On("GetStaleApprovedExecutions", mock.Anything, staleApprovedThreshold).Return(stranded, nil).Once()

	m := &Manager{config: store}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	recovered, err := m.RecoverStrandedApprovals(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, recovered)
	store.AssertNotCalled(t, "TransitionExecutionStatus", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestProcessScheduledPurchases_DefersEligibleDueRowsWhenBudgetLow(t *testing.T) {
	store := new(MockConfigStore)
	t.Cleanup(func() { store.AssertExpectations(t) })

	past := time.Now().Add(-1 * time.Hour)
	future := time.Now().Add(2 * time.Hour)
	execs := []config.PurchaseExecution{
		{ExecutionID: "due-pending", PlanID: "plan-1", Status: "pending", ScheduledDate: past},
		{ExecutionID: "due-notified", PlanID: "plan-1", Status: "notified", ScheduledDate: past},
		{ExecutionID: "future-pending", PlanID: "plan-1", Status: "pending", ScheduledDate: future},
		{ExecutionID: "wrong-status", PlanID: "plan-1", Status: "approved", ScheduledDate: past},
	}
	store.On("GetStaleApprovedExecutions", mock.Anything, staleApprovedThreshold).Return([]config.PurchaseExecution{}, nil).Once()
	store.On("GetPendingExecutions", mock.Anything).Return(execs, nil).Once()

	m := &Manager{config: store}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	res, err := m.ProcessScheduledPurchases(ctx)
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, 2, res.Deferred, "only due pending/notified rows count as deferred")
	assert.Equal(t, 0, res.Processed)
	assert.Equal(t, 0, res.Executed)
	assert.Equal(t, 0, res.Failed)
	store.AssertNotCalled(t, "GetPurchasePlan", mock.Anything, mock.Anything)
	store.AssertNotCalled(t, "GetGlobalConfig", mock.Anything)
	store.AssertNotCalled(t, "TransitionExecutionStatus", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	store.AssertNotCalled(t, "TransitionExecutionStatusPinned", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

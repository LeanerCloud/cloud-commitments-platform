package purchase

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/common"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/testutil/lambdatimeout"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// TestLambdaTimeoutCoversPurchaseBudget keeps every shipped AWS Lambda timeout
// above the detached purchase budget: execution, then the terminal save, then
// (for a failed or partial row) the failure alert, each with its own deadline.
// Lambda ends the invocation at its timeout whatever the context deadline
// says, so a shorter timeout cuts a purchase or its failure email off
// mid-flight (#913, #1434).
func TestLambdaTimeoutCoversPurchaseBudget(t *testing.T) {
	lambdatimeout.AssertCovers(t, "../..", purchaseRunBudget)
}

// detachFixture wires a direct single-account AWS purchase (issue #706).
type detachFixture struct {
	saveCtx          context.Context
	histCtx          context.Context
	manager          *Manager
	exec             *config.PurchaseExecution
	svc              *MockServiceClient
	saved            []string
	history          int
	saveRemaining    time.Duration
	historyRemaining time.Duration
}

func newDetachFixture(t *testing.T) *detachFixture {
	t.Helper()
	f := &detachFixture{svc: new(MockServiceClient)}
	store := new(MockConfigStore)
	factory := new(MockProviderFactory)
	prov := new(MockProvider)
	stsMock := new(MockSTSClient)
	f.exec = &config.PurchaseExecution{
		ExecutionID: "exec-detach", StepNumber: 0, Status: "running",
		Recommendations: []config.RecommendationRecord{
			{Provider: "aws", Service: "ec2", ResourceType: "m5.large", Region: "us-east-1", Count: 1, UpfrontCost: 500, Selected: true},
		},
	}
	store.SavePurchaseExecutionFn = func(ctx context.Context, e *config.PurchaseExecution) error {
		f.saveCtx = ctx
		if deadline, ok := ctx.Deadline(); ok {
			f.saveRemaining = time.Until(deadline)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		f.saved = append(f.saved, e.Status)
		return nil
	}
	store.On("SavePurchaseHistory", mock.Anything, mock.Anything).Run(func(a mock.Arguments) {
		f.history++
		f.histCtx = a.Get(0).(context.Context)
		if deadline, ok := f.histCtx.Deadline(); ok {
			f.historyRemaining = time.Until(deadline)
		}
	}).Return(nil)
	email := allowFailedNotification(new(MockEmailSender))
	assertMocksOnCleanup(t, f.svc, store, factory, prov, stsMock, email)
	email.On("SendPurchaseConfirmation", mock.Anything, mock.Anything).Return(nil)
	stsMock.On("GetCallerIdentity", mock.Anything, mock.Anything).Return(&stsOut, nil)
	factory.On("CreateAndValidateProvider", mock.Anything, "aws", mock.Anything).Return(prov, nil)
	prov.On("GetServiceClient", mock.Anything, common.ServiceEC2, "us-east-1").Return(f.svc, nil)
	f.manager = &Manager{config: store, email: email, stsClient: stsMock, providerFactory: factory, dashboardURL: "https://d.example.com"}
	return f
}

// A run longer than the terminal save budget must still give the save its
// full budget, and each provider call gets its own per-rec budget rather than
// a share of one. The budgets are scaled down (production: 30s each, with 16s
// calls) so the test takes about 2.5s instead of 32s; the production values
// are pinned with literal durations in the ExpiredCallerDeadline test below.
func TestExecuteAndFinalize_SlowRunGetsFreshTerminalSaveBudget(t *testing.T) {
	const (
		budget   = 2 * time.Second         // terminal save and per-rec cap
		callTime = 1200 * time.Millisecond // each call fits its cap; two exceed the save budget
		// The root save deadline is execDeadline+budget (#1672), so the
		// execution budget is scaled down too; the run ends well inside it.
		execTimeout = 10 * time.Second
	)
	t.Setenv("CUDLY_MAX_ACCOUNT_PARALLELISM", "1")
	f := newDetachFixture(t)
	f.manager.budgets = purchaseBudgets{execTimeout: execTimeout, terminalSave: budget, perRec: budget}
	f.exec.Recommendations = append(f.exec.Recommendations, f.exec.Recommendations[0])
	f.exec.Recommendations[1].ResourceType = "m5.xlarge"
	var active atomic.Int32
	var overlapped atomic.Bool
	var providerCanceled atomic.Bool
	f.svc.On("PurchaseCommitment", mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			if active.Add(1) != 1 {
				overlapped.Store(true)
			}
			defer active.Add(-1)
			ctx := args.Get(0).(context.Context)
			timer := time.NewTimer(callTime)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				providerCanceled.Store(true)
			}
		}).Return(common.PurchaseResult{Success: true, CommitmentID: "ri-slow"}, nil).Twice()
	started := time.Now()
	err := f.manager.executeAndFinalize(context.Background(), f.exec)
	assert.Greater(t, time.Since(started), budget)
	assert.False(t, overlapped.Load())
	assert.False(t, providerCanceled.Load(), "provider call must fit its own budget")
	f.svc.AssertNumberOfCalls(t, "PurchaseCommitment", 2)
	assert.Equal(t, 2, f.history)
	require.NoError(t, err)
	assert.Equal(t, []string{"completed"}, f.saved)
	assert.Greater(t, f.saveRemaining, budget-time.Second)
	assert.LessOrEqual(t, f.saveRemaining, execTimeout+budget)
}

var stsOut = sts.GetCallerIdentityOutput{Account: aws.String("123456789012")}

// A committed purchase must remain auditable after request cancellation.
func TestExecuteAndFinalize_ClientDisconnectMidPurchase_StillRecorded(t *testing.T) {
	f := newDetachFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.svc.On("PurchaseCommitment", mock.Anything, mock.Anything, mock.Anything).
		Run(func(mock.Arguments) { cancel() }).
		Return(common.PurchaseResult{Success: true, CommitmentID: "ri-1"}, nil).Once()

	err := f.manager.executeAndFinalize(ctx, f.exec)

	require.NoError(t, err)
	f.svc.AssertNumberOfCalls(t, "PurchaseCommitment", 1)
	assert.Equal(t, []string{"completed"}, f.saved)
	assert.Equal(t, 1, f.history)
}

// Test B: a caller ctx whose deadline already passed (30s request timeout)
// must not reach the provider or the save; both get their own bounded budget.
func TestExecuteAndFinalize_ExpiredCallerDeadline_UsesOwnBudgets(t *testing.T) {
	f := newDetachFixture(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	var provDeadline time.Time
	var provContextErr error
	f.svc.On("PurchaseCommitment", mock.Anything, mock.Anything, mock.Anything).
		Run(func(a mock.Arguments) {
			c := a.Get(0).(context.Context)
			provContextErr = c.Err()
			provDeadline, _ = c.Deadline()
		}).
		Return(common.PurchaseResult{Success: true, CommitmentID: "ri-2"}, nil).Once()

	require.NoError(t, f.manager.executeAndFinalize(ctx, f.exec))
	require.NoError(t, provContextErr)

	// per-rec cap (30s) still bounds the provider call inside the 3m30s run budget.
	assert.WithinDuration(t, time.Now(), provDeadline, 30*time.Second)
	assert.Greater(t, time.Until(provDeadline), 29*time.Second)
	_, ok := f.saveCtx.Deadline()
	require.True(t, ok, "terminal save needs a deadline")
	// Literal durations on purpose: comparing against the constants would
	// pass whatever their values are.
	// The root save ends at the run deadline plus the 30s save budget (#1672),
	// so a run that finishes at once has almost 3m30s + 30s left.
	assert.LessOrEqual(t, f.saveRemaining, 4*time.Minute)
	assert.Greater(t, f.saveRemaining, 3*time.Minute+59*time.Second)
	// SavePurchaseHistory runs on a context detached from the run: it ends
	// half the save budget (15s) after the 3m30s run deadline.
	_, ok = f.histCtx.Deadline()
	require.True(t, ok, "history save needs a deadline")
	assert.LessOrEqual(t, f.historyRemaining, 3*time.Minute+45*time.Second)
	assert.Greater(t, f.historyRemaining, 3*time.Minute+44*time.Second)
	assert.Equal(t, []string{"completed"}, f.saved)
}

// A run that hits its budget right after a provider purchase must still
// record the purchase and send the confirmation: both honor a dead context
// like a real store and mail client do, so they only succeed when detached.
func TestExecuteAndFinalize_RunBudgetExpiredAfterPurchase_HistoryAndEmailStillWritten(t *testing.T) {
	f := newDetachFixture(t)
	f.manager.budgets = purchaseBudgets{execTimeout: 200 * time.Millisecond, terminalSave: 4 * time.Second, perRec: 4 * time.Second}
	store := f.manager.config.(*MockConfigStore)
	mailer := f.manager.email.(*MockEmailSender)
	store.ExpectedCalls = slices.DeleteFunc(store.ExpectedCalls, func(c *mock.Call) bool { return c.Method == "SavePurchaseHistory" })
	mailer.ExpectedCalls = slices.DeleteFunc(mailer.ExpectedCalls, func(c *mock.Call) bool { return c.Method == "SendPurchaseConfirmation" })
	live := mock.MatchedBy(func(c context.Context) bool { return c.Err() == nil })
	var saved, mailed atomic.Int32
	store.On("SavePurchaseHistory", live, mock.Anything).Run(func(mock.Arguments) { saved.Add(1) }).Return(nil).Once()
	store.On("SavePurchaseHistory", mock.Anything, mock.Anything).Return(context.DeadlineExceeded).Maybe()
	mailer.On("SendPurchaseConfirmation", live, mock.Anything).Run(func(mock.Arguments) { mailed.Add(1) }).Return(nil).Once()
	mailer.On("SendPurchaseConfirmation", mock.Anything, mock.Anything).Return(context.DeadlineExceeded).Maybe()
	f.svc.On("PurchaseCommitment", mock.Anything, mock.Anything, mock.Anything).
		Run(func(mock.Arguments) { time.Sleep(400 * time.Millisecond) }).
		Return(common.PurchaseResult{Success: true, CommitmentID: "ri-late"}, nil).Once()

	require.NoError(t, f.manager.executeAndFinalize(context.Background(), f.exec))

	assert.Equal(t, int32(1), saved.Load(), "history row of a bought commitment must be written")
	assert.Equal(t, int32(1), mailed.Load(), "confirmation must be sent")
	assert.Equal(t, []string{"completed"}, f.saved)
	for _, r := range f.exec.Recommendations {
		assert.True(t, r.Purchased)
	}
}

// Test C: a failed purchase with a canceled caller still persists "failed".
func TestExecuteAndFinalize_ProviderErrorWithCanceledCaller_PersistsFailed(t *testing.T) {
	f := newDetachFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	f.svc.On("PurchaseCommitment", mock.Anything, mock.Anything, mock.Anything).
		Run(func(mock.Arguments) { cancel() }).
		Return(common.PurchaseResult{}, errors.New("provider rejected")).Once()
	// Nothing bought: the fixture's history and confirmation stubs stay unused.
	optionalCalls(&f.manager.config.(*MockConfigStore).Mock, "SavePurchaseHistory")
	optionalCalls(&f.manager.email.(*MockEmailSender).Mock, "SendPurchaseConfirmation")

	err := f.manager.executeAndFinalize(ctx, f.exec)

	require.Error(t, err)
	assert.NotErrorIs(t, err, config.ErrAuditLoss)
	assert.Equal(t, []string{"failed"}, f.saved)
}

type ctxKey struct{}

// The detached context must keep the run's values (request IDs, tracing).
func TestDetachedPostPurchaseCtx_KeepsValuesDropsCancel(t *testing.T) {
	m := &Manager{}
	parent, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "run-1"))
	cancel()

	ctx, release := m.detachedPostPurchaseCtx(parent)
	defer release()

	assert.Equal(t, "run-1", ctx.Value(ctxKey{}))
	require.NoError(t, ctx.Err())
	_, ok := ctx.Deadline()
	assert.True(t, ok)
}

func TestEnoughTimeFor(t *testing.T) {
	assert.True(t, enoughTimeFor(context.Background(), time.Hour), "no deadline means enough time")

	long, cancelLong := context.WithTimeout(context.Background(), time.Hour)
	defer cancelLong()
	assert.True(t, enoughTimeFor(long, time.Minute))

	short, cancelShort := context.WithTimeout(context.Background(), time.Second)
	defer cancelShort()
	assert.False(t, enoughTimeFor(short, time.Minute))
}

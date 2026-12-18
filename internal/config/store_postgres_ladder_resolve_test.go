package config

import (
	"context"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/ladder"
	"github.com/google/uuid"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The chain-node allowlist fails closed: a live status or one added later is
// not resolvable (the status CHECK keeps such rows out of the database tests).
func TestLadderResolvableNodeStatus(t *testing.T) {
	t.Parallel()
	for _, s := range []string{StatusFailed, StatusCanceled, StatusExpired, StatusCompleted, StatusPartiallyCompleted} {
		assert.True(t, ladderResolvableNodeStatus(s), s)
	}
	for _, s := range []string{"pending", "notified", "scheduled", "approved", "running", "", "future-status"} {
		assert.False(t, ladderResolvableNodeStatus(s), s)
	}
}

// lastChange comes back from Postgres truncated to microseconds; a check
// stamped with the change's own instant must not count as after it.
func TestValidateLadderUnverifiedFail_CheckedAtTheChangeIsRefused(t *testing.T) {
	t.Parallel()
	change := time.Date(2026, 10, 23, 1, 2, 3, 456789123, time.UTC)
	req := LadderResolveFailed{
		Acknowledge: true,
		Check:       &LadderCloudCheck{AccountID: "acct-1", Region: "us-east-1", Service: "ec2", CheckedAt: change},
		Now:         change.Add(time.Hour),
		StaleAfter:  time.Minute,
	}
	lastChange := change.Truncate(time.Microsecond)

	require.ErrorIs(t, validateLadderUnverifiedFail(req, "ec2", []string{"acct-1"}, lastChange), ErrLadderResolveInvalid)

	req.Check.CheckedAt = change.Add(time.Minute)
	require.NoError(t, validateLadderUnverifiedFail(req, "ec2", []string{"acct-1"}, lastChange))
}

func TestResolveLadderTrancheFailed_RollsUpRunAfterCommit(t *testing.T) {
	t.Parallel()
	pool, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer pool.Close()
	store := &PostgresStore{db: pool}

	trancheID := uuid.NewString()
	execID := uuid.NewString()
	acctID := uuid.NewString()
	runID := uuid.NewString()
	now := time.Now().UTC()

	pool.ExpectBegin()
	pool.ExpectQuery(`SELECT execution_id FROM ladder_tranches WHERE id = \$1 AND status = 'fired' FOR UPDATE`).
		WithArgs(trancheID).
		WillReturnRows(pgxmock.NewRows([]string{"execution_id"}).AddRow(&execID))
	pool.ExpectQuery(`SELECT execution_id::text, status, no_submission, retry_execution_id::text, scheduled_execution_at, created_at, updated_at`).
		WithArgs(execID).
		WillReturnRows(pgxmock.NewRows([]string{"execution_id", "status", "no_submission", "retry_execution_id", "scheduled_execution_at", "created_at", "updated_at"}).
			AddRow(execID, StatusFailed, true, nil, nil, now, now))
	pool.ExpectQuery(`SELECT execution_id::text, status, no_submission, retry_execution_id::text, scheduled_execution_at, created_at, updated_at`).
		WithArgs(execID).
		WillReturnRows(pgxmock.NewRows([]string{"execution_id", "status", "no_submission", "retry_execution_id", "scheduled_execution_at", "created_at", "updated_at"}).
			AddRow(execID, StatusFailed, true, nil, nil, now, now))
	pool.ExpectQuery(`SELECT t\.layer_type, c\.cloud_account_id::text, COALESCE\(a\.external_id, ''\), t\.run_id`).
		WithArgs(trancheID).
		WillReturnRows(pgxmock.NewRows([]string{"layer_type", "account", "external", "run_id"}).
			AddRow("compute-sp", acctID, "123456789012", &runID))
	pool.ExpectExec(`UPDATE ladder_tranches`).
		WithArgs(trancheID, string(ladder.TrancheStatusFired), string(ladder.TrancheStatusFailed), `operator:failed:proven: reason="verified unsent"`).
		WillReturnResult(pgxmock.NewResult("UPDATE", 1))
	pool.ExpectCommit()

	pool.ExpectQuery(`SELECT status, COUNT\(\*\) FROM ladder_tranches`).
		WithArgs(runID).
		WillReturnRows(pgxmock.NewRows([]string{"status", "count"}).AddRow("failed", 1))
	pool.ExpectQuery(`UPDATE ladder_runs`).
		WithArgs(runID, string(ladder.RunStatusFailed), []string{string(ladder.RunStatusPlanned)}).
		WillReturnRows(ladderRunMockRows(runID, nil, now, ladder.RunStatusFailed))

	res, err := store.ResolveLadderTrancheFailed(context.Background(), LadderResolveFailed{
		TrancheID:    trancheID,
		AccountID:    acctID,
		StatusReason: `operator:failed:proven: reason="verified unsent"`,
	})
	require.NoError(t, err)
	require.Equal(t, "failed", res.Status)
	require.NoError(t, pool.ExpectationsWereMet())
}

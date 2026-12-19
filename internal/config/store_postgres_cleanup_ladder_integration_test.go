//go:build integration

package config

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestPostgresStoreDB_CleanupOldExecutions_KeepsExecutionOfFiredTranche covers
// the stranded-tranche bug: ladder_tranches.execution_id is ON DELETE SET NULL,
// and a fired tranche with a NULL execution_id can neither be resolved
// (LockLadderTrancheChainTx answers not-fired) nor reconciled. The sweep must
// therefore keep every aged execution a fired tranche still names, and only
// those. Fail-before: both fired-tranche rows are deleted and their
// execution_id is NULL.
func TestPostgresStoreDB_CleanupOldExecutions_KeepsExecutionOfFiredTranche(t *testing.T) {
	ctx := context.Background()
	store := setupLadderStore(ctx, t)
	cfgID := seedLadderConfig(ctx, t, store)

	insertOld := func(status string) string {
		var id string
		require.NoError(t, store.db.QueryRow(ctx, `
			INSERT INTO purchase_executions (status, scheduled_date, updated_at)
			VALUES ($1, NOW() - INTERVAL '90 days', NOW() - INTERVAL '90 days')
			RETURNING execution_id::text`, status).Scan(&id))
		return id
	}
	insertTranche := func(status, execID string) string {
		var id string
		require.NoError(t, store.db.QueryRow(ctx, `
			INSERT INTO ladder_tranches(config_id,layer_type,amount_usd_hr,term,payment_option,scheduled_date,status,execution_id,settled_at)
			VALUES ($1,'compute-sp',1,'1yr','no-upfront',NOW() - INTERVAL '90 days',$2::text,$3,CASE WHEN $2::text = 'completed' THEN NOW() END)
			RETURNING id::text`, cfgID, status, execID).Scan(&id))
		return id
	}
	exists := func(execID string) bool {
		var n int
		require.NoError(t, store.db.QueryRow(ctx, `SELECT count(*) FROM purchase_executions WHERE execution_id = $1`, execID).Scan(&n))
		return n == 1
	}

	firedCompleted, firedCanceled := insertOld("completed"), insertOld("canceled")
	unreferenced := insertOld("completed")
	// Tranches in a settled status no longer need their execution row.
	doneExec, failedExec, canceledExec := insertOld("completed"), insertOld("canceled"), insertOld("completed")

	firedTranche := insertTranche("fired", firedCompleted)
	insertTranche("fired", firedCanceled)
	insertTranche("completed", doneExec)
	insertTranche("failed", failedExec)
	insertTranche("canceled", canceledExec)

	deleted, err := store.CleanupOldExecutions(ctx, 30)
	require.NoError(t, err)
	require.EqualValues(t, 4, deleted, "unreferenced row and the three settled-tranche rows go")
	require.True(t, exists(firedCompleted), "completed execution of a fired tranche is kept")
	require.True(t, exists(firedCanceled), "canceled execution of a fired tranche is kept")
	require.False(t, exists(unreferenced))
	require.False(t, exists(doneExec))
	require.False(t, exists(failedExec))
	require.False(t, exists(canceledExec))

	// A repeat sweep skips the same rows and deletes nothing.
	deleted, err = store.CleanupOldExecutions(ctx, 30)
	require.NoError(t, err)
	require.Zero(t, deleted)

	var got *string
	require.NoError(t, store.db.QueryRow(ctx, `SELECT execution_id::text FROM ladder_tranches WHERE id = $1`, firedTranche).Scan(&got))
	require.NotNil(t, got, "the fired tranche keeps its execution_id")
	require.Equal(t, firedCompleted, *got)

	tx, err := store.db.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	chain, err := store.LockLadderTrancheChainTx(ctx, tx, firedTranche)
	require.NoError(t, err, "the fired tranche must still be resolvable")
	require.Equal(t, firedCompleted, chain[0].ExecutionID)
}

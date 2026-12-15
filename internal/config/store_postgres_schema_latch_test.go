package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/ladder"
	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func expectVersionRow(mock pgxmock.PgxPoolIface, version int, dirty bool) {
	mock.ExpectQuery(`SELECT version, dirty FROM schema_migrations`).
		WillReturnRows(pgxmock.NewRows([]string{"version", "dirty"}).AddRow(version, dirty))
}

// Before migrations 000177 and 000179 land in prod, their columns are omitted;
// dirty/older reads re-check, and clean reads latch once per store.
func TestSchemaGates_FamilyAndTerminalAt(t *testing.T) {
	t.Parallel()
	mock := newMock(t)
	store := &PostgresStore{db: mock}
	ctx := context.Background()
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	poll := func(sql string) {
		mock.ExpectQuery(sql).WithArgs(anyArgs(5)...).WillReturnRows(pgxmock.NewRows([]string{"account_id"}))
		_, err := store.ListMarketplaceListingsToPoll(ctx)
		require.NoError(t, err)
	}
	fired := func(sql string) {
		mock.ExpectQuery(sql).WithArgs(anyArgs(3)...).WillReturnRows(pgxmock.NewRows([]string{"id"}))
		_, err := store.ListFiredLadderTranches(ctx, nil, 1)
		require.NoError(t, err)
	}
	due := func(sql string) {
		mock.ExpectQuery(sql).WithArgs(anyArgs(9)...).WillReturnRows(pgxmock.NewRows([]string{"id"}))
		_, err := store.ListDueLadderTranches(ctx, "cfg-1", now, 5, []ladder.LayerType{ladder.LayerConvertibleRI})
		require.NoError(t, err)
	}
	netting := func(sql string, pre177 bool) {
		if pre177 {
			expectVersionRow(mock, 176, false)
		}
		mock.ExpectQuery(sql).WithArgs(anyArgs(4)...).WillReturnRows(pgxmock.NewRows([]string{"id"}))
		_, err := store.inFlightLadderRows(ctx, mock, false, "cfg-1", now)
		require.NoError(t, err)
		if pre177 {
			expectVersionRow(mock, 176, false)
		}
		mock.ExpectQuery(sql).WithArgs(anyArgs(2)...).WillReturnRows(pgxmock.NewRows([]string{"id"}))
		_, err = store.settledLadderRows(ctx, mock, false, "cfg-1", now)
		require.NoError(t, err)
	}
	timeline := func(sql string) {
		mock.ExpectQuery(sql).WithArgs(anyArgs(4)...).WillReturnRows(
			pgxmock.NewRows([]string{"count", "sum", "page", "scope"}).
				AddRow(int64(0), "0.000000", []byte("[]"), []byte("[]")))
		_, err := store.ListLadderTimeline(ctx, "acct-1", "aws", nil)
		require.NoError(t, err)
	}

	pre179 := strings.NewReplacer("s.terminal_at", "NULL::timestamptz", "terminal_at", "NULL::timestamptz").Replace(marketplaceListingsToPollSQL)
	assert.NotContains(t, pre179, "terminal_at")

	expectVersionRow(mock, 176, false)
	fired(`commitment_rate, '' AS family`)
	expectVersionRow(mock, 176, false)
	due(`commitment_rate, '' AS family,`)
	netting(`commitment_rate,'' AS family FROM ladder_tranches`, true)
	expectVersionRow(mock, 176, false)
	timeline(`t\.created_at, '' AS family`)

	expectVersionRow(mock, 178, false)
	poll(`NULL::timestamptz IS NULL OR NULL::timestamptz >=`)
	expectVersionRow(mock, 179, true)
	poll(`NULL::timestamptz IS NULL`)
	expectVersionRow(mock, 179, false)
	poll(`s\.terminal_at IS NULL`)

	// No further version reads across any gated path.
	poll(`s\.terminal_at IS NULL`)
	fired(`commitment_rate, family`)
	due(`commitment_rate, family,`)
	netting(`commitment_rate,family FROM ladder_tranches`, false)
	timeline(`t\.created_at, t\.family`)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestLadderTxSchemaGates_BeforeFamilyColumn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	mock := newMock(t)
	store := &PostgresStore{db: poolQueryForbidden{PgxPoolIface: mock, t: t}}
	tranche := LadderTrancheDB{ID: "t1", AmountUSDHr: 1}

	// Dirty 177 omits family when empty and uses tx rather than pool.
	mock.ExpectBegin()
	expectVersionRow(mock, 177, true)
	mock.ExpectExec(`settled_at, amount_basis, commitment_rate, created_at`).WithArgs(anyArgs(13)...).
		WillReturnResult(pgxmock.NewResult("INSERT", 1))
	mock.ExpectCommit()
	require.NoError(t, store.SaveLadderTranches(ctx, []LadderTrancheDB{tranche}))

	// Dirty 177 refuses non-empty family before any row is inserted.
	mock.ExpectBegin()
	expectVersionRow(mock, 177, true)
	mock.ExpectRollback()
	err := store.SaveLadderTranches(ctx, []LadderTrancheDB{tranche, {ID: "t2", AmountUSDHr: 1, Family: "m5"}})
	assert.ErrorContains(t, err, "family")
	assert.NotErrorIs(t, err, pgx.ErrNoRows)

	// Invalid ID fails before touching schema_migrations.
	mock.ExpectBegin()
	mock.ExpectRollback()
	assert.ErrorContains(t, store.SaveLadderTranches(ctx, []LadderTrancheDB{{AmountUSDHr: 1}}), "empty ID")

	// SaveLadderRunWithTranches and ClaimDueLadderTranches also gate on tx.
	cfgID := "cfg-1"
	run := &LadderRunDB{ID: "r1", ConfigID: &cfgID, StartedAt: now, Status: ladder.RunStatusPlanned}
	mock.ExpectBegin()
	mock.ExpectQuery(`INSERT INTO ladder_runs`).WithArgs(anyArgs(20)...).
		WillReturnRows(pgxmock.NewRows([]string{
			"id", "config_id", "started_at", "completed_at", "status", "mode", "cadence",
			"baseline_usd_hr", "target_usd_hr", "existing_usd_hr", "gap_usd_hr",
			"plan", "total_hourly_commit", "total_upfront_cost", "estimated_savings",
			"approval_token_hash", "approval_token_expires_at",
			"approved_by", "canceled_by", "fire_at", "created_at", "updated_at",
		}).AddRow("r1", &cfgID, now, nil, ladder.RunStatusPlanned, nil, nil, nil, nil, nil, nil, []byte("{}"), 0.0, 0.0, 0.0, nil, nil, nil, nil, nil, now, now))
	mock.ExpectExec(`UPDATE ladder_tranches`).WithArgs(anyArgs(4)...).WillReturnResult(pgxmock.NewResult("UPDATE", 0))
	expectVersionRow(mock, 176, false)
	mock.ExpectExec(`settled_at, amount_basis, commitment_rate, created_at`).WithArgs(anyArgs(13)...).
		WillReturnResult(pgxmock.NewResult("INSERT", 1))
	mock.ExpectCommit()
	_, err = store.SaveLadderRunWithTranches(ctx, run, []LadderTrancheDB{tranche})
	require.NoError(t, err)

	mock.ExpectBegin()
	expectVersionRow(mock, 176, false)
	mock.ExpectQuery(`commitment_rate, '' AS family,`).WithArgs(anyArgs(10)...).WillReturnRows(pgxmock.NewRows([]string{"id"}))
	mock.ExpectCommit()
	require.NoError(t, store.WithTx(ctx, func(tx pgx.Tx) error {
		_, _, txErr := store.selectDueLadderTranchesTx(ctx, tx, cfgID, now, 5, LadderClaimFilter{Layers: []ladder.LayerType{ladder.LayerConvertibleRI}, CeilingMicros: 1_000_000})
		return txErr
	}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestFamilyAndTerminalAtMigrationVersionsNameTheMigrationFiles(t *testing.T) {
	t.Parallel()
	for v, suffix := range map[int]string{
		familyMigrationVersion:           "ladder_tranches_family.up.sql",
		terminalAtMigrationVersion:       "marketplace_listing_terminal_at.up.sql",
		quantityOverrideMigrationVersion: "purchase_execution_quantity_override.up.sql",
	} {
		name := fmt.Sprintf("%06d_%s", v, suffix)
		_, err := os.Stat(filepath.Join("..", "database", "postgres", "migrations", name))
		require.NoError(t, err, "%s missing for migration version %d", name, v)
	}
}

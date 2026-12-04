package config

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ladderConfigCols = []string{
	"id", "cloud_account_id", "provider", "enabled", "mode", "cadence",
	"target_coverage", "buffer_fraction", "baseline_percentile",
	"lookback_days", "buffer_utilization_threshold",
	"max_hourly_commit_per_run", "max_actions_per_run",
	"ramp_schedule", "created_at", "updated_at",
}

func mockLadderConfigRow(now time.Time) *pgxmock.Rows {
	capVal := 1.0
	return pgxmock.NewRows(ladderConfigCols).AddRow(
		"cfg-1", "acct-1", "aws", true, "auto_approve", "daily",
		80.0, 0.1, 5, 30, 90.0, &capVal, 10,
		[]byte(`{"steps":[{"after_days":0,"fraction":1.0}]}`), now, now,
	)
}

func TestPGXMock_LadderConfigAndCeilingTx(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	cfg := &LadderConfigDB{
		ID:             "cfg-1",
		CloudAccountID: "acct-1",
		Provider:       "aws",
		Enabled:        true,
		Mode:           "auto_approve",
		Cadence:        "daily",
		RampSchedule:   json.RawMessage(`{"steps":[{"after_days":0,"fraction":1.0}]}`),
	}
	want := 10.0

	t.Run("rolls back config upsert when ceiling update fails", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO ladder_configs`).WithArgs(anyArgsCfg(14)...).WillReturnRows(mockLadderConfigRow(now))
		mock.ExpectQuery(`SELECT version, dirty FROM schema_migrations`).
			WillReturnRows(pgxmock.NewRows([]string{"version", "dirty"}).AddRow(sweepCeilingMigrationVersion, false))
		mock.ExpectExec(`UPDATE ladder_configs SET max_hourly_commit_per_sweep`).
			WithArgs("cfg-1", pgxmock.AnyArg()).WillReturnError(errors.New("db error"))
		mock.ExpectRollback()

		store := storeWith(mock)
		err := store.WithTx(context.Background(), func(tx pgx.Tx) error {
			saved, err := store.UpsertLadderConfigTx(context.Background(), tx, cfg)
			if err != nil {
				return err
			}
			return store.SetLadderSweepCeilingTx(context.Background(), tx, saved.ID, &want)
		})
		require.Error(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("rolls back config upsert when schema is unmigrated", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO ladder_configs`).WithArgs(anyArgsCfg(14)...).WillReturnRows(mockLadderConfigRow(now))
		mock.ExpectQuery(`SELECT version, dirty FROM schema_migrations`).
			WillReturnRows(pgxmock.NewRows([]string{"version", "dirty"}).AddRow(sweepCeilingMigrationVersion-1, false))
		mock.ExpectRollback()

		store := storeWith(mock)
		err := store.WithTx(context.Background(), func(tx pgx.Tx) error {
			saved, err := store.UpsertLadderConfigTx(context.Background(), tx, cfg)
			if err != nil {
				return err
			}
			return store.SetLadderSweepCeilingTx(context.Background(), tx, saved.ID, &want)
		})
		require.ErrorIs(t, err, ErrLadderCeilingUnavailable)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("commits both writes in one transaction on success", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		mock.ExpectBegin()
		mock.ExpectQuery(`INSERT INTO ladder_configs`).WithArgs(anyArgsCfg(14)...).WillReturnRows(mockLadderConfigRow(now))
		mock.ExpectQuery(`SELECT version, dirty FROM schema_migrations`).
			WillReturnRows(pgxmock.NewRows([]string{"version", "dirty"}).AddRow(sweepCeilingMigrationVersion, false))
		mock.ExpectExec(`UPDATE ladder_configs SET max_hourly_commit_per_sweep`).
			WithArgs("cfg-1", pgxmock.AnyArg()).WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectCommit()

		store := storeWith(mock)
		err := store.WithTx(context.Background(), func(tx pgx.Tx) error {
			saved, err := store.UpsertLadderConfigTx(context.Background(), tx, cfg)
			if err != nil {
				return err
			}
			return store.SetLadderSweepCeilingTx(context.Background(), tx, saved.ID, &want)
		})
		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

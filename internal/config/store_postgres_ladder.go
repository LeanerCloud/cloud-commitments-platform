package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/ladder"
)

// ==========================================
// LADDER CONFIG STORE METHODS
// ==========================================

// GetLadderConfigs returns the ladder_configs rows, newest first, capped at
// MaxListLimit like the package's other list reads (#120). There is one row
// per (cloud_account_id, provider), so the cap is only reached with more
// than a thousand account/provider pairs.
// Returns an empty slice (not nil) when no rows exist.
func (s *PostgresStore) GetLadderConfigs(ctx context.Context) ([]LadderConfigDB, error) {
	query := `
		SELECT id, cloud_account_id, provider, enabled, mode, cadence,
		       target_coverage, buffer_fraction, baseline_percentile,
		       lookback_days, buffer_utilization_threshold,
		       max_hourly_commit_per_run, max_actions_per_run,
		       ramp_schedule, created_at, updated_at
		FROM ladder_configs
		ORDER BY created_at DESC, id
		LIMIT $1
	`
	rows, err := s.db.Query(ctx, query, MaxListLimit)
	if err != nil {
		return nil, fmt.Errorf("failed to query ladder_configs: %w", err)
	}
	defer rows.Close()

	var configs []LadderConfigDB
	for rows.Next() {
		cfg, err := scanLadderConfig(rows)
		if err != nil {
			return nil, fmt.Errorf("failed to scan ladder_config row: %w", err)
		}
		configs = append(configs, cfg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating ladder_config rows: %w", err)
	}
	if configs == nil {
		configs = []LadderConfigDB{}
	}
	return configs, nil
}

// GetLadderConfig returns the ladder_config row for the given
// (cloud_account_id, provider) pair. Returns (nil, nil) when no row exists.
func (s *PostgresStore) GetLadderConfig(ctx context.Context, cloudAccountID, provider string) (*LadderConfigDB, error) {
	query := `
		SELECT id, cloud_account_id, provider, enabled, mode, cadence,
		       target_coverage, buffer_fraction, baseline_percentile,
		       lookback_days, buffer_utilization_threshold,
		       max_hourly_commit_per_run, max_actions_per_run,
		       ramp_schedule, created_at, updated_at
		FROM ladder_configs
		WHERE cloud_account_id = $1 AND provider = $2
	`
	row := s.db.QueryRow(ctx, query, cloudAccountID, provider)
	cfg, err := scanLadderConfig(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get ladder_config for account=%s provider=%s: %w", cloudAccountID, provider, err)
	}
	return &cfg, nil
}

// UpsertLadderConfig inserts or updates the per-account ladder configuration.
// The upsert key is (cloud_account_id, provider). If ID is empty a new UUID
// is generated; existing rows retain their original id and created_at.
//
// Validate() must be called by the API handler before this method; the store
// does not re-validate to avoid duplicating error messages.
func (s *PostgresStore) UpsertLadderConfig(ctx context.Context, cfg *LadderConfigDB) (*LadderConfigDB, error) {
	return upsertLadderConfigWith(ctx, s.db, cfg)
}

// UpsertLadderConfigTx inserts or updates the per-account ladder configuration
// within the caller's transaction.
func (s *PostgresStore) UpsertLadderConfigTx(ctx context.Context, tx pgx.Tx, cfg *LadderConfigDB) (*LadderConfigDB, error) {
	return upsertLadderConfigWith(ctx, tx, cfg)
}

func upsertLadderConfigWith(ctx context.Context, q rowQuerier, cfg *LadderConfigDB) (*LadderConfigDB, error) {
	if cfg.ID == "" {
		cfg.ID = uuid.New().String()
	}

	rampJSON, err := marshalRampSchedule(cfg.RampSchedule)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal ramp_schedule: %w", err)
	}

	query := `
		INSERT INTO ladder_configs (
			id, cloud_account_id, provider, enabled, mode, cadence,
			target_coverage, buffer_fraction, baseline_percentile,
			lookback_days, buffer_utilization_threshold,
			max_hourly_commit_per_run, max_actions_per_run,
			ramp_schedule, created_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, NOW(), NOW())
		ON CONFLICT (cloud_account_id, provider) DO UPDATE SET
			enabled                      = $4,
			mode                         = $5,
			cadence                      = $6,
			target_coverage              = $7,
			buffer_fraction              = $8,
			baseline_percentile          = $9,
			lookback_days                = $10,
			buffer_utilization_threshold = $11,
			max_hourly_commit_per_run    = $12,
			max_actions_per_run          = $13,
			ramp_schedule                = $14,
			updated_at                   = NOW()
		RETURNING id, cloud_account_id, provider, enabled, mode, cadence,
		          target_coverage, buffer_fraction, baseline_percentile,
		          lookback_days, buffer_utilization_threshold,
		          max_hourly_commit_per_run, max_actions_per_run,
		          ramp_schedule, created_at, updated_at
	`

	row := q.QueryRow(ctx, query,
		cfg.ID,
		cfg.CloudAccountID,
		cfg.Provider,
		cfg.Enabled,
		cfg.Mode,
		cfg.Cadence,
		cfg.TargetCoverage,
		cfg.BufferFraction,
		cfg.BaselinePercentile,
		cfg.LookbackDays,
		cfg.BufferUtilizationThreshold,
		cfg.MaxHourlyCommitPerRun,
		cfg.MaxActionsPerRun,
		rampJSON,
	)
	result, err := scanLadderConfig(row)
	if err != nil {
		return nil, fmt.Errorf("failed to upsert ladder_config for account=%s provider=%s: %w",
			cfg.CloudAccountID, cfg.Provider, err)
	}
	return &result, nil
}

// scanLadderConfig scans a single ladder_configs row from either a pgx.Row
// or pgx.Rows. Both types satisfy the scannable interface (declared in
// store_postgres_registrations.go). This helper exists to avoid duplicating
// the 16-column scan logic.
func scanLadderConfig(row scannable) (LadderConfigDB, error) {
	var cfg LadderConfigDB
	var rampJSON []byte
	var createdAt, updatedAt time.Time

	err := row.Scan(
		&cfg.ID,
		&cfg.CloudAccountID,
		&cfg.Provider,
		&cfg.Enabled,
		&cfg.Mode,
		&cfg.Cadence,
		&cfg.TargetCoverage,
		&cfg.BufferFraction,
		&cfg.BaselinePercentile,
		&cfg.LookbackDays,
		&cfg.BufferUtilizationThreshold,
		&cfg.MaxHourlyCommitPerRun,
		&cfg.MaxActionsPerRun,
		&rampJSON,
		&createdAt,
		&updatedAt,
	)
	if err != nil {
		return LadderConfigDB{}, err
	}
	cfg.CreatedAt = createdAt
	cfg.UpdatedAt = updatedAt
	cfg.RampSchedule = json.RawMessage(rampJSON)
	return cfg, nil
}

// ==========================================
// LADDER RUN / TRANCHE STORE METHODS
// ==========================================

// insertLadderTranchesTx inserts every tranche within the given transaction.
// Each tranche must carry a non-empty ID; duplicate IDs are rejected at the DB
// PRIMARY KEY constraint. Shared by SaveLadderTranches and
// SaveLadderRunWithTranches so both go through identical insert logic.
type preparedLadderTranche struct {
	tr     *LadderTrancheDB
	rate   *string
	amount string
}

func prepareLadderTranches(tranches []LadderTrancheDB) ([]preparedLadderTranche, error) {
	prepared := make([]preparedLadderTranche, len(tranches))
	for i := range tranches {
		tr := &tranches[i]
		if tr.ID == "" {
			return nil, fmt.Errorf("ladder_tranche at index %d has an empty ID; every tranche must carry a unique non-empty ID", i)
		}
		rate, err := trancheCommitmentRate(tr)
		if err != nil {
			return nil, fmt.Errorf("ladder_tranche %s: %w", tr.ID, err)
		}
		amount, err := ladderAmountText(tr.AmountUSDHr)
		if err != nil {
			return nil, fmt.Errorf("ladder_tranche %s: %w", tr.ID, err)
		}
		prepared[i] = preparedLadderTranche{tr: tr, rate: rate, amount: amount}
	}
	return prepared, nil
}

func (s *PostgresStore) insertLadderTranchesTx(ctx context.Context, tx pgx.Tx, tranches []LadderTrancheDB) error {
	if len(tranches) == 0 {
		return nil
	}
	prepared, err := prepareLadderTranches(tranches)
	if err != nil {
		return err
	}
	hasFamily, err := s.migrationApplied(ctx, tx, familyMigrationVersion)
	if err != nil {
		return err
	}
	for _, p := range prepared {
		if !hasFamily && p.tr.Family != "" {
			return fmt.Errorf("ladder_tranche %s: family %q cannot be stored until migration %d is applied", p.tr.ID, p.tr.Family, familyMigrationVersion)
		}
	}
	for _, p := range prepared {
		tr := p.tr
		column, value := "", ""
		args := []any{
			tr.ID,
			tr.ConfigID,
			tr.RunID,
			string(tr.LayerType),
			p.amount,
			string(tr.Term),
			string(tr.PaymentOption),
			tr.ScheduledDate,
			string(tr.Status),
			tr.ExecutionID,
			tr.SettledAt,
			tr.AmountBasis,
			p.rate,
		}
		if hasFamily {
			column, value, args = ", family", ", $14", append(args, tr.Family)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO ladder_tranches (
				id, config_id, run_id, layer_type, amount_usd_hr,
				term, payment_option, scheduled_date, status, execution_id,
				settled_at, amount_basis, commitment_rate`+column+`, created_at
			) VALUES ($1, $2, $3, $4, $5::numeric, $6, $7, $8, $9, $10, $11, $12, $13`+value+`, NOW())
		`, args...)
		if err != nil {
			return fmt.Errorf("failed to insert ladder_tranche id=%s run_id=%v: %w", tr.ID, tr.RunID, err)
		}
	}
	return nil
}

// cancelOverdueLadderTranchesTx marks the config's scheduled tranches that have
// outlived LadderFireGrace as canceled: scheduled_date <= ladderGraceCutoff(asOf),
// the exact complement of the netting bound in inFlightLadderRows.
// Rows already linked to an execution are left alone. It runs before the new
// run's tranches are inserted, so those are never touched. Returns the distinct
// run IDs whose tranches were canceled so callers can roll up those runs after
// the transaction commits. A nil configID has nothing to scope to and is a no-op.
func cancelOverdueLadderTranchesTx(ctx context.Context, tx pgx.Tx, configID *string, asOf time.Time) ([]string, error) {
	if configID == nil {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `
		WITH canceled AS (
			UPDATE ladder_tranches
			SET status = $1, status_reason = 'expired'
			WHERE config_id = $2
			  AND status = $3
			  AND execution_id IS NULL
			  AND scheduled_date <= $4
			RETURNING run_id
		)
		SELECT DISTINCT run_id::text FROM canceled WHERE run_id IS NOT NULL ORDER BY 1
	`, string(ladder.TrancheStatusCanceled), *configID, string(ladder.TrancheStatusScheduled), ladderGraceCutoff(asOf))
	if err != nil {
		return nil, fmt.Errorf("failed to cancel overdue ladder_tranches config_id=%s: %w", *configID, err)
	}
	defer rows.Close()
	var runIDs []string
	for rows.Next() {
		var runID string
		if err := rows.Scan(&runID); err != nil {
			return nil, fmt.Errorf("failed to scan overdue canceled run_id config_id=%s: %w", *configID, err)
		}
		runIDs = append(runIDs, runID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read overdue canceled run_ids config_id=%s: %w", *configID, err)
	}
	return runIDs, nil
}

// SaveLadderTranches inserts a batch of ladder_tranches rows within a
// single transaction. Each tranche must carry a non-empty ID; duplicate
// IDs are rejected at the DB UNIQUE PRIMARY KEY constraint. An empty
// slice is a no-op.
func (s *PostgresStore) SaveLadderTranches(ctx context.Context, tranches []LadderTrancheDB) error {
	if len(tranches) == 0 {
		return nil
	}
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		return s.insertLadderTranchesTx(ctx, tx, tranches)
	})
}

// SaveLadderRunWithTranches inserts the ladder_runs row AND its ladder_tranches
// rows in ONE transaction. If any tranche insert fails, the whole transaction
// (including the run row) is rolled back, so a run is never persisted without
// its tranches. This prevents a status=planned run with zero tranches, which
// the cadence self-gate (keyed on any run's started_at) would otherwise use to
// suppress the retry for the full cadence window. Scheduled tranches of the
// same config that are past LadderFireGrace at run.StartedAt are canceled in
// the same transaction, so expired rows are swept at each persisted run. If run.ID is empty a fresh
// UUID is generated. Returns the persisted run row.
func (s *PostgresStore) SaveLadderRunWithTranches(ctx context.Context, run *LadderRunDB, tranches []LadderTrancheDB) (*LadderRunDB, error) {
	if run.ID == "" {
		run.ID = uuid.New().String()
	}
	var result LadderRunDB
	var canceledRuns []string
	err := s.WithTx(ctx, func(tx pgx.Tx) error {
		saved, runs, err := s.insertLadderRunWithTranchesTx(ctx, tx, run, tranches)
		if err != nil {
			return err
		}
		result = *saved
		canceledRuns = runs
		return nil
	})
	if err != nil {
		return nil, err
	}
	rollUpLadderRunsBestEffort(ctx, s, "ladder_save_overdue", canceledRuns)
	return &result, nil
}

// insertLadderRunWithTranchesTx is the shared write half of
// SaveLadderRunWithTranches and PlanAndSaveLadderRun: run row, overdue sweep,
// then the new tranches. run.ID must be set.
func (s *PostgresStore) insertLadderRunWithTranchesTx(ctx context.Context, tx pgx.Tx, run *LadderRunDB, tranches []LadderTrancheDB) (*LadderRunDB, []string, error) {
	row := tx.QueryRow(ctx, ladderRunInsertQuery, ladderRunInsertArgs(run, ladderRunPlanJSON(run))...)
	scanned, err := scanLadderRun(row)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to insert ladder_run id=%s: %w", run.ID, err)
	}
	canceledRuns, err := cancelOverdueLadderTranchesTx(ctx, tx, run.ConfigID, run.StartedAt)
	if err != nil {
		return nil, nil, err
	}
	if err := s.insertLadderTranchesTx(ctx, tx, tranches); err != nil {
		return nil, nil, err
	}
	return &scanned, canceledRuns, nil
}

// LatestLadderRunStartedAt returns the maximum started_at for the given
// config_id, or nil when no run has been recorded yet. Drives the per-cadence
// self-gate in handleLadderRun (Q6).
func (s *PostgresStore) LatestLadderRunStartedAt(ctx context.Context, configID string) (*time.Time, error) {
	query := `SELECT MAX(started_at) FROM ladder_runs WHERE config_id = $1`
	var ts *time.Time
	err := s.db.QueryRow(ctx, query, configID).Scan(&ts)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to get latest ladder_run started_at for config_id=%s: %w", configID, err)
	}
	return ts, nil
}

// LatestLadderRunID returns the id of the run with the latest started_at for
// the config, or an error wrapping ErrNotFound when it has no run. Ties break
// on created_at then id so the answer is deterministic.
func (s *PostgresStore) LatestLadderRunID(ctx context.Context, configID string) (string, error) {
	query := `SELECT id FROM ladder_runs WHERE config_id = $1
		ORDER BY started_at DESC, created_at DESC, id DESC LIMIT 1`
	var id string
	if err := s.db.QueryRow(ctx, query, configID).Scan(&id); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("no ladder_run for config_id=%s: %w", configID, ErrNotFound)
		}
		return "", fmt.Errorf("failed to get latest ladder_run id for config_id=%s: %w", configID, err)
	}
	return id, nil
}

// TransitionLadderRunStatus atomically transitions a ladder_runs row from
// one of fromStatuses to toStatus via a CAS UPDATE. Returns the updated row
// on success, or (nil, nil) when zero rows are affected (race lost or
// unexpected current status). A hard DB error is returned as a non-nil error.
// A transition to RunStatusCanceled is refused with
// ErrLadderRunCancelViaTransition: cancels go through CancelLadderRun, which
// stamps cancelled_by in the same UPDATE.
func (s *PostgresStore) TransitionLadderRunStatus(ctx context.Context, id string, fromStatuses []ladder.RunStatus, toStatus ladder.RunStatus) (*LadderRunDB, error) {
	if toStatus == ladder.RunStatusCanceled {
		return nil, ErrLadderRunCancelViaTransition
	}
	// Typed public signature; the stringly-typed shape stays at the DB boundary.
	from := ladderRunStatusStrings(fromStatuses)
	query := `
		UPDATE ladder_runs
		SET status = $2, updated_at = NOW()
		WHERE id = $1 AND status = ANY($3)
		RETURNING id, config_id, started_at, completed_at, status, mode, cadence,
		          baseline_usd_hr, target_usd_hr, existing_usd_hr, gap_usd_hr,
		          plan, total_hourly_commit, total_upfront_cost, estimated_savings,
		          approval_token_hash, approval_token_expires_at,
		          approved_by, cancelled_by, fire_at,
		          created_at, updated_at
	`
	row := s.db.QueryRow(ctx, query, id, string(toStatus), from)
	result, err := scanLadderRun(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil // CAS race lost
		}
		return nil, fmt.Errorf("failed to transition ladder_run id=%s to status=%s: %w", id, toStatus, err)
	}
	return &result, nil
}

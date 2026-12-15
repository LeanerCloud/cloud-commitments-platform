package config

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// settlementMigrationVersion is the migration that adds the outcome-settlement
// columns to purchase_executions (issue #999).
const settlementMigrationVersion = 155

// amountBasisMigrationVersion is the migration that adds
// purchase_history.amount_basis (issue #669). It mirrors the file
// 000172_purchase_history_amount_basis in internal/database/postgres/migrations.
const amountBasisMigrationVersion = 172

// planTermMigrationVersion is the migration that adds
// global_config.experimental_gcp_plan_term (#858). It mirrors the file
// 000173_experimental_gcp_plan_term in internal/database/postgres/migrations.
const planTermMigrationVersion = 173

// directResolveMigrationVersion is the migration that adds the resolution
// columns to ri_exchange_direct_executions (#1836). It mirrors
// directResolutionMigration in internal/database/postgres/migrations.
const directResolveMigrationVersion = 163

// readoptMigrationVersion is the migration that adds
// purchase_executions.approval_readopted_at (#1785). It mirrors the file
// 000164_purchase_executions_approval_readopted_at in internal/database/postgres/migrations.
const readoptMigrationVersion = 164

// sweepCeilingMigrationVersion is the migration that adds
// ladder_configs.max_hourly_commit_per_sweep (#70). It mirrors the file
// 000165_ladder_configs_sweep_ceiling in internal/database/postgres/migrations.
const sweepCeilingMigrationVersion = 165

// familyMigrationVersion adds ladder_tranches.family.
const familyMigrationVersion = 177

// terminalAtMigrationVersion adds the marketplace listing terminal_at columns.
const terminalAtMigrationVersion = 179

// quantityOverrideMigrationVersion adds purchase_executions.quantity_override (T33).
const quantityOverrideMigrationVersion = 180

// ErrQuantityOverrideNotReady is returned when a caller tries to persist a
// non-nil quantity_override audit payload before migration 000180 is applied.
var ErrQuantityOverrideNotReady = errors.New("quantity override audit cannot be persisted until migration 000180 is applied")

// ReadoptMaxExpiredAge bounds how long after expiry an unapproved plan-step
// root may be re-armed. updated_at is the expiry time because nothing writes an
// expired row afterwards; a future writer that bumps it only widens the window.
const ReadoptMaxExpiredAge = 30 * 24 * time.Hour

// ErrLadderCeilingUnavailable: the sweep-ceiling migration is not applied yet.
var ErrLadderCeilingUnavailable = errors.New("the ladder sweep ceiling is not available until the database migration is applied")

// ErrReadoptNotReady: the re-adoption migration is not applied yet.
var ErrReadoptNotReady = errors.New("re-arming an expired plan step is not available until the database migration is applied")

// rowQuerier is satisfied by both the store's connection and a pgx.Tx, so a
// schema check can run inside the caller's transaction.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// readSchemaVersion returns the applied migration version and its dirty flag.
// found is false when schema_migrations has no row (nothing applied yet).
func readSchemaVersion(ctx context.Context, q rowQuerier) (version int, dirty, found bool, err error) {
	err = q.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, fmt.Errorf("read schema version: %w", err)
	}
	return version, dirty, true, nil
}

// settlementSchemaReady reports whether the settlement columns exist. main
// deploys on merge while prod migrations are applied separately, so the code
// must run against a schema without them: the retry link and the managed
// delete guard fall back to their pre-settlement queries, and settling is
// refused (ErrExecutionSettleNotReady). A later version means the columns
// exist even if that later migration is dirty; at exactly this version a
// dirty flag means it may not have finished.
func (s *PostgresStore) settlementSchemaReady(ctx context.Context, q rowQuerier) (bool, error) {
	return s.migrationApplied(ctx, q, settlementMigrationVersion)
}

// readAndLatchSchemaVersion latches clean versions monotonically for the store's
// life; errors, an empty table, and dirty versions are never remembered.
func (s *PostgresStore) readAndLatchSchemaVersion(ctx context.Context, q rowQuerier) (version int, dirty, found bool, err error) {
	version, dirty, found, err = readSchemaVersion(ctx, q)
	if err == nil && found && !dirty {
		for {
			cur := s.cleanVersion.Load()
			if int64(version) <= cur || s.cleanVersion.CompareAndSwap(cur, int64(version)) {
				break
			}
		}
	}
	return version, dirty, found, err
}

// migrationApplied reports whether migration v is applied and finished.
func (s *PostgresStore) migrationApplied(ctx context.Context, q rowQuerier, v int) (bool, error) {
	if s.cleanVersion.Load() >= int64(v) {
		return true, nil
	}
	version, dirty, found, err := s.readAndLatchSchemaVersion(ctx, q)
	if err != nil || !found {
		return false, err
	}
	return version > v || (version == v && !dirty), nil
}

// AmountBasisSchemaReady reports whether purchase_history.amount_basis exists,
// for readers outside this package that run their own purchase_history SQL.
func AmountBasisSchemaReady(ctx context.Context, q rowQuerier) (bool, error) {
	return new(PostgresStore).migrationApplied(ctx, q, amountBasisMigrationVersion)
}

// amountBasisNotMigrated selects NULL in place of the column on a schema
// without it, so every purchase_history reader keeps one column list.
const amountBasisNotMigrated = "NULL::text AS amount_basis"

// amountBasisColumn returns the amount_basis select expression. main deploys
// before prod migrations are applied, so below amountBasisMigrationVersion
// the column reads as NULL.
func (s *PostgresStore) amountBasisColumn(ctx context.Context) (string, error) {
	return s.amountBasisColumnOn(ctx, s.db)
}

// amountBasisColumnOn is amountBasisColumn on the caller's connection or
// transaction.
func (s *PostgresStore) amountBasisColumnOn(ctx context.Context, q rowQuerier) (string, error) {
	ready, err := s.migrationApplied(ctx, q, amountBasisMigrationVersion)
	if err != nil {
		return "", err
	}
	if !ready {
		return amountBasisNotMigrated, nil
	}
	return "amount_basis", nil
}

// familyNotMigrated stands in for the column's own default.
const familyNotMigrated = "'' AS family"

// familyColumn returns the ladder_tranches.family select expression.
func (s *PostgresStore) familyColumn(ctx context.Context, q rowQuerier) (string, error) {
	ready, err := s.migrationApplied(ctx, q, familyMigrationVersion)
	if err != nil {
		return "", err
	}
	if !ready {
		return familyNotMigrated, nil
	}
	return "family", nil
}

// directResolveSchemaReady reports whether the direct-exchange resolution
// columns exist. Same N-1 rule as settlementSchemaReady: until migration 163 is
// applied the guard and finalize drop their resolved_at references and the
// list, get and resolve paths answer ErrRIExchangeDirectResolveNotReady.
func (s *PostgresStore) directResolveSchemaReady(ctx context.Context, q rowQuerier) (bool, error) {
	return s.migrationApplied(ctx, q, directResolveMigrationVersion)
}

// requireDirectResolveSchema fails with ErrRIExchangeDirectResolveNotReady
// while the resolution columns are missing.
func (s *PostgresStore) requireDirectResolveSchema(ctx context.Context, q rowQuerier) error {
	ready, err := s.directResolveSchemaReady(ctx, q)
	if err != nil {
		return err
	}
	if !ready {
		return ErrRIExchangeDirectResolveNotReady
	}
	return nil
}

// readoptSchemaReady reports whether approval_readopted_at exists. Same N-1
// rule as settlementSchemaReady: until migration 164 is applied the list
// returns nothing and the CAS answers ErrReadoptNotReady.
func (s *PostgresStore) readoptSchemaReady(ctx context.Context, q rowQuerier) (bool, error) {
	return s.migrationApplied(ctx, q, readoptMigrationVersion)
}

// sweepCeilingSchemaReady reports whether max_hourly_commit_per_sweep exists.
// Same N-1 rule as settlementSchemaReady. A plain read is used instead of
// catching SQLSTATE 42703 because a failed statement would abort the caller's
// transaction.
func (s *PostgresStore) sweepCeilingSchemaReady(ctx context.Context, q rowQuerier) (bool, error) {
	return s.migrationApplied(ctx, q, sweepCeilingMigrationVersion)
}

// quantityOverrideNotMigrated stands in for purchase_executions.quantity_override
// on a schema below quantityOverrideMigrationVersion so every reader keeps one
// column list.
const quantityOverrideNotMigrated = "NULL::jsonb AS quantity_override"

// quantityOverrideColumn returns the purchase_executions.quantity_override
// select expression for the current schema version.
func (s *PostgresStore) quantityOverrideColumn(ctx context.Context, q rowQuerier) (string, error) {
	ready, err := s.migrationApplied(ctx, q, quantityOverrideMigrationVersion)
	if err != nil {
		return "", err
	}
	if !ready {
		return quantityOverrideNotMigrated, nil
	}
	return "quantity_override", nil
}

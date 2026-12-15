//go:build integration
// +build integration

package migrations_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/database/postgres/migrations"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/database/postgres/testhelpers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const migration180Version = 180

// TestMigration180_PurchaseExecutionQuantityOverride verifies migration 000180:
// up adds nullable JSONB column quantity_override to purchase_executions,
// existing rows read NULL, JSONB payloads round-trip, and down drops the column.
func TestMigration180_PurchaseExecutionQuantityOverride(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Dedicated container: this test steps schema_migrations down to prev, up
	// to 180, and back down to prev, which would interfere with shared databases.
	container := testhelpers.RequirePostgresContainer(ctx, t)
	defer container.Cleanup(ctx)
	pool := container.DB.Pool()
	migrationsPath := getMigrationsPath()

	prev := previousMigrationVersion(t, migration180Version)
	require.NoError(t, migrations.MigrateToVersion(ctx, pool, migrationsPath, prev))

	_, err := pool.Exec(ctx, `
		INSERT INTO purchase_executions (execution_id, status, step_number, scheduled_date, recommendations)
		VALUES ('00000000-0000-4000-8000-000000000180', 'pending', 0, NOW(), '[]'::jsonb)
	`)
	require.NoError(t, err)

	require.NoError(t, migrations.MigrateToVersion(ctx, pool, migrationsPath, migration180Version))

	var existing []byte
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT quantity_override FROM purchase_executions WHERE execution_id = '00000000-0000-4000-8000-000000000180'`,
	).Scan(&existing))
	assert.Nil(t, existing)

	payload, err := json.Marshal(map[string]any{
		"overridden_by": "buyer@example.com",
		"phrase":        "buy 8 instead of 5",
		"items":         []map[string]any{{"key": "aws||ec2|us-east-1|m5.large||1|all-upfront||||", "recommended": 5, "requested": 8}},
	})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO purchase_executions (execution_id, status, step_number, scheduled_date, recommendations, quantity_override)
		VALUES ('00000000-0000-4000-8000-000000000181', 'pending', 0, NOW(), '[]'::jsonb, $1)
	`, payload)
	require.NoError(t, err)

	var got []byte
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT quantity_override FROM purchase_executions WHERE execution_id = '00000000-0000-4000-8000-000000000181'`,
	).Scan(&got))
	assert.JSONEq(t, string(payload), string(got))

	require.NoError(t, migrations.MigrateToVersion(ctx, pool, migrationsPath, prev))
	var columns int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'purchase_executions' AND column_name = 'quantity_override'
	`).Scan(&columns))
	assert.Zero(t, columns)
}

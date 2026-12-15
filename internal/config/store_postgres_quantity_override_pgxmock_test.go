package config

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPGXMock_QuantityOverride_RoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	override := &QuantityOverride{
		OverriddenAt: now,
		OverriddenBy: "buyer@example.com",
		Phrase:       "buy 8 instead of 5",
		Items: []QuantityOverrideItem{
			{
				Key:         "aws||ec2|us-east-1|m5.large||1|all-upfront||||",
				Description: "aws/ec2 us-east-1 m5.large engine=\"\" term=1 payment=all-upfront account=",
				Recommended: 5,
				Requested:   8,
			},
		},
	}
	overrideJSON, err := json.Marshal(override)
	require.NoError(t, err)

	t.Run("save non-nil quantity_override stamps JSONB write-once in same tx", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		store := storeWithQuantityOverride(mock)

		mock.ExpectBegin()
		mock.ExpectExec(`(?s)INSERT INTO purchase_executions.*VALUES.*\$30\).*ON CONFLICT \(execution_id\) DO UPDATE SET`).
			WithArgs(anyArgsCfg(30)...).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectExec(`(?s)UPDATE purchase_executions.*SET quantity_override = \$2.*WHERE execution_id = \$1 AND quantity_override IS NULL`).
			WithArgs("exec-qo-1", overrideJSON).
			WillReturnResult(pgxmock.NewResult("UPDATE", 1))
		mock.ExpectCommit()

		err := store.SavePurchaseExecution(ctx, &PurchaseExecution{
			ExecutionID:      "exec-qo-1",
			Status:           "pending",
			ScheduledDate:    now,
			Recommendations:  []RecommendationRecord{},
			TotalUpfrontCost: 8000,
			EstimatedSavings: 1600,
			Source:           "cudly-web",
			IdempotencyKey:   "idem-qo-1",
			QuantityOverride: override,
		})
		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("save nil quantity_override omits quantity_override column", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		store := storeWithQuantityOverride(mock)

		mock.ExpectBegin()
		mock.ExpectExec(`(?s)INSERT INTO purchase_executions.*first_dispatch_at\s*\)\s*VALUES.*\$30\)`).
			WithArgs(anyArgsCfg(30)...).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectCommit()

		err := store.SavePurchaseExecution(ctx, &PurchaseExecution{
			ExecutionID:      "exec-qo-nil",
			Status:           "pending",
			ScheduledDate:    now,
			Recommendations:  []RecommendationRecord{},
			TotalUpfrontCost: 5000,
			EstimatedSavings: 1000,
			Source:           "cudly-web",
			IdempotencyKey:   "idem-qo-nil",
		})
		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("scan nil and non-nil quantity_override", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		store := storeWithQuantityOverride(mock)

		rowWithOverride := stuckExecRow("exec-qo-1", "pending", now)
		rowWithOverride[len(rowWithOverride)-1] = overrideJSON
		rowWithoutOverride := stuckExecRow("exec-qo-2", "pending", now)

		rows := pgxmock.NewRows(stuckExecCols()).
			AddRow(rowWithOverride...).
			AddRow(rowWithoutOverride...)
		mock.ExpectQuery(`SELECT.*quantity_override.*FROM purchase_executions`).
			WithArgs(pgxmock.AnyArg(), pgxmock.AnyArg()).
			WillReturnRows(rows)

		execs, err := store.GetPlannedExecutions(ctx, []string{"pending"}, 10)
		require.NoError(t, err)
		require.Len(t, execs, 2)
		require.NotNil(t, execs[0].QuantityOverride)
		assert.Equal(t, override, execs[0].QuantityOverride)
		assert.Nil(t, execs[1].QuantityOverride)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestMarshalUnmarshalQuantityOverride_MalformedReturnsError(t *testing.T) {
	t.Parallel()
	var dst *QuantityOverride
	require.NoError(t, unmarshalQuantityOverride(nil, &dst))
	assert.Nil(t, dst)

	err := unmarshalQuantityOverride([]byte("{bad-json"), &dst)
	require.Error(t, err)
	assert.Nil(t, dst)
}

func TestPGXMock_QuantityOverride_PreMigration180(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	t.Run("select projects NULL::jsonb AS quantity_override below 180", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		store := storeWith(mock)

		expectVersionRow(mock, 179, false)
		rows := pgxmock.NewRows(stuckExecCols()).AddRow(stuckExecRow("exec-pre180", "pending", now)...)
		mock.ExpectQuery(`SELECT.*NULL::jsonb AS quantity_override.*FROM purchase_executions`).
			WithArgs("exec-pre180").
			WillReturnRows(rows)

		exec, err := store.GetExecutionByID(ctx, "exec-pre180")
		require.NoError(t, err)
		assert.Equal(t, "exec-pre180", exec.ExecutionID)
		assert.Nil(t, exec.QuantityOverride)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("save nil quantity_override omits column below 180", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		store := storeWith(mock)

		mock.ExpectBegin()
		mock.ExpectExec(`(?s)INSERT INTO purchase_executions.*first_dispatch_at\s*\)\s*VALUES.*\$30\)`).
			WithArgs(anyArgsCfg(30)...).
			WillReturnResult(pgxmock.NewResult("INSERT", 1))
		mock.ExpectCommit()

		err := store.SavePurchaseExecution(ctx, &PurchaseExecution{
			ExecutionID:     "exec-pre180-nil",
			Status:          "pending",
			ScheduledDate:   now,
			Recommendations: []RecommendationRecord{},
		})
		require.NoError(t, err)
		assert.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("save non-nil quantity_override fails loudly below 180", func(t *testing.T) {
		t.Parallel()
		mock := newMock(t)
		store := storeWith(mock)

		mock.ExpectBegin()
		expectVersionRow(mock, 179, false)
		mock.ExpectRollback()

		err := store.SavePurchaseExecution(ctx, &PurchaseExecution{
			ExecutionID:     "exec-pre180-nonnil",
			Status:          "pending",
			ScheduledDate:   now,
			Recommendations: []RecommendationRecord{},
			QuantityOverride: &QuantityOverride{
				OverriddenAt: now,
				OverriddenBy: "buyer@example.com",
				Phrase:       "buy 8 instead of 5",
			},
		})
		require.ErrorIs(t, err, ErrQuantityOverrideNotReady)
		assert.NoError(t, mock.ExpectationsWereMet())
	})
}

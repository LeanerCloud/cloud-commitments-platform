package config

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/ladder"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var allLadderTrancheStatuses = []ladder.TrancheStatus{
	ladder.TrancheStatusScheduled, ladder.TrancheStatusFired, ladder.TrancheStatusCompleted,
	ladder.TrancheStatusCanceled, ladder.TrancheStatusFailed,
}

// Pure unit test (no database): the edge table is the whole state machine.
func TestLadderTrancheEdges_OnlyDocumentedTransitionsAreLegal(t *testing.T) {
	t.Parallel()
	legal := map[[2]ladder.TrancheStatus]bool{
		{ladder.TrancheStatusScheduled, ladder.TrancheStatusFired}:    true,
		{ladder.TrancheStatusScheduled, ladder.TrancheStatusCanceled}: true,
		{ladder.TrancheStatusFired, ladder.TrancheStatusCompleted}:    true,
		{ladder.TrancheStatusFired, ladder.TrancheStatusFailed}:       true,
	}
	for _, from := range allLadderTrancheStatuses {
		for _, to := range allLadderTrancheStatuses {
			err := validateLadderTrancheEdge(from, to)
			if legal[[2]ladder.TrancheStatus{from, to}] {
				assert.NoError(t, err, "%s -> %s", from, to)
			} else {
				assert.Error(t, err, "%s -> %s must be illegal", from, to)
			}
		}
	}
}

// Illegal edges and the claim-only edge fail before any SQL runs, so a nil DB
// proves no query was attempted.
func TestTransitionLadderTranche_RejectsIllegalEdgesWithoutQuerying(t *testing.T) {
	t.Parallel()
	s := &PostgresStore{}
	for _, from := range allLadderTrancheStatuses {
		for _, to := range allLadderTrancheStatuses {
			if validateLadderTrancheEdge(from, to) == nil && (from != ladder.TrancheStatusScheduled || to != ladder.TrancheStatusFired) {
				continue
			}
			applied, err := s.TransitionLadderTrancheTx(context.Background(), nil, "id", from, to, "test")
			assert.Error(t, err, "%s -> %s", from, to)
			assert.False(t, applied)
		}
	}
}

func TestLadderGraceCutoff_IsExactComplementOfNettingBound(t *testing.T) {
	t.Parallel()
	asOf := time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, asOf.Add(-24*time.Hour), ladderGraceCutoff(asOf))
}

// A failed or canceled transition without a reason is rejected before any SQL.
func TestTransitionLadderTranche_RequiresReasonForFailedAndCanceled(t *testing.T) {
	t.Parallel()
	s := &PostgresStore{}
	for _, c := range []struct{ from, to ladder.TrancheStatus }{
		{ladder.TrancheStatusFired, ladder.TrancheStatusFailed},
		{ladder.TrancheStatusScheduled, ladder.TrancheStatusCanceled},
	} {
		applied, err := s.TransitionLadderTrancheTx(context.Background(), nil, "id", c.from, c.to, "")
		assert.ErrorContains(t, err, "needs a status reason", "%s -> %s", c.from, c.to)
		assert.False(t, applied)
	}
}

// nonBindingCeilingMicros is a ceiling no fixture reaches (the precision test
// claims rows of 1e8 USD/hr), for tests about other claim predicates.
const nonBindingCeilingMicros = math.MaxInt64

func TestLadderClaimFilter_Validate(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		layers  []ladder.LayerType
		wantErr bool
	}{
		{"nil", nil, true},
		{"empty", []ladder.LayerType{}, true},
		{"unknown", []ladder.LayerType{"compute_sp"}, true},
		{"empty string", []ladder.LayerType{""}, true},
		{"one valid one unknown", []ladder.LayerType{ladder.LayerComputeSP, "x"}, true},
		{"valid one", []ladder.LayerType{ladder.LayerComputeSP}, false},
		{"valid many", []ladder.LayerType{ladder.LayerComputeSP, ladder.LayerEC2InstanceSP}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			err := LadderClaimFilter{Layers: c.layers, CeilingMicros: nonBindingCeilingMicros}.validate()
			if c.wantErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
	assert.ErrorContains(t, LadderClaimFilter{}.validate(), "layer")
}

func TestLadderClaimFilter_ValidateCeiling(t *testing.T) {
	t.Parallel()
	layers := []ladder.LayerType{ladder.LayerComputeSP}
	for _, micros := range []int64{0, -1, math.MinInt64} {
		assert.ErrorContains(t, LadderClaimFilter{Layers: layers, CeilingMicros: micros}.validate(), "ceiling", micros)
	}
	assert.NoError(t, LadderClaimFilter{Layers: layers, CeilingMicros: 1}.validate())
}

// Invalid input fails before the config lock and any SQL, so a nil DB proves
// nothing was attempted and the callback never runs.
func TestClaimDueLadderTranches_ValidatesBeforeSQL(t *testing.T) {
	t.Parallel()
	s := &PostgresStore{}
	create := func(context.Context, pgx.Tx, LadderTrancheDB) (string, error) {
		t.Fatal("create must not run")
		return "", nil
	}
	valid := LadderClaimFilter{Layers: []ladder.LayerType{ladder.LayerComputeSP}, TrancheIDs: []string{"id"}, CeilingMicros: nonBindingCeilingMicros}
	asOf := time.Now()

	_, err := s.ClaimDueLadderTranches(context.Background(), "cfg", asOf, 0, valid, create)
	require.ErrorContains(t, err, "limit must be positive")
	for _, layers := range [][]ladder.LayerType{nil, {}, {"compute_sp"}} {
		claimed, err := s.ClaimDueLadderTranches(context.Background(), "cfg", asOf, 1,
			LadderClaimFilter{Layers: layers, TrancheIDs: valid.TrancheIDs, CeilingMicros: nonBindingCeilingMicros}, create)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "layer")
		assert.Nil(t, claimed)
	}
}

// The wire strings are stored in ladder_tranches and matched by the claim, so
// a rename in the provider module must fail here instead of orphaning rows.
func TestLadderPlanningTerms_WireStrings(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "1yr", string(LadderTerm))
	assert.Equal(t, "no-upfront", string(LadderPayment))
}

// The claim's run-start window and the overdue sweep share this value, so a
// change must be a deliberate edit of both semantics.
func TestLadderClaimPolicy_GracePin(t *testing.T) {
	t.Parallel()
	assert.Equal(t, 24*time.Hour, LadderFireGrace)
}

func ladderRunMockRows(runID string, cfgID *string, at time.Time, status ladder.RunStatus) *pgxmock.Rows {
	return pgxmock.NewRows([]string{
		"id", "config_id", "started_at", "completed_at", "status", "mode", "cadence",
		"baseline_usd_hr", "target_usd_hr", "existing_usd_hr", "gap_usd_hr",
		"plan", "total_hourly_commit", "total_upfront_cost", "estimated_savings",
		"approval_token_hash", "approval_token_expires_at",
		"approved_by", "cancelled_by", "fire_at", "created_at", "updated_at", //nolint:misspell // schema column is cancelled_by
	}).AddRow(runID, cfgID, at, nil, status, nil, nil,
		nil, nil, nil, nil, []byte(`{}`), 0.0, 0.0, 0.0, nil, nil, nil, nil, nil, at, at)
}

func TestRollUpLadderRun_AndOverdueSweepRollup(t *testing.T) {
	t.Parallel()
	t.Run("all completed rolls up to completed; open tranche skips transition", func(t *testing.T) {
		pool, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer pool.Close()
		store := &PostgresStore{db: pool}
		runID := uuid.NewString()

		pool.ExpectQuery(`SELECT status, COUNT\(\*\) FROM ladder_tranches`).
			WithArgs(runID).
			WillReturnRows(pgxmock.NewRows([]string{"status", "count"}).AddRow("completed", 2))
		pool.ExpectQuery(`UPDATE ladder_runs`).
			WithArgs(runID, string(ladder.RunStatusCompleted), []string{string(ladder.RunStatusPlanned)}).
			WillReturnRows(ladderRunMockRows(runID, nil, time.Now(), ladder.RunStatusCompleted))
		require.NoError(t, RollUpLadderRun(context.Background(), store, runID))

		pool.ExpectQuery(`SELECT status, COUNT\(\*\) FROM ladder_tranches`).
			WithArgs(runID).
			WillReturnRows(pgxmock.NewRows([]string{"status", "count"}).AddRow("scheduled", 1).AddRow("canceled", 1))
		require.NoError(t, RollUpLadderRun(context.Background(), store, runID))
		require.NoError(t, pool.ExpectationsWereMet())
	})

	t.Run("SaveLadderRunWithTranches rolls up runs whose overdue tranches were canceled after commit", func(t *testing.T) {
		pool, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer pool.Close()
		store := &PostgresStore{db: pool}
		cfgID := uuid.NewString()
		newRunID := uuid.NewString()
		oldRunID := uuid.NewString()
		now := time.Now().UTC()

		pool.ExpectBegin()
		pool.ExpectQuery(`INSERT INTO ladder_runs`).
			WithArgs(pgxmock.AnyArg(), &cfgID, now, pgxmock.AnyArg(), ladder.RunStatusPlanned,
				pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg(),
				pgxmock.AnyArg(), pgxmock.AnyArg(), 0.0, 0.0, 0.0, pgxmock.AnyArg(), pgxmock.AnyArg(),
				pgxmock.AnyArg(), pgxmock.AnyArg(), pgxmock.AnyArg()).
			WillReturnRows(ladderRunMockRows(newRunID, &cfgID, now, ladder.RunStatusPlanned))
		pool.ExpectQuery(`WITH canceled AS`).
			WithArgs(string(ladder.TrancheStatusCanceled), cfgID, string(ladder.TrancheStatusScheduled), ladderGraceCutoff(now)).
			WillReturnRows(pgxmock.NewRows([]string{"run_id"}).AddRow(oldRunID))
		pool.ExpectCommit()

		pool.ExpectQuery(`SELECT status, COUNT\(\*\) FROM ladder_tranches`).
			WithArgs(oldRunID).
			WillReturnRows(pgxmock.NewRows([]string{"status", "count"}).AddRow("canceled", 1))
		pool.ExpectQuery(`UPDATE ladder_runs`).
			WithArgs(oldRunID, string(ladder.RunStatusFailed), []string{string(ladder.RunStatusPlanned)}).
			WillReturnError(errors.New("transient"))

		saved, err := store.SaveLadderRunWithTranches(context.Background(), &LadderRunDB{
			ID: newRunID, ConfigID: &cfgID, StartedAt: now, Status: ladder.RunStatusPlanned,
		}, nil)
		require.NoError(t, err, "best-effort post-commit rollup failure must not mask the saved run")
		require.Equal(t, newRunID, saved.ID)
		require.NoError(t, pool.ExpectationsWereMet())
	})
}

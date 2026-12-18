package config

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pashagolub/pgxmock/v5"
	"github.com/stretchr/testify/require"
)

// ladderTimelineWholeScope is more rows than the 100-row pages the timeline
// used to return, so a read that still paged would truncate it.
const ladderTimelineWholeScope = 250

func TestLadderTimelineReturnsWholeScopeFromOneStatement(t *testing.T) {
	t.Parallel()
	pool, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer pool.Close()
	store := &PostgresStore{db: pool}
	store.cleanVersion.Store(familyMigrationVersion)
	stamp := time.Now().UTC()
	events := make([]LadderTimelineEvent, ladderTimelineWholeScope)
	for i := range events {
		events[i] = LadderTimelineEvent{ID: uuid.NewString(), CreatedAt: stamp, AmountUSDHr: "0.123456", Revision: int64(i)}
	}
	raw, err := json.Marshal(events)
	require.NoError(t, err)
	scope := []byte(`[["0.123456",null,null]]`)
	pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineQuery)).
		WithArgs("account", "aws", nil, nil).
		WillReturnRows(pgxmock.NewRows([]string{"count", "sum", "page", "scope"}).AddRow(int64(ladderTimelineWholeScope), "30.864000", raw, scope))
	page, err := store.ListLadderTimeline(context.Background(), "account", "aws", nil)
	require.NoError(t, err)
	require.Len(t, page.Events, ladderTimelineWholeScope, "every scoped row comes back from the one statement")
	require.Equal(t, int64(ladderTimelineWholeScope), page.TotalCount)
	require.Equal(t, "30.864000", page.TotalUSDHr)
	require.Equal(t, events[ladderTimelineWholeScope-1].ID, page.Events[ladderTimelineWholeScope-1].ID)
	require.Equal(t, int64(1), page.Events[1].Revision)
	wire, err := json.Marshal(page)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "next_cursor", "the client must never be told to fetch a second page")
	require.NoError(t, pool.ExpectationsWereMet(), "exactly one statement")
}

func TestLadderTimelineQueryFailureIsNotEmpty(t *testing.T) {
	t.Parallel()
	pool, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer pool.Close()
	store := &PostgresStore{db: pool}
	store.cleanVersion.Store(familyMigrationVersion)
	pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineQuery)).
		WithArgs("account", "aws", nil, nil).
		WillReturnError(errors.New("database unavailable"))
	page, err := store.ListLadderTimeline(context.Background(), "account", "aws", nil)
	require.ErrorContains(t, err, "database unavailable")
	require.Nil(t, page)
	require.NoError(t, pool.ExpectationsWereMet())
}

func TestLadderTimelineRunsWholeScopeCursorAndFailure(t *testing.T) {
	t.Parallel()
	pool, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer pool.Close()
	store := &PostgresStore{db: pool}
	stamp := time.Now().UTC()
	runs := make([]LadderTimelineRun, ladderTimelineWholeScope)
	for i := range runs {
		runs[i] = LadderTimelineRun{ID: uuid.NewString(), CreatedAt: stamp}
	}
	raw, err := json.Marshal(runs)
	require.NoError(t, err)
	pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineRunsQuery)).
		WithArgs("account", "aws", nil, nil).
		WillReturnRows(pgxmock.NewRows([]string{"count", "page"}).AddRow(int64(ladderTimelineWholeScope), raw))
	page, err := store.ListLadderTimelineRuns(context.Background(), "account", "aws", nil)
	require.NoError(t, err)
	require.Len(t, page.Runs, ladderTimelineWholeScope)
	wire, err := json.Marshal(page)
	require.NoError(t, err)
	require.NotContains(t, string(wire), "next_cursor")
	// A cursor from the earlier paginated API is still passed through as the bound.
	cursor := &LadderTimelineCursor{CreatedAt: stamp, ID: runs[99].ID}
	pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineRunsQuery)).
		WithArgs("account", "aws", stamp, runs[99].ID).
		WillReturnError(errors.New("database unavailable"))
	page, err = store.ListLadderTimelineRuns(context.Background(), "account", "aws", cursor)
	require.ErrorContains(t, err, "database unavailable")
	require.Nil(t, page)
	require.NoError(t, pool.ExpectationsWereMet())
}

func TestLadderTimelineOnDemandFromOneStatement(t *testing.T) {
	t.Parallel()
	pool, err := pgxmock.NewPool()
	require.NoError(t, err)
	defer pool.Close()
	store := &PostgresStore{db: pool}
	store.cleanVersion.Store(familyMigrationVersion)
	commit := LadderAmountCommitment
	rate := "2/3"
	page := []LadderTimelineEvent{
		{ID: uuid.NewString(), AmountUSDHr: "1.000001", AmountBasis: &commit, CommitmentRate: &rate},
		{ID: uuid.NewString(), AmountUSDHr: "4.000000"},
	}
	raw, err := json.Marshal(page)
	require.NoError(t, err)
	// Two rows of exactly 1.5000015 on-demand: per-row ceilings sum to 3.000004, not the rounded exact sum 3.000003.
	scope := []byte(`[["1.000001","commitment","2/3"],["1.000001","commitment","2/3"],["4.000000",null,null]]`)
	pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineQuery)).
		WithArgs("account", "aws", nil, nil).
		WillReturnRows(pgxmock.NewRows([]string{"count", "sum", "page", "scope"}).AddRow(int64(3), "6.000002", raw, scope))
	got, err := store.ListLadderTimeline(context.Background(), "account", "aws", nil)
	require.NoError(t, err)
	require.Equal(t, "6.000002", got.TotalUSDHr)
	require.Equal(t, "7.000004", got.TotalODUSDHr)
	require.Equal(t, "1.500002", got.Events[0].ODUSDHr)
	require.Equal(t, "1.000001", got.Events[0].AmountUSDHr, "native amount stays native")
	require.Equal(t, "4.000000", got.Events[1].ODUSDHr, "NULL basis is assumed on-demand")
	require.NoError(t, pool.ExpectationsWereMet(), "exactly one statement")
}

func TestLadderTimelineMalformedRateFailsLoud(t *testing.T) {
	t.Parallel()
	for name, scope := range map[string]string{
		"unparseable": `[["1.000000","commitment","abc"]]`,
		"zero":        `[["1.000000","commitment","0"]]`,
		"above one":   `[["1.000000","commitment","3/2"]]`,
		"unknown":     `[["1.000000","mystery",null]]`,
	} {
		t.Run(name, func(t *testing.T) {
			pool, err := pgxmock.NewPool()
			require.NoError(t, err)
			defer pool.Close()
			store := &PostgresStore{db: pool}
			store.cleanVersion.Store(familyMigrationVersion)
			pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineQuery)).
				WithArgs("account", "aws", nil, nil).
				WillReturnRows(pgxmock.NewRows([]string{"count", "sum", "page", "scope"}).AddRow(int64(1), "1.000000", []byte(`[]`), []byte(scope)))
			got, err := store.ListLadderTimeline(context.Background(), "account", "aws", nil)
			require.ErrorIs(t, err, ErrLadderTimelineRate)
			require.Nil(t, got)
		})
	}
}

func TestGetLadderTimelineRun(t *testing.T) {
	t.Parallel()
	runID := uuid.NewString()
	commit := LadderAmountCommitment
	rate := "2/3"
	runRaw, err := json.Marshal(LadderTimelineRun{
		ID:            runID,
		TrancheCounts: LadderTrancheCounts{Scheduled: 1, Completed: 1},
	})
	require.NoError(t, err)
	tranchesRaw, err := json.Marshal([]LadderTimelineEvent{
		{ID: uuid.NewString(), RunID: runID, AmountUSDHr: "1.000001", AmountBasis: &commit, CommitmentRate: &rate},
	})
	require.NoError(t, err)

	t.Run("returns run, counts, scope, and computed od_usd_hr", func(t *testing.T) {
		pool, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer pool.Close()
		store := &PostgresStore{db: pool}
		store.cleanVersion.Store(familyMigrationVersion)
		pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineRunDetailQuery)).
			WithArgs(runID).
			WillReturnRows(pgxmock.NewRows([]string{"account", "provider", "run", "tranches"}).
				AddRow("acct-1", "aws", runRaw, tranchesRaw))

		detail, err := store.GetLadderTimelineRun(context.Background(), runID)
		require.NoError(t, err)
		require.Equal(t, "acct-1", detail.AccountID)
		require.Equal(t, "aws", detail.Provider)
		require.Equal(t, runID, detail.ID)
		require.Equal(t, LadderTrancheCounts{Scheduled: 1, Completed: 1}, detail.TrancheCounts)
		require.Len(t, detail.Tranches, 1)
		require.Equal(t, "1.500002", detail.Tranches[0].ODUSDHr)
		require.NoError(t, pool.ExpectationsWereMet())
	})

	t.Run("missing run returns ErrNotFound", func(t *testing.T) {
		pool, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer pool.Close()
		store := &PostgresStore{db: pool}
		store.cleanVersion.Store(familyMigrationVersion)
		pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineRunDetailQuery)).
			WithArgs(runID).
			WillReturnError(pgx.ErrNoRows)

		detail, err := store.GetLadderTimelineRun(context.Background(), runID)
		require.ErrorIs(t, err, ErrNotFound)
		require.Nil(t, detail)
		require.NoError(t, pool.ExpectationsWereMet())
	})

	t.Run("unreadable commitment rate returns ErrLadderTimelineRate", func(t *testing.T) {
		pool, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer pool.Close()
		store := &PostgresStore{db: pool}
		store.cleanVersion.Store(familyMigrationVersion)
		badRate := "0"
		badTranches, err := json.Marshal([]LadderTimelineEvent{
			{ID: uuid.NewString(), RunID: runID, AmountUSDHr: "1.000000", AmountBasis: &commit, CommitmentRate: &badRate},
		})
		require.NoError(t, err)
		pool.ExpectQuery(regexp.QuoteMeta(ladderTimelineRunDetailQuery)).
			WithArgs(runID).
			WillReturnRows(pgxmock.NewRows([]string{"account", "provider", "run", "tranches"}).
				AddRow("acct-1", "aws", runRaw, badTranches))

		detail, err := store.GetLadderTimelineRun(context.Background(), runID)
		require.ErrorIs(t, err, ErrLadderTimelineRate)
		require.Nil(t, detail)
		require.NoError(t, pool.ExpectationsWereMet())
	})

	t.Run("pre-177 schema substitutes empty family without latching", func(t *testing.T) {
		pool, err := pgxmock.NewPool()
		require.NoError(t, err)
		defer pool.Close()
		store := &PostgresStore{db: pool}
		pre177Query := strings.Replace(ladderTimelineRunDetailQuery, "t.family", familyNotMigrated, 1)
		for range 2 {
			expectVersionRow(pool, 176, false)
			pool.ExpectQuery(regexp.QuoteMeta(pre177Query)).
				WithArgs(runID).
				WillReturnRows(pgxmock.NewRows([]string{"account", "provider", "run", "tranches"}).
					AddRow("acct-1", "aws", runRaw, tranchesRaw))

			detail, getErr := store.GetLadderTimelineRun(context.Background(), runID)
			require.NoError(t, getErr)
			require.Len(t, detail.Tranches, 1)
			require.Empty(t, detail.Tranches[0].Family)
		}
		require.Less(t, store.cleanVersion.Load(), int64(familyMigrationVersion), "pre-177 schema version must not latch past 177")
		require.NoError(t, pool.ExpectationsWereMet())
	})
}

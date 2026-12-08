//go:build integration
// +build integration

package config

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	lineageTestHorizon = 24 * time.Hour
	lineageTestWindow  = 10 * time.Minute
	lineageTestSettle  = 10 * time.Minute
)

var lineageTuple = RedshiftTuple{Region: "us-east-1", NodeType: "ra3.xlplus", Term: 1, Payment: "all-upfront", Count: 2}

// seedLineageRow inserts an execution holding one selected Redshift rec that
// matches lineageTuple, in the given lineage family, status and stamp age.
func seedLineageRow(ctx context.Context, t *testing.T, store *PostgresStore, family, status string, stampAge *time.Duration) *PurchaseExecution {
	t.Helper()
	exec := newNoSubmissionExec(ctx, t, store, status)
	exec.Recommendations = []RecommendationRecord{{
		Provider: "aws", Service: "redshift", Region: lineageTuple.Region, ResourceType: lineageTuple.NodeType,
		Term: lineageTuple.Term, Payment: lineageTuple.Payment, Count: lineageTuple.Count, Selected: true,
	}}
	require.NoError(t, store.SavePurchaseExecution(ctx, exec))
	var stamp *time.Time
	if stampAge != nil {
		ts := time.Now().Add(-*stampAge)
		stamp = &ts
	}
	_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET idempotency_key = $2, first_dispatch_at = $3 WHERE execution_id = $1`,
		exec.ExecutionID, family, stamp)
	require.NoError(t, err)
	return exec
}

func findLineageConflicts(ctx context.Context, t *testing.T, store *PostgresStore, self, family string) []RedshiftLineageConflict {
	t.Helper()
	return findLineageConflictsAt(ctx, t, store, self, family, time.Now())
}

// findLineageConflictsAt runs the query with an explicit dispatch stamp.
func findLineageConflictsAt(ctx context.Context, t *testing.T, store *PostgresStore, self, family string, stamp time.Time) []RedshiftLineageConflict {
	t.Helper()
	var got []RedshiftLineageConflict
	require.NoError(t, store.WithTx(ctx, func(tx pgx.Tx) error {
		var err error
		got, err = store.FindOpenRedshiftLineageConflictsTx(ctx, tx, self, family, []RedshiftTuple{lineageTuple}, nil, lineageTestHorizon, stamp, lineageTestWindow, lineageTestSettle)
		return err
	}))
	return got
}

func ptrDur(d time.Duration) *time.Duration { return &d }

func conflictIDs(cs []RedshiftLineageConflict) []string {
	ids := make([]string, 0, len(cs))
	for _, c := range cs {
		ids = append(ids, c.ExecutionID)
	}
	return ids
}

func TestFindOpenRedshiftLineageConflicts(t *testing.T) {
	ctx := context.Background()
	store := setupLadderStore(ctx, t)
	recent, old := ptrDur(time.Hour), ptrDur(48*time.Hour)
	// Rows of one subtest must not leak into the next: they all share a tuple.
	reset := func(t *testing.T) {
		t.Helper()
		_, err := store.db.Exec(ctx, `DELETE FROM purchase_executions`)
		require.NoError(t, err)
	}

	t.Run("same_family_running_other_row_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-a", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-a:acct", "running", recent)
		got := findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-a")
		require.Len(t, got, 1)
		assert.Equal(t, other.ExecutionID, got[0].ExecutionID)
		assert.True(t, got[0].SameFamily)
		assert.Equal(t, "running", got[0].Status)
		require.NotNil(t, got[0].FirstDispatchAt)
		require.Len(t, got[0].Recommendations, 1)
	})
	t.Run("same_family_self_excluded", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-b", "running", recent)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-b"))
	})
	t.Run("same_family_non_running_excluded", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-c", "running", recent)
		for _, st := range []string{"pending", "approved", "scheduled"} {
			seedLineageRow(ctx, t, store, "fam-c:"+st, st, recent)
		}
		// Old updated_at via a plain INSERT: the trigger overwrites it on UPDATE.
		old := time.Now().Add(-lineageTestSettle - time.Minute)
		for _, st := range []string{"failed", "completed"} {
			_, err := store.db.Exec(ctx, `
				INSERT INTO purchase_executions (status, step_number, scheduled_date, idempotency_key, first_dispatch_at, updated_at, recommendations)
				VALUES ($1, 1, NOW(), $2, $3, $3, $4::jsonb)`, st, "fam-c:"+st, old,
				`[{"provider":"aws","service":"redshift","region":"us-east-1","resource_type":"ra3.xlplus","term":1,"payment":"all-upfront","count":2,"selected":true}]`)
			require.NoError(t, err)
		}
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-c"))
	})
	t.Run("other_family_running_any_stamp_age_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-d", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-d-other", "running", old)
		got := findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-d")
		require.Len(t, got, 1)
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(got))
		assert.False(t, got[0].SameFamily)
	})
	t.Run("other_family_pending_with_stamp_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-e", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-e-other", "pending", recent)
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-e")))
	})
	t.Run("paused_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-f", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-f-other", "paused", recent)
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f")))
	})
	t.Run("approved_and_scheduled_conflict", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-g", "running", recent)
		a := seedLineageRow(ctx, t, store, "fam-g-a", "approved", recent)
		s := seedLineageRow(ctx, t, store, "fam-g-s", "scheduled", recent)
		n := seedLineageRow(ctx, t, store, "fam-g-n", "notified", recent)
		assert.ElementsMatch(t, []string{a.ExecutionID, s.ExecutionID, n.ExecutionID},
			conflictIDs(findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-g")))
	})
	t.Run("stamp_older_than_H_does_not_conflict_when_not_running", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-h", "running", recent)
		seedLineageRow(ctx, t, store, "fam-h-other", "pending", old)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-h"))
	})
	t.Run("row_without_stamp_ignored", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-i", "running", recent)
		seedLineageRow(ctx, t, store, "fam-i-other", "pending", nil)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-i"))
	})
	t.Run("UnstampedRunningRowIsNotAConflict", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-j", "running", recent)
		seedLineageRow(ctx, t, store, "fam-j-other", "running", nil)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-j"))
	})
	t.Run("row_account_null_falls_back_to_rec_account", func(t *testing.T) {
		reset(t)
		a1, a2 := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
		self := seedLineageRow(ctx, t, store, "fam-k", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-k-other", "running", recent)
		_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET recommendations = jsonb_set(recommendations, '{0,cloud_account_id}', to_jsonb($2::text)) WHERE execution_id = $1`, other.ExecutionID, a1)
		require.NoError(t, err)
		find := func(acct string) []RedshiftLineageConflict {
			tp := lineageTuple
			tp.CloudAccountID = &acct
			var got []RedshiftLineageConflict
			require.NoError(t, store.WithTx(ctx, func(tx pgx.Tx) error {
				var e error
				got, e = store.FindOpenRedshiftLineageConflictsTx(ctx, tx, self.ExecutionID, "fam-k", []RedshiftTuple{tp}, nil, lineageTestHorizon, time.Now(), lineageTestWindow, lineageTestSettle)
				return e
			}))
			return got
		}
		assert.Empty(t, find(a2))
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(find(a1)))
	})
	t.Run("null_recommendations_json_does_not_error", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-l", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-l-other", "running", recent)
		_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET recommendations = 'null'::jsonb WHERE execution_id = $1`, other.ExecutionID)
		require.NoError(t, err)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-l"))
	})
	// candidate runs the query for self/family with one tuple and account arg.
	candidate := func(self, family string, tp RedshiftTuple, arg *string) []RedshiftLineageConflict {
		var got []RedshiftLineageConflict
		require.NoError(t, store.WithTx(ctx, func(tx pgx.Tx) error {
			var e error
			got, e = store.FindOpenRedshiftLineageConflictsTx(ctx, tx, self, family, []RedshiftTuple{tp}, arg, lineageTestHorizon, time.Now(), lineageTestWindow, lineageTestSettle)
			return e
		}))
		return got
	}
	setRec := func(t *testing.T, id, expr string, args ...any) {
		t.Helper()
		_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET recommendations = `+expr+` WHERE execution_id = $1`, append([]any{id}, args...)...)
		require.NoError(t, err)
	}

	t.Run("tuple_field_mismatch_does_not_conflict", func(t *testing.T) {
		cases := map[string]func(*RedshiftTuple){
			"region":     func(tp *RedshiftTuple) { tp.Region = "eu-west-1" },
			"node_type":  func(tp *RedshiftTuple) { tp.NodeType = "ra3.4xlarge" },
			"term":       func(tp *RedshiftTuple) { tp.Term = 3 },
			"payment":    func(tp *RedshiftTuple) { tp.Payment = "no-upfront" },
			"count_up":   func(tp *RedshiftTuple) { tp.Count = 3 },
			"count_down": func(tp *RedshiftTuple) { tp.Count = 1 },
		}
		for name, mutate := range cases {
			reset(t)
			self := seedLineageRow(ctx, t, store, "fam-m", "running", recent)
			seedLineageRow(ctx, t, store, "fam-m-other", "running", recent)
			tp := lineageTuple
			mutate(&tp)
			assert.Empty(t, candidate(self.ExecutionID, "fam-m", tp, nil), name)
		}
	})
	t.Run("row_count_3_vs_candidate_2_and_reverse_do_not_conflict", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-n", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-n-other", "running", recent)
		setRec(t, other.ExecutionID, `jsonb_set(recommendations, '{0,count}', '3')`)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-n"))
		tp := lineageTuple
		tp.Count = 3
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(candidate(self.ExecutionID, "fam-n", tp, nil)))
		tp.Count = 4
		assert.Empty(t, candidate(self.ExecutionID, "fam-n", tp, nil))
		setRec(t, other.ExecutionID, `jsonb_set(recommendations, '{0,count}', '2')`)
		tp.Count = 3
		assert.Empty(t, candidate(self.ExecutionID, "fam-n", tp, nil))
	})
	t.Run("unselected_rec_does_not_conflict", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-o", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-o-other", "running", recent)
		setRec(t, other.ExecutionID, `jsonb_set(recommendations, '{0,selected}', 'false')`)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-o"))
	})
	t.Run("provider_and_service_filters", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-p", "running", recent)
		az := seedLineageRow(ctx, t, store, "fam-p-az", "running", recent)
		setRec(t, az.ExecutionID, `jsonb_set(jsonb_set(recommendations, '{0,provider}', '"azure"'), '{0,service}', '"data-warehouse"')`)
		other := seedLineageRow(ctx, t, store, "fam-p-ec2", "running", recent)
		setRec(t, other.ExecutionID, `jsonb_set(recommendations, '{0,service}', '"ec2"')`)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-p"))
		aws := seedLineageRow(ctx, t, store, "fam-p-aws", "running", recent)
		setRec(t, aws.ExecutionID, `jsonb_set(recommendations, '{0,service}', '"data-warehouse"')`)
		assert.Equal(t, []string{aws.ExecutionID}, conflictIDs(findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-p")))
	})
	t.Run("account_matrix", func(t *testing.T) {
		a1, a2 := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
		for _, a := range []string{a1, a2} {
			_, err := store.db.Exec(ctx, `INSERT INTO cloud_accounts (id, name, provider, external_id) VALUES ($1::uuid, $1::text, 'aws', $1::text) ON CONFLICT DO NOTHING`, a)
			require.NoError(t, err)
		}
		// Each of the four slots is nil, a1 or a2. The row account, else the rec
		// account, is compared with the tuple account, else the argument.
		slots := []*string{nil, &a1, &a2}
		eff := func(first, second *string) *string {
			if first != nil {
				return first
			}
			return second
		}
		for _, rowA := range slots {
			for _, recA := range slots {
				for _, tupA := range slots {
					for _, argA := range slots {
						reset(t)
						self := seedLineageRow(ctx, t, store, "fam-q", "running", recent)
						other := seedLineageRow(ctx, t, store, "fam-q-other", "running", recent)
						_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET cloud_account_id = $2 WHERE execution_id = $1`, other.ExecutionID, rowA)
						require.NoError(t, err)
						if recA != nil {
							setRec(t, other.ExecutionID, `jsonb_set(recommendations, '{0,cloud_account_id}', to_jsonb($2::text))`, *recA)
						}
						tp := lineageTuple
						tp.CloudAccountID = tupA
						l, r := eff(rowA, recA), eff(argA, tupA)
						want := l == nil || r == nil || *l == *r
						got := candidate(self.ExecutionID, "fam-q", tp, argA)
						assert.Equal(t, want, len(got) == 1, "row=%v rec=%v tuple=%v arg=%v", rowA, recA, tupA, argA)
					}
				}
			}
		}
	})
	t.Run("non_uuid_rec_account_is_a_wildcard_not_an_error", func(t *testing.T) {
		reset(t)
		a1 := "11111111-1111-1111-1111-111111111111"
		self := seedLineageRow(ctx, t, store, "fam-r", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-r-other", "running", recent)
		setRec(t, other.ExecutionID, `jsonb_set(recommendations, '{0,cloud_account_id}', '"not-a-uuid"')`)
		tp := lineageTuple
		tp.CloudAccountID = &a1
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(candidate(self.ExecutionID, "fam-r", tp, nil)))
	})
	t.Run("candidate_exec_account_beats_rec_account", func(t *testing.T) {
		a1, a2 := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
		for _, a := range []string{a1, a2} {
			_, err := store.db.Exec(ctx, `INSERT INTO cloud_accounts (id, name, provider, external_id) VALUES ($1::uuid, $1::text, 'aws', $1::text) ON CONFLICT DO NOTHING`, a)
			require.NoError(t, err)
		}
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-s", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-s-other", "running", recent)
		_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET cloud_account_id = $2 WHERE execution_id = $1`, other.ExecutionID, a1)
		require.NoError(t, err)
		// The tuple (rec) account differs from the row's, the execution account is the row's.
		tp := lineageTuple
		tp.CloudAccountID = &a2
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(candidate(self.ExecutionID, "fam-s", tp, &a1)))
		// Reverse: the tuple account is the row's, the execution account differs.
		tp.CloudAccountID = &a1
		assert.Empty(t, candidate(self.ExecutionID, "fam-s", tp, &a2))
	})
	t.Run("empty_family_is_rejected", func(t *testing.T) {
		reset(t)
		require.NoError(t, store.WithTx(ctx, func(tx pgx.Tx) error {
			_, err := store.FindOpenRedshiftLineageConflictsTx(ctx, tx, "x", "", []RedshiftTuple{lineageTuple}, nil, lineageTestHorizon, time.Now(), lineageTestWindow, lineageTestSettle)
			assert.Error(t, err)
			return nil
		}))
	})
}

func TestLockRedshiftTuplesTx_BlocksSameTupleAndSetsReadCommitted(t *testing.T) {
	ctx := context.Background()
	store := setupLadderStore(ctx, t)
	other := lineageTuple
	other.Count = 9
	tx1, err := store.db.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx1.Rollback(ctx) }()
	_, err = tx1.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ")
	require.NoError(t, err, "start above read committed so the lock helper's own SET is what is proven")
	require.NoError(t, store.LockRedshiftTuplesTx(ctx, tx1, []RedshiftTuple{lineageTuple, other}))
	var iso string
	require.NoError(t, tx1.QueryRow(ctx, "SHOW transaction_isolation").Scan(&iso))
	assert.Equal(t, "read committed", iso)

	tx2, err := store.db.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx2.Rollback(ctx) }()
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	assert.Error(t, store.LockRedshiftTuplesTx(short, tx2, []RedshiftTuple{lineageTuple}), "a held tuple blocks a second transaction")

	tx3, err := store.db.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx3.Rollback(ctx) }()
	third := lineageTuple
	third.Count = 11
	assert.NoError(t, store.LockRedshiftTuplesTx(ctx, tx3, []RedshiftTuple{third}), "a different tuple does not block")
}

// Stamps come from each row's stored updated_at: the trigger overwrites any updated_at an
// UPDATE sets, so tests cannot place it directly.
func TestFindOpenRedshiftLineageConflicts_AdoptionWindow(t *testing.T) {
	ctx := context.Background()
	store := setupLadderStore(ctx, t)
	recent := ptrDur(time.Hour)
	reset := func(t *testing.T) {
		t.Helper()
		_, err := store.db.Exec(ctx, `DELETE FROM purchase_executions`)
		require.NoError(t, err)
	}
	updatedAt := func(t *testing.T, id string) time.Time {
		t.Helper()
		var ts time.Time
		require.NoError(t, store.db.QueryRow(ctx, `SELECT updated_at FROM purchase_executions WHERE execution_id = $1`, id).Scan(&ts))
		return ts
	}
	find := func(t *testing.T, self, family string, tp RedshiftTuple, arg *string, stamp time.Time) []RedshiftLineageConflict {
		t.Helper()
		var got []RedshiftLineageConflict
		require.NoError(t, store.WithTx(ctx, func(tx pgx.Tx) error {
			var e error
			got, e = store.FindOpenRedshiftLineageConflictsTx(ctx, tx, self, family, []RedshiftTuple{tp}, arg, lineageTestHorizon, stamp, lineageTestWindow, lineageTestSettle)
			return e
		}))
		return got
	}

	t.Run("recent_completed_other_family_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w1", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w1-other", "completed", recent)
		got := find(t, self.ExecutionID, "fam-w1", lineageTuple, nil, updatedAt(t, other.ExecutionID))
		require.Len(t, got, 1)
		assert.Equal(t, other.ExecutionID, got[0].ExecutionID)
		assert.Equal(t, "completed", got[0].Status)
		assert.False(t, got[0].SameFamily)
		assert.True(t, got[0].RecentBuy)
	})
	t.Run("partially_completed_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w2", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w2-other", "partially_completed", recent)
		got := find(t, self.ExecutionID, "fam-w2", lineageTuple, nil, updatedAt(t, other.ExecutionID))
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(got))
		assert.Equal(t, "partially_completed", got[0].Status)
	})
	t.Run("revocation_requested_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w3", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w3-other", "revocation_requested", recent)
		got := find(t, self.ExecutionID, "fam-w3", lineageTuple, nil, updatedAt(t, other.ExecutionID))
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(got))
		assert.Equal(t, "revocation_requested", got[0].Status)
	})
	t.Run("completed_older_than_window_passes", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w4", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w4-other", "completed", recent)
		at := updatedAt(t, other.ExecutionID)
		// updated_at == stamp - window is inside the window; one microsecond later is outside.
		assert.Len(t, find(t, self.ExecutionID, "fam-w4", lineageTuple, nil, at.Add(lineageTestWindow)), 1)
		assert.Empty(t, find(t, self.ExecutionID, "fam-w4", lineageTuple, nil, at.Add(lineageTestWindow+time.Microsecond)))
	})
	t.Run("same_family_completed_not_conflict", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w5", "running", recent)
		old := time.Now().Add(-lineageTestSettle - time.Minute)
		_, err := store.db.Exec(ctx, `
			INSERT INTO purchase_executions (status, step_number, scheduled_date, idempotency_key, first_dispatch_at, updated_at, recommendations)
			VALUES ('completed', 1, NOW(), 'fam-w5:acct', $1, $1, $2::jsonb)`, old,
			`[{"provider":"aws","service":"redshift","region":"us-east-1","resource_type":"ra3.xlplus","term":1,"payment":"all-upfront","count":2,"selected":true}]`)
		require.NoError(t, err)
		assert.Empty(t, find(t, self.ExecutionID, "fam-w5", lineageTuple, nil, time.Now()))
	})
	t.Run("same_family_completed_inside_settle_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w5b", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w5b:acct", "completed", recent)
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(find(t, self.ExecutionID, "fam-w5b", lineageTuple, nil, updatedAt(t, other.ExecutionID))))
	})
	t.Run("different_count_passes", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w6", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w6-other", "completed", recent)
		tp := lineageTuple
		tp.Count = 3
		assert.Empty(t, find(t, self.ExecutionID, "fam-w6", tp, nil, updatedAt(t, other.ExecutionID)))
	})
	t.Run("different_account_passes", func(t *testing.T) {
		reset(t)
		a1, a2 := "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"
		for _, a := range []string{a1, a2} {
			_, err := store.db.Exec(ctx, `INSERT INTO cloud_accounts (id, name, provider, external_id) VALUES ($1::uuid, $1::text, 'aws', $1::text) ON CONFLICT DO NOTHING`, a)
			require.NoError(t, err)
		}
		self := seedLineageRow(ctx, t, store, "fam-w7", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w7-other", "completed", recent)
		_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET cloud_account_id = $2 WHERE execution_id = $1`, other.ExecutionID, a1)
		require.NoError(t, err)
		stamp := updatedAt(t, other.ExecutionID)
		assert.Empty(t, find(t, self.ExecutionID, "fam-w7", lineageTuple, &a2, stamp))
		assert.Len(t, find(t, self.ExecutionID, "fam-w7", lineageTuple, &a1, stamp), 1)
	})
	t.Run("null_account_wildcard_conflicts", func(t *testing.T) {
		reset(t)
		a1 := "11111111-1111-1111-1111-111111111111"
		_, err := store.db.Exec(ctx, `INSERT INTO cloud_accounts (id, name, provider, external_id) VALUES ($1::uuid, $1::text, 'aws', $1::text) ON CONFLICT DO NOTHING`, a1)
		require.NoError(t, err)
		self := seedLineageRow(ctx, t, store, "fam-w8", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w8-other", "completed", recent)
		_, err = store.db.Exec(ctx, `UPDATE purchase_executions SET cloud_account_id = $2 WHERE execution_id = $1`, other.ExecutionID, a1)
		require.NoError(t, err)
		// The candidate has no account at all, so it matches any row account.
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(find(t, self.ExecutionID, "fam-w8", lineageTuple, nil, updatedAt(t, other.ExecutionID))))
	})
	t.Run("completed_at_earlier_than_updated_at_still_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w9", "running", recent)
		other := seedLineageRow(ctx, t, store, "fam-w9-other", "completed", recent)
		_, err := store.db.Exec(ctx, `UPDATE purchase_executions SET completed_at = now() - interval '2 hours' WHERE execution_id = $1`, other.ExecutionID)
		require.NoError(t, err)
		assert.Equal(t, []string{other.ExecutionID}, conflictIDs(find(t, self.ExecutionID, "fam-w9", lineageTuple, nil, updatedAt(t, other.ExecutionID))))
	})
	t.Run("completed_after_old_stamp_conflicts", func(t *testing.T) {
		reset(t)
		self := seedLineageRow(ctx, t, store, "fam-w10", "running", ptrDur(48*time.Hour))
		// INSERT keeps the old updated_at (the trigger fires on UPDATE only): a buy 3h ago,
		// inside this old stamp's window but outside a now()-anchored one.
		stamp := time.Now().Add(-3*time.Hour - 5*time.Minute)
		var id string
		require.NoError(t, store.db.QueryRow(ctx, `
			INSERT INTO purchase_executions (status, step_number, scheduled_date, idempotency_key, first_dispatch_at, updated_at, recommendations)
			VALUES ('completed', 1, NOW(), 'fam-w10-other', $1, $2, $3::jsonb)
			RETURNING execution_id::text`, stamp, stamp.Add(10*time.Minute),
			`[{"provider":"aws","service":"redshift","region":"us-east-1","resource_type":"ra3.xlplus","term":1,"payment":"all-upfront","count":2,"selected":true}]`).Scan(&id))
		assert.Equal(t, []string{id}, conflictIDs(find(t, self.ExecutionID, "fam-w10", lineageTuple, nil, stamp)))
	})
}

func TestFindOpenRedshiftLineageConflicts_FailedRows(t *testing.T) {
	ctx := context.Background()
	store := setupLadderStore(ctx, t)
	recent, old := ptrDur(time.Hour), ptrDur(48*time.Hour)
	// seedFailed seeds an other-family failed row and applies a column update to it.
	// pastWindow is a stamp whose adoption window ended before the rows just written.
	pastWindow := func() time.Time { return time.Now().Add(lineageTestWindow + time.Hour) }
	seedFailed := func(t *testing.T, family string, stampAge *time.Duration, set string) (self, failed *PurchaseExecution) {
		t.Helper()
		_, err := store.db.Exec(ctx, `DELETE FROM purchase_executions`)
		require.NoError(t, err)
		self = seedLineageRow(ctx, t, store, "fam-f0", "running", recent)
		failed = seedLineageRow(ctx, t, store, family, "failed", stampAge)
		if set != "" {
			args := []any{failed.ExecutionID}
			if strings.Contains(set, "$2") {
				args = append(args, self.ExecutionID)
			}
			_, err = store.db.Exec(ctx, `UPDATE purchase_executions SET `+set+` WHERE execution_id = $1`, args...)
			require.NoError(t, err)
		}
		return self, failed
	}

	t.Run("failed_unlinked_conflicts", func(t *testing.T) {
		self, failed := seedFailed(t, "fam-f1", recent, "")
		got := findLineageConflictsAt(ctx, t, store, self.ExecutionID, "fam-f0", pastWindow())
		assert.Equal(t, []string{failed.ExecutionID}, conflictIDs(got))
		assert.False(t, got[0].RecentBuy, "the row comes from the failed clause")
	})
	t.Run("failed_attempt1_no_submission_conflicts", func(t *testing.T) {
		self, failed := seedFailed(t, "fam-f2", recent, "no_submission = true, retry_attempt_n = 1")
		assert.Equal(t, []string{failed.ExecutionID}, conflictIDs(findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0")))
	})
	t.Run("failed_linked_excluded", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f3", recent, "retry_execution_id = $2")
		assert.Empty(t, findLineageConflictsAt(ctx, t, store, self.ExecutionID, "fam-f0", pastWindow()))
	})
	t.Run("failed_attempt0_no_submission_excluded", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f4", recent, "no_submission = true")
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0"), "no recent buy either: the no-submission proof")
	})
	t.Run("failed_older_than_H_excluded", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f5", old, "")
		assert.Empty(t, findLineageConflictsAt(ctx, t, store, self.ExecutionID, "fam-f0", pastWindow()))
	})
	t.Run("failed_settled_excluded", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f6", recent, "outcome_settled_at = now(), outcome_settled_by = 'op', outcome_settlement = 'settled'")
		assert.Empty(t, findLineageConflictsAt(ctx, t, store, self.ExecutionID, "fam-f0", pastWindow()))
	})
	t.Run("failed_settled_inside_adoption_window_conflicts_as_recent_buy", func(t *testing.T) {
		self, failed := seedFailed(t, "fam-f6b", recent, "outcome_settled_at = now(), outcome_settled_by = 'op', outcome_settlement = 'settled'")
		got := findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0")
		assert.Equal(t, []string{failed.ExecutionID}, conflictIDs(got))
		assert.True(t, got[0].RecentBuy)
	})
	t.Run("failed_settled_still_conflicts_before_the_settlement_migration", func(t *testing.T) {
		// Prod may run this code before migration 000155: the settled filter must drop out, not error.
		self, failed := seedFailed(t, "fam-f8", recent, "outcome_settled_at = now(), outcome_settled_by = 'op', outcome_settlement = 'settled'")
		var version int64
		var dirty bool
		require.NoError(t, store.db.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations`).Scan(&version, &dirty))
		t.Cleanup(func() {
			_, err := store.db.Exec(ctx, `UPDATE schema_migrations SET version = $1, dirty = $2`, version, dirty)
			require.NoError(t, err)
		})
		_, err := store.db.Exec(ctx, `UPDATE schema_migrations SET version = $1, dirty = false`, settlementMigrationVersion-1)
		require.NoError(t, err)
		unmigratedStore := &PostgresStore{db: store.db}
		got := findLineageConflictsAt(ctx, t, unmigratedStore, self.ExecutionID, "fam-f0", pastWindow())
		assert.Equal(t, []string{failed.ExecutionID}, conflictIDs(got))
		assert.False(t, got[0].RecentBuy, "the row comes from the failed clause")
	})
	t.Run("same_family_failed_inside_settle_conflicts", func(t *testing.T) {
		self, failed := seedFailed(t, "fam-f0:acct", recent, "")
		got := findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0")
		assert.Equal(t, []string{failed.ExecutionID}, conflictIDs(got))
		assert.True(t, got[0].SameFamily)
	})
	t.Run("same_family_failed_after_settle_passes", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f9", recent, "")
		// A plain INSERT keeps the old updated_at; the trigger would overwrite it on UPDATE.
		old := time.Now().Add(-lineageTestSettle - time.Minute)
		_, err := store.db.Exec(ctx, `
			INSERT INTO purchase_executions (status, step_number, scheduled_date, idempotency_key, first_dispatch_at, updated_at, recommendations)
			VALUES ('failed', 1, NOW(), 'fam-f0:acct', $1, $1, $2::jsonb)`, old,
			`[{"provider":"aws","service":"redshift","region":"us-east-1","resource_type":"ra3.xlplus","term":1,"payment":"all-upfront","count":2,"selected":true}]`)
		require.NoError(t, err)
		_, err = store.db.Exec(ctx, `DELETE FROM purchase_executions WHERE execution_id <> $1 AND idempotency_key = 'fam-f9'`, self.ExecutionID)
		require.NoError(t, err)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0"))
	})
	t.Run("same_family_linked_predecessor_bumped_by_link_passes", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f0:acct", recent, "retry_execution_id = $2")
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0"))
	})
	t.Run("same_family_refused_no_submission_attempt1_passes", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f0:acct", recent, "no_submission = true, retry_attempt_n = 1")
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0"))
	})
	for _, status := range []string{"completed", "partially_completed", "revocation_requested"} {
		t.Run("same_family_"+status+"_inside_settle_conflicts", func(t *testing.T) {
			_, err := store.db.Exec(ctx, `DELETE FROM purchase_executions`)
			require.NoError(t, err)
			self := seedLineageRow(ctx, t, store, "fam-f0", "running", recent)
			done := seedLineageRow(ctx, t, store, "fam-f0:acct", status, recent)
			got := findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0")
			assert.Equal(t, []string{done.ExecutionID}, conflictIDs(got))
			assert.True(t, got[0].SameFamily)
		})
	}
	t.Run("same_family_completed_after_settle_passes", func(t *testing.T) {
		_, err := store.db.Exec(ctx, `DELETE FROM purchase_executions`)
		require.NoError(t, err)
		self := seedLineageRow(ctx, t, store, "fam-f0", "running", recent)
		old := time.Now().Add(-lineageTestSettle - time.Minute)
		_, err = store.db.Exec(ctx, `
			INSERT INTO purchase_executions (status, step_number, scheduled_date, idempotency_key, first_dispatch_at, updated_at, recommendations)
			VALUES ('completed', 1, NOW(), 'fam-f0:acct', $1, $1, $2::jsonb)`, old,
			`[{"provider":"aws","service":"redshift","region":"us-east-1","resource_type":"ra3.xlplus","term":1,"payment":"all-upfront","count":2,"selected":true}]`)
		require.NoError(t, err)
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0"))
	})
	t.Run("same_family_failed_attempt0_no_submission_passes", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f0:acct", recent, "no_submission = true")
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0"))
	})
	t.Run("failed_without_stamp_excluded", func(t *testing.T) {
		self, _ := seedFailed(t, "fam-f7", nil, "")
		assert.Empty(t, findLineageConflicts(ctx, t, store, self.ExecutionID, "fam-f0"))
	})
}

func TestFindOpenRedshiftLineageConflicts_RecentBuyKinds(t *testing.T) {
	ctx := context.Background()
	store := setupLadderStore(ctx, t)
	recent := ptrDur(time.Hour)
	settled := "outcome_settled_at = now(), outcome_settled_by = 'op', outcome_settlement = 'settled'"
	for _, tc := range []struct {
		name, status, set string
		recentBuy         bool
	}{
		{"completed", "completed", "", true},
		{"partially_completed", "partially_completed", "", true},
		{"revocation_requested", "revocation_requested", "", true},
		{"failed_unsettled", "failed", "", true},
		{"failed_settled", "failed", settled, true},
		{"failed_retry_linked", "failed", "retry_execution_id = $2", true},
		{"failed_no_submission", "failed", "no_submission = true", false},
		{"failed_no_submission_attempt1", "failed", "no_submission = true, retry_attempt_n = 1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.db.Exec(ctx, `DELETE FROM purchase_executions`)
			require.NoError(t, err)
			self := seedLineageRow(ctx, t, store, "fam-rb", "running", recent)
			other := seedLineageRow(ctx, t, store, "fam-rb-other", tc.status, recent)
			if tc.set != "" {
				args := []any{other.ExecutionID}
				if strings.Contains(tc.set, "$2") {
					args = append(args, self.ExecutionID)
				}
				_, err = store.db.Exec(ctx, `UPDATE purchase_executions SET `+tc.set+` WHERE execution_id = $1`, args...)
				require.NoError(t, err)
			}
			var at time.Time
			require.NoError(t, store.db.QueryRow(ctx, `SELECT updated_at FROM purchase_executions WHERE execution_id = $1`, other.ExecutionID).Scan(&at))

			var inside RedshiftLineageConflict
			for _, c := range findLineageConflictsAt(ctx, t, store, self.ExecutionID, "fam-rb", at) {
				if c.ExecutionID == other.ExecutionID {
					inside = c
				}
			}
			assert.Equal(t, tc.recentBuy, inside.RecentBuy, "inside the window")
			if tc.recentBuy {
				assert.Equal(t, other.ExecutionID, inside.ExecutionID, "inside the window")
			}

			// One microsecond past the window edge the row is no longer a recent buy.
			for _, c := range findLineageConflictsAt(ctx, t, store, self.ExecutionID, "fam-rb", at.Add(lineageTestWindow+time.Microsecond)) {
				assert.False(t, c.RecentBuy, "outside the window")
			}
		})
	}
}

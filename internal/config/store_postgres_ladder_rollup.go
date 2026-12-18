package config

import (
	"context"
	"fmt"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/ladder"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
)

// LadderRunRollupStore is the subset of store operations needed to roll up a
// planned ladder_runs row once all of its tranches have reached a terminal status.
type LadderRunRollupStore interface {
	CountLadderRunTrancheStatuses(ctx context.Context, runID string) (map[ladder.TrancheStatus]int, error)
	TransitionLadderRunStatus(ctx context.Context, id string, fromStatuses []ladder.RunStatus, toStatus ladder.RunStatus) (*LadderRunDB, error)
}

// LadderRunRollupStatus maps a run's tranche status counts to the status the
// run should take: completed when every tranche completed, failed when every
// tranche is settled and at least one did not complete (failed, canceled, or an
// unknown status), and ok=false while any tranche is still scheduled or fired
// (the run stays planned and its scheduled tranches stay amendable).
func LadderRunRollupStatus(counts map[ladder.TrancheStatus]int) (to ladder.RunStatus, ok bool) {
	total := 0
	for _, n := range counts {
		total += n
	}
	if total == 0 || counts[ladder.TrancheStatusScheduled] > 0 || counts[ladder.TrancheStatusFired] > 0 {
		return "", false
	}
	if counts[ladder.TrancheStatusCompleted] == total {
		return ladder.RunStatusCompleted, true
	}
	return ladder.RunStatusFailed, true
}

// RollUpLadderRun moves a planned run to completed or failed once all its
// tranches are settled. The from-set is planned only, so a canceled, expired or
// already rolled-up run is never touched, and of two racing settles of the last
// tranches exactly one CAS wins. It runs after the tranche transaction
// commits, so the last committer always sees every tranche settled.
func RollUpLadderRun(ctx context.Context, store LadderRunRollupStore, runID string) error {
	counts, err := store.CountLadderRunTrancheStatuses(ctx, runID)
	if err != nil {
		return fmt.Errorf("roll up ladder_run %s: %w", runID, err)
	}
	to, ok := LadderRunRollupStatus(counts)
	if !ok {
		return nil
	}
	if _, err := store.TransitionLadderRunStatus(ctx, runID, []ladder.RunStatus{ladder.RunStatusPlanned}, to); err != nil {
		return fmt.Errorf("roll up ladder_run %s to %s: %w", runID, to, err)
	}
	return nil
}

// rollUpLadderRunsBestEffort runs RollUpLadderRun for each affected run after
// the tranche transition has already committed. A rollup error is logged rather
// than returned so a committed tranche/run write is never reported as failed.
func rollUpLadderRunsBestEffort(ctx context.Context, store LadderRunRollupStore, op string, runIDs []string) {
	for _, runID := range runIDs {
		if err := RollUpLadderRun(ctx, store, runID); err != nil {
			logging.Warnf("%s: tranche transition committed, but roll up of ladder_run %s failed: %v", op, runID, err)
		}
	}
}

// CountLadderRunTrancheStatuses returns how many of a run's tranches sit in
// each stored status. The keys are the raw stored statuses, so a legacy
// spelling shows up as its own key; the caller decides what counts as settled.
func (s *PostgresStore) CountLadderRunTrancheStatuses(ctx context.Context, runID string) (map[ladder.TrancheStatus]int, error) {
	rows, err := s.db.Query(ctx, `SELECT status, COUNT(*) FROM ladder_tranches WHERE run_id = $1 GROUP BY status`, runID)
	if err != nil {
		return nil, fmt.Errorf("failed to count ladder_tranches for run_id=%s: %w", runID, err)
	}
	defer rows.Close()
	out := map[ladder.TrancheStatus]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, fmt.Errorf("failed to scan ladder_tranche status count: %w", err)
		}
		out[ladder.TrancheStatus(status)] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read ladder_tranche status counts: %w", err)
	}
	return out, nil
}

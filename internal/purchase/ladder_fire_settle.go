package purchase

import (
	"context"
	"errors"
	"fmt"

	"github.com/LeanerCloud/cloud-commitments-go/pkg/ladder"
	"github.com/LeanerCloud/cloud-commitments-go/pkg/logging"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/jackc/pgx/v5"
)

// ladderReasonNoticeSendFailed is the status_reason of a tranche whose notice
// could not be sent.
const ladderReasonNoticeSendFailed = "notice_send_failed"

// settleNoticeFailed ends a claimed tranche whose notice could not be sent: in
// ONE transaction it cancels the unannounced execution and fails the tranche
// with ladderReasonNoticeSendFailed. One transaction means the reconciler can
// never observe a canceled execution under a still-fired tranche, which it
// would read as a revoke (approval_canceled) and disable the config for. A
// notice failure is not a revoke, so the config stays enabled. The locks are
// taken in the reconciler's order (tranche row, then the chain tail).
//
// Anything but the plain case, a one-node chain whose tail is this execution,
// still scheduled and unretried, is left to the reconciler: an operator revoked
// it first (that IS a revoke) or something else moved it.
func settleNoticeFailed(ctx context.Context, store LadderFireStore, tr *config.LadderTrancheDB, exec *config.PurchaseExecution) error {
	var settled bool
	err := store.WithTx(ctx, func(tx pgx.Tx) error {
		var txErr error
		settled, txErr = settleNoticeFailedTx(ctx, store, tx, tr.ID, exec.ExecutionID)
		return txErr
	})
	if err != nil {
		return err
	}
	if settled && tr.RunID != nil {
		if rollupErr := config.RollUpLadderRun(ctx, store, *tr.RunID); rollupErr != nil {
			logging.Warnf("ladder_fire: tranche %s settled to failed, but roll up of ladder_run %s failed: %v", tr.ID, *tr.RunID, rollupErr)
		}
	}
	return nil
}

func settleNoticeFailedTx(ctx context.Context, store LadderFireStore, tx pgx.Tx, trancheID, execID string) (bool, error) {
	chain, err := store.LockLadderTrancheChainTx(ctx, tx, trancheID)
	if errors.Is(err, config.ErrLadderTrancheNotFired) {
		logging.Infof("ladder_fire: tranche %s is no longer fired; nothing to settle", trancheID)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !plainUnannouncedChain(chain, execID) {
		logging.Infof("ladder_fire: tranche %s execution %s is no longer the plain scheduled tail; the reconciler decides", trancheID, execID)
		return false, nil
	}
	canceled, status, err := store.CancelScheduledExecutionAtomic(ctx, tx, execID, nil)
	if err != nil {
		return false, err
	}
	if !canceled {
		return false, fmt.Errorf("execution %s was locked as scheduled but could not be canceled (status %s)", execID, status)
	}
	moved, err := store.TransitionLadderTrancheTx(ctx, tx, trancheID, ladder.TrancheStatusFired, ladder.TrancheStatusFailed, ladderReasonNoticeSendFailed)
	if err != nil {
		return false, err
	}
	if !moved {
		return false, fmt.Errorf("tranche %s was locked as fired but could not be failed", trancheID)
	}
	return true, nil
}

func plainUnannouncedChain(chain []config.LadderChainNode, executionID string) bool {
	return len(chain) == 1 && chain[0].ExecutionID == executionID &&
		chain[0].Status == ladderExecutionScheduled && chain[0].RetryExecutionID == nil
}

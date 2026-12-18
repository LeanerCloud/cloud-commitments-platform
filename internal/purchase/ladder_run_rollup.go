package purchase

import (
	"context"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
)

// rollUpLadderRun moves a planned run to completed or failed once all its
// tranches are settled. Known gap: a rollup that errors is not retried by a
// later sweep when no fired tranches remain in that run. The run status is
// informational: netting and amendment read tranche statuses.
func rollUpLadderRun(ctx context.Context, store LadderReconcileStore, runID string) error {
	return config.RollUpLadderRun(ctx, store, runID)
}

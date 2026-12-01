package scheduler

import (
	"context"
	"fmt"
	"testing"

	gcpprovider "github.com/LeanerCloud/cloud-commitments-go/providers/gcp"
	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/googleapi"
)

// regionPartialErr stands in for the GCP provider's unexported partial-result
// error: it names the regions that failed and unwraps to one cause per region.
type regionPartialErr struct {
	failed  []string
	causes  []error
	skipped int
}

func (e *regionPartialErr) Error() string {
	return "gcp recommendations: regions failed: incomplete result"
}
func (e *regionPartialErr) Partial() bool           { return true }
func (e *regionPartialErr) FailedRegions() []string { return e.failed }
func (e *regionPartialErr) SkippedCount() int       { return e.skipped }
func (e *regionPartialErr) SkipReasons() []string   { return nil }
func (e *regionPartialErr) Unwrap() []error         { return e.causes }

var _ gcpprovider.PartialResult = (*regionPartialErr)(nil)

func forbiddenRegionErr() error {
	return &googleapi.Error{Code: 403, Errors: []googleapi.ErrorItem{{Reason: "forbidden"}}}
}

func TestGCPRegionPartial_HoldsEvictionAndClassifiesPerRegion(t *testing.T) {
	err := fmt.Errorf("collect: %w", &regionPartialErr{
		failed: []string{"europe-west1", "us-east1"},
		causes: []error{forbiddenRegionErr(), context.DeadlineExceeded},
	})

	gap, gotErr := tolerateIncompleteSweep("gcp", err)

	require.NoError(t, gotErr)
	require.NotNil(t, gap)
	assert.True(t, gap.holdsEviction(), "lost regions must hold eviction; skippedOnly must be false")
	assert.Equal(t, 2, gap.failedScopes)
	assert.Equal(t, map[string]int{
		config.PartialReasonPermissionDenied: 1,
		config.PartialReasonTimeout:          1,
	}, gap.reasons, "reasons are classified per failed region, ahead of any aggregate context test")
}

func TestGCPRegionPartial_SkipsOnlyKeepsExistingBehaviour(t *testing.T) {
	gap, err := tolerateIncompleteSweep("gcp", &regionPartialErr{skipped: 2})

	require.NoError(t, err)
	require.NotNil(t, gap)
	assert.False(t, gap.holdsEviction(), "a partial that lost no region is the skipped-only gap")
	assert.Equal(t, 2, gap.skippedRecommendations)
}

// TestCollectRecommendations_GCPRegionPartialHoldsStoredRows drives the whole
// cycle: the recommendations the provider returned are upserted, but the
// account is not in the succeeded roster, so UpsertRecommendations evicts none
// of its stored rows (the failed region's included), and the gap is persisted.
func TestCollectRecommendations_GCPRegionPartialHoldsStoredRows(t *testing.T) {
	t.Setenv("GCP_PROJECT_ID", "proj-a")
	sweepErr := &regionPartialErr{failed: []string{"us-east1"}, causes: []error{forbiddenRegionErr()}}
	s, store := newPartialSweepScheduler(t, "gcp", sweepErr)
	store.On("GetGlobalConfig", mock.Anything).
		Return(&config.GlobalConfig{EnabledProviders: []string{"gcp"}}, nil).Once()
	var upserted []config.RecommendationRecord
	var roster []config.SuccessfulCollect
	var partial *config.RecommendationsCollectionPartial
	store.On("UpsertRecommendationsWithPartial", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) {
			upserted = args.Get(2).([]config.RecommendationRecord)
			roster = args.Get(3).([]config.SuccessfulCollect)
			partial = args.Get(4).(*config.RecommendationsCollectionPartial)
		}).Return(nil).Once()

	result, err := s.CollectRecommendations(context.Background(), "")

	require.NoError(t, err)
	assert.Len(t, upserted, 1, "the recommendations the provider returned are kept and refreshed")
	assert.Empty(t, roster, "an account that lost a region must not authorize stale-row eviction")
	require.NotNil(t, partial, "the lost region must be recorded in recommendations_state")
	require.Len(t, partial.Providers, 1)
	assert.Equal(t, 1, partial.Providers[0].FailedScopes)
	assert.Equal(t, map[string]int{config.PartialReasonPermissionDenied: 1}, partial.Providers[0].Reasons)
	assert.Equal(t, []string{"gcp"}, result.SuccessfulProviders)
}

// TestCollectRecommendations_GCPPermissionDeniedKeepsStoredRows: the typed
// error from a revoked role fails the account, so its rows are not evicted and
// last_collection_error names the provider.
func TestCollectRecommendations_GCPPermissionDeniedKeepsStoredRows(t *testing.T) {
	t.Setenv("GCP_PROJECT_ID", "proj-a")
	denied := &gcpprovider.PermissionDeniedError{ProjectID: "proj-a", Err: forbiddenRegionErr()}
	s, store := newPartialSweepScheduler(t, "gcp", fmt.Errorf("get recommendations: %w", denied))
	expectScheduledCollection(store, "gcp")
	var recordedErr string
	store.On("SetRecommendationsCollectionError", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) { recordedErr = args.String(1) }).Return(nil).Once()

	result, err := s.CollectRecommendations(context.Background(), "")

	require.NoError(t, err)
	assert.Contains(t, result.FailedProviders, "gcp")
	assert.Contains(t, recordedErr, "gcp: ")
}

func TestGCPPermissionDenied_AccountLeavesRosterWithError(t *testing.T) {
	t.Setenv("GCP_PROJECT_ID", "proj-a")
	denied := &gcpprovider.PermissionDeniedError{ProjectID: "proj-a", Err: forbiddenRegionErr()}
	s, _ := newPartialSweepScheduler(t, "gcp", fmt.Errorf("get recommendations: %w", denied))

	recs, roster, gap, err := gcpAmbient(s)

	require.Error(t, err)
	var got *gcpprovider.PermissionDeniedError
	require.ErrorAs(t, err, &got)
	assert.Empty(t, recs)
	assert.Empty(t, roster, "a denied account must not authorize eviction")
	assert.Nil(t, gap)
}

// A region whose cause is missing still counts as a failed scope.
func TestGCPRegionPartial_MissingCauseCountsAsOther(t *testing.T) {
	gap, err := tolerateIncompleteSweep("gcp", &regionPartialErr{
		failed: []string{"a", "b"},
		causes: []error{forbiddenRegionErr()},
	})

	require.NoError(t, err)
	assert.Equal(t, map[string]int{
		config.PartialReasonPermissionDenied: 1,
		config.PartialReasonOther:            1,
	}, gap.reasons)
}

func TestGCPRegionPartial_FanOutHoldsRegisteredAccount(t *testing.T) {
	accounts := []config.CloudAccount{{ID: "ok", Name: "ok"}, {ID: "lost", Name: "lost"}}
	fn := func(_ context.Context, acct config.CloudAccount) ([]config.RecommendationRecord, *sweepGap, error) {
		var gap *sweepGap
		if acct.ID == "lost" {
			var err error
			gap, err = tolerateIncompleteSweep("gcp", &regionPartialErr{failed: []string{"us-east1"}, causes: []error{forbiddenRegionErr()}})
			require.NoError(t, err)
		}
		return []config.RecommendationRecord{{ID: acct.ID, Provider: "gcp"}}, gap, nil
	}

	recs, outcome := fanOutPerAccount(context.Background(), "GCP", accounts, fn)

	assert.Len(t, recs, 2)
	assert.Equal(t, []string{"ok"}, outcome.SucceededAccountIDs)
	assert.Equal(t, []string{"lost"}, outcome.IncompleteAccountIDs)
	require.NotNil(t, outcome.Gap)
	assert.Equal(t, 1, outcome.Gap.failedScopes)
}

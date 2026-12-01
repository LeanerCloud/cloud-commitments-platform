package planstep

import (
	"context"
	"errors"
	"testing"

	"github.com/LeanerCloud/cloud-commitments-platform/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scriptedResolver struct {
	results   []Result
	errs      []error
	baselines []config.PlanRampBaseline
}

func (s *scriptedResolver) Resolve(_ context.Context, _ *config.PurchasePlan, _ []string, _ int,
	b config.PlanRampBaseline, _ map[string]config.PlanRampQuantity) (Result, error) {
	i := len(s.baselines)
	s.baselines = append(s.baselines, b)
	return s.results[i], s.errs[i]
}

var base = config.PlanRampBaseline{"k": {Count: 4}}

func step(t *testing.T, r *scriptedResolver, n int, baseline config.PlanRampBaseline, wrote bool, freezeErr error) (Result, []config.PlanRampBaseline, error) {
	t.Helper()
	var frozen []config.PlanRampBaseline
	res, err := ResolveStep(t.Context(), r, nil, nil, n, baseline, nil, func(b config.PlanRampBaseline) (bool, error) {
		frozen = append(frozen, b)
		return wrote, freezeErr
	})
	return res, frozen, err
}

func TestResolveStep_GuardBranchesNeverFreeze(t *testing.T) {
	sentinel := errors.New("resolve failed")
	for name, tc := range map[string]struct {
		baseline config.PlanRampBaseline
		res      Result
		n        int
	}{
		"step not 1":         {nil, Result{Baseline: base}, 2},
		"baseline present":   {base, Result{Baseline: base}, 1},
		"empty res baseline": {nil, Result{}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := &scriptedResolver{results: []Result{tc.res}, errs: []error{sentinel}}
			res, frozen, err := step(t, r, tc.n, tc.baseline, true, nil)
			assert.Empty(t, frozen)
			assert.Equal(t, tc.res, res)
			assert.ErrorIs(t, err, sentinel)
			assert.Len(t, r.baselines, 1)
		})
	}
}

func TestResolveStep_FreezeError(t *testing.T) {
	boom := errors.New("db down")
	r := &scriptedResolver{results: []Result{{Baseline: base}}, errs: []error{nil}}
	res, frozen, err := step(t, r, 1, nil, true, boom)
	assert.ErrorIs(t, err, boom)
	assert.Len(t, frozen, 1)
	assert.Equal(t, Result{}, res)
}

func TestResolveStep_NotWroteIsUntrusted(t *testing.T) {
	r := &scriptedResolver{results: []Result{{Baseline: base}}, errs: []error{nil}}
	res, frozen, err := step(t, r, 1, nil, false, nil)
	assert.Equal(t, []config.PlanRampBaseline{base}, frozen)
	assert.ErrorIs(t, err, config.ErrRampLedgerUntrusted)
	assert.Equal(t, Result{}, res)
}

func TestResolveStep_NoMatchReResolvesAgainstFrozenBaseline(t *testing.T) {
	r := &scriptedResolver{
		results: []Result{{Baseline: base}, {Target: 4, Committed: 4}},
		errs:    []error{ErrNoMatch, ErrTargetMet},
	}
	res, frozen, err := step(t, r, 1, nil, true, nil)
	assert.Equal(t, []config.PlanRampBaseline{base}, frozen)
	require.ErrorIs(t, err, ErrTargetMet)
	assert.Equal(t, 4, res.Target)
	require.Len(t, r.baselines, 2)
	assert.Nil(t, r.baselines[0])
	assert.Equal(t, base, r.baselines[1])
}

func TestResolveStep_SuccessFreezesAndKeepsFirstResult(t *testing.T) {
	want := Result{Baseline: base, Target: 7}
	r := &scriptedResolver{results: []Result{want}, errs: []error{nil}}
	res, frozen, err := step(t, r, 1, nil, true, nil)
	require.NoError(t, err)
	assert.Equal(t, []config.PlanRampBaseline{base}, frozen)
	assert.Equal(t, want, res)
	assert.Len(t, r.baselines, 1)
}

func TestResolveStep_OtherErrorAfterFreezeDoesNotReResolve(t *testing.T) {
	sentinel := errors.New("resolve failed")
	want := Result{Baseline: base}
	r := &scriptedResolver{results: []Result{want}, errs: []error{sentinel}}
	res, frozen, err := step(t, r, 1, nil, true, nil)
	assert.ErrorIs(t, err, sentinel)
	assert.Equal(t, want, res)
	assert.Equal(t, []config.PlanRampBaseline{base}, frozen)
	assert.Len(t, r.baselines, 1)
}

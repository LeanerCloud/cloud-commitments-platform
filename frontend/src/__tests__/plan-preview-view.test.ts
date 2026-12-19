import { createPlanPreviewView, planPreviewReason } from '../plan-preview-view';

function parts() {
  const mk = (): HTMLElement => document.createElement('div');
  return { tiles: mk(), legend: mk(), canvas: document.createElement('canvas'), reason: mk(), note: mk(), shortfall: mk() };
}

describe('plan preview view loading state', () => {
  test('shows a loading message, not the select-an-account prompt, while the first request is pending', () => {
    const p = parts();
    const view = createPlanPreviewView(p);
    view.render({ kind: 'idle', reason: 'no_accounts' }, 0.8);
    expect(p.reason.textContent).toContain('Select an account');
    expect(view.render({ kind: 'loading' }, 0.8)).toBe(false);
    expect(p.reason.hidden).toBe(false);
    expect(p.reason.textContent).toBe('Loading amounts...');
  });

  test('planPreviewReason stays null for loading so callers decide how to show it', () => {
    expect(planPreviewReason({ kind: 'loading' })).toBeNull();
  });
});

test('loading replaces a showing chart with the loading text', () => {
  const p = parts();
  const handle = { moneyAvailable: true, destroy: jest.fn() };
  jest.spyOn(require('../plan-preview-chart'), 'renderPlanPreviewChart').mockReturnValue(handle);
  const view = createPlanPreviewView(p);
  const { okResponse } = require('./mocks/planPreviewFixture');
  expect(view.render({ kind: 'ok', response: okResponse }, 80)).toBe(true);
  expect(view.render({ kind: 'loading' }, 80)).toBe(false);
  expect(handle.destroy).toHaveBeenCalled();
  expect(p.reason.textContent).toBe('Loading amounts...');
});

describe('shortfall line', () => {
  const { okResponse } = require('./mocks/planPreviewFixture');
  const withLast = (achieved: number | null) => ({
    ...okResponse,
    steps: okResponse.steps.map((s: { achieved_percent: number | null }, i: number, all: unknown[]) => (i === all.length - 1 ? { ...s, achieved_percent: achieved } : s)),
  });
  const run = (response: unknown, target: number) => {
    const p = parts();
    const real = jest.requireActual('../plan-preview-chart');
    jest.spyOn(require('../plan-preview-chart'), 'renderPlanPreviewChart').mockReturnValue({ moneyAvailable: real.planPreviewMoneyAvailable(response), destroy: jest.fn() });
    const shown = createPlanPreviewView(p).render({ kind: 'ok', response } as never, target);
    return { p, shown };
  };

  test('says how far the ramp reaches when it ends well below the target', () => {
    const { p } = run(withLast(49.5), 80);
    expect(p.shortfall.hidden).toBe(false);
    expect(p.shortfall.textContent).toBe('Reaches 49.5% of the 80% target.');
  });

  test('78.5 of 80 is more than one point short and shows; exactly 79 does not', () => {
    expect(run(withLast(78.5), 80).p.shortfall.hidden).toBe(false);
    expect(run(withLast(79), 80).p.shortfall.hidden).toBe(true);
  });

  describe('rounding clause', () => {
    const CLAUSE = 'Steps that round to zero whole units buy nothing.';
    const withSteps = (patch: (i: number) => Record<string, unknown>) => ({
      ...okResponse,
      steps: okResponse.steps.map((s: Record<string, unknown>, i: number) => ({ ...s, ...(i === okResponse.steps.length - 1 ? { achieved_percent: 50 } : {}), ...patch(i) })),
    });
    const last = (extra: Record<string, unknown>) => (i: number) => (i === okResponse.steps.length - 1 ? extra : {});

    test('is added when a step stopped at target_met and nothing else explains the gap', () => {
      expect(run(withSteps(last({ no_purchase_reason: 'target_met' })), 80).p.shortfall.textContent).toBe(`Reaches 50% of the 80% target. ${CLAUSE}`);
    });

    test.each([
      ['grace_deadline', { no_purchase_reason: 'grace_deadline' }],
      ['stalled_after_failure', { no_purchase_reason: 'stalled_after_failure' }],
      ['held_sp_skipped', { no_purchase_reason: 'target_met', held_sp_skipped: true }],
      ['delayed', { no_purchase_reason: 'target_met', delayed: true }],
    ])('is left out for %s', (_name, extra) => {
      expect(run(withSteps(last(extra)), 80).p.shortfall.textContent).toBe('Reaches 50% of the 80% target.');
    });

    test('is left out when a grace_deadline step sits beside a target_met step', () => {
      const r = withSteps((i) => (i === 2 ? { no_purchase_reason: 'target_met' } : i === 3 ? { no_purchase_reason: 'grace_deadline' } : {}));
      expect(run(r, 80).p.shortfall.textContent).toBe('Reaches 50% of the 80% target.');
    });

    test('is left out when no step carries a reason', () => {
      expect(run(withSteps(() => ({})), 80).p.shortfall.textContent).toBe('Reaches 50% of the 80% target.');
    });
  });

  test.each([[79.5], [80], [79], [100]])('stays hidden at %s of an 80 target (within 1 point or above)', (achieved) => {
    expect(run(withLast(achieved), 80).p.shortfall.hidden).toBe(true);
  });

  test('stays hidden when a step amount is unavailable', () => {
    const { p, shown } = run(withLast(null), 80);
    expect(shown).toBe(false);
    expect(p.shortfall.hidden).toBe(true);
  });

  test('is cleared when the view goes back to loading', () => {
    const p = parts();
    jest.spyOn(require('../plan-preview-chart'), 'renderPlanPreviewChart').mockReturnValue({ moneyAvailable: true, destroy: jest.fn() });
    const view = createPlanPreviewView(p);
    view.render({ kind: 'ok', response: withLast(40) } as never, 80);
    expect(p.shortfall.hidden).toBe(false);
    view.render({ kind: 'loading' }, 80);
    expect(p.shortfall.hidden).toBe(true);
    expect(p.shortfall.textContent).toBe('');
  });
});

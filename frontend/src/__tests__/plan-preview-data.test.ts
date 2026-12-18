import { createPlanPreviewController, PREVIEW_DEBOUNCE_MS } from '../plan-preview-data';
import type { PlanPreviewState, PlanPreviewControllerOptions } from '../plan-preview-data';
import type { PlanPreviewRequest, PlanPreviewResponse } from '../api/types-plans-history';
import { previewPlan } from '../api/plans';

jest.mock('../api/plans', () => ({ previewPlan: jest.fn() }));
const mockPreview = previewPlan as jest.MockedFunction<typeof previewPlan>;

const body = (coverage = 80, extra: Partial<PlanPreviewRequest> = {}): PlanPreviewRequest => ({
  provider: 'aws', service: 'rds', term: 1, payment: 'no-upfront', target_coverage: coverage,
  ramp_schedule: 'weekly-25pct', notification_days_before: 3, target_accounts: ['a1'], ...extra,
});
const resp = (amount_status: PlanPreviewResponse['amount_status'] = 'ok'): PlanPreviewResponse => ({
  amount_status, currency: 'USD', note: '', baseline_on_demand_monthly: 1, steps: [], break_even_date: null, first_expiry: null,
});

interface Deferred { resolve(r: PlanPreviewResponse): void; reject(e: unknown): void; signal?: AbortSignal }
let pending: Deferred[];
let states: PlanPreviewState[];
let consoleErr: jest.SpyInstance;
let consoleWarn: jest.SpyInstance;
let opts: PlanPreviewControllerOptions;
let current: PlanPreviewRequest | null;

const p = (i: number): Deferred => { const d = pending[i]; if (!d) throw new Error('no request ' + i); return d; };
const sent = (i: number): PlanPreviewRequest => { const c = mockPreview.mock.calls[i]; if (!c) throw new Error('no call ' + i); return c[0]; };
const last = (): PlanPreviewState | undefined => states[states.length - 1];
const flush = async (): Promise<void> => { await Promise.resolve(); await Promise.resolve(); };
const fire = async (ms = PREVIEW_DEBOUNCE_MS): Promise<void> => { jest.advanceTimersByTime(ms); await flush(); };

beforeEach(() => {
  jest.useFakeTimers();
  pending = []; states = []; current = body();
  mockPreview.mockReset();
  mockPreview.mockImplementation((_b, signal) => new Promise((resolve, reject) => { pending.push({ resolve, reject, signal }); }));
  consoleErr = jest.spyOn(console, 'error').mockImplementation(() => undefined);
  consoleWarn = jest.spyOn(console, 'warn').mockImplementation(() => undefined);
  opts = { buildBody: () => current, canPreview: () => true, isInProgress: () => false, onState: s => { states.push(s); } };
});
afterEach(() => { jest.useRealTimers(); consoleErr.mockRestore(); consoleWarn.mockRestore(); });

describe('ladder preview controller', () => {
  test('debounce collapses N triggers into one call with the LAST body', async () => {
    const c = createPlanPreviewController(opts);
    for (const cov of [10, 20, 30]) { current = body(cov); c.trigger(); jest.advanceTimersByTime(PREVIEW_DEBOUNCE_MS - 1); }
    expect(mockPreview).not.toHaveBeenCalled();
    await fire(1);
    expect(mockPreview).toHaveBeenCalledTimes(1);
    expect(sent(0).target_coverage).toBe(30);
    expect(last()).toEqual({ kind: 'loading' });
  });

  test('ok reply is delivered', async () => {
    createPlanPreviewController(opts).trigger();
    await fire();
    p(0).resolve(resp());
    await flush();
    expect(last()).toEqual({ kind: 'ok', response: resp() });
  });

  test('stale reply from an earlier slower request is dropped', async () => {
    const c = createPlanPreviewController(opts);
    c.trigger(); await fire();
    current = body(50); c.trigger(); await fire();
    expect(pending).toHaveLength(2);
    p(1).resolve({ ...resp(), currency: 'NEW' });
    await flush();
    p(0).resolve({ ...resp(), currency: 'OLD' });
    await flush();
    expect(last()).toEqual({ kind: 'ok', response: expect.objectContaining({ currency: 'NEW' }) });
  });

  test('a new request aborts the in-flight one', async () => {
    const c = createPlanPreviewController(opts);
    c.trigger(); await fire();
    expect(p(0).signal?.aborted).toBe(false);
    c.trigger(); await fire();
    expect(p(0).signal?.aborted).toBe(true);
    expect(p(1).signal?.aborted).toBe(false);
  });

  test('a reply to a request cancelled by going idle is dropped', async () => {
    const c = createPlanPreviewController(opts);
    c.trigger(); await fire();
    current = body(80, { target_accounts: [] }); c.trigger();
    p(0).resolve(resp()); await flush();
    expect(last()).toEqual({ kind: 'idle', reason: 'no_accounts' });
  });

  test('a superseded request that rejects with AbortError neither warns nor replaces loading', async () => {
    mockPreview.mockImplementation((_b, signal) => new Promise((_res, rej) => {
      signal?.addEventListener('abort', () => rej(new DOMException('Aborted', 'AbortError')));
    }));
    const c = createPlanPreviewController(opts);
    c.trigger(); await fire();
    c.trigger(); await fire();
    expect(last()).toEqual({ kind: 'loading' });
    expect(states.some(st => st.kind === 'fallback')).toBe(false);
    expect(consoleWarn).not.toHaveBeenCalled();
  });

  test('going idle aborts the in-flight request', async () => {
    const c = createPlanPreviewController(opts);
    c.trigger(); await fire();
    current = body(80, { target_accounts: [] }); c.trigger();
    expect(p(0).signal?.aborted).toBe(true);
    expect(last()).toEqual({ kind: 'idle', reason: 'no_accounts' });
  });

  describe('idle reasons make no request', () => {
    test.each([
      ['no_permission', () => { opts.canPreview = () => false; }],
      ['no_accounts', () => { current = body(80, { target_accounts: [] }); }],
      ['in_progress', () => { opts.isInProgress = () => true; }],
      ['incomplete', () => { current = null; }],
      ['incomplete', () => { current = body(0); }],
      ['incomplete', () => { current = body(80, { service: '' }); }],
      ['incomplete', () => { current = body(80, { ramp_schedule: 'custom', custom_step_percent: 0, custom_interval_days: 7 }); }],
    ] as const)('%s', async (reason, setup) => {
      setup();
      createPlanPreviewController(opts).trigger();
      await fire(PREVIEW_DEBOUNCE_MS * 3);
      expect(mockPreview).not.toHaveBeenCalled();
      expect(last()).toEqual({ kind: 'idle', reason });
    });

    test('a complete custom ramp is sent', async () => {
      current = body(80, { ramp_schedule: 'custom', custom_step_percent: 20, custom_interval_days: 7 });
      createPlanPreviewController(opts).trigger();
      await fire();
      expect(mockPreview).toHaveBeenCalledTimes(1);
    });
  });

  describe('expected failures fall back silently', () => {
    test.each([[401], [404], [0], [500], [503]])('status %i', async status => {
      createPlanPreviewController(opts).trigger(); await fire();
      p(0).reject({ status, message: 'x' });
      await flush();
      expect(last()).toEqual({ kind: 'fallback', reason: 'unavailable' });
      expect(consoleErr).not.toHaveBeenCalled();
      expect(consoleWarn).not.toHaveBeenCalled();
    });

    test.each([[400], [409]])('status %i falls back with one fixed warning', async status => {
      const c = createPlanPreviewController(opts);
      for (let i = 0; i < 2; i++) { c.trigger(); await fire(); p(i).reject({ status, message: 'x' }); await flush(); }
      expect(last()).toEqual({ kind: 'fallback', reason: 'unavailable' });
      expect(consoleErr).not.toHaveBeenCalled();
      expect(consoleWarn).toHaveBeenCalledTimes(1);
    });

    test('403 becomes idle no_permission without a warning', async () => {
      createPlanPreviewController(opts).trigger(); await fire();
      p(0).reject({ status: 403, message: 'x' }); await flush();
      expect(last()).toEqual({ kind: 'idle', reason: 'no_permission' });
      expect(consoleWarn).not.toHaveBeenCalled();
    });

    test.each([[null], [undefined], ['x']])('a non-object 2xx body (%p) falls back and never sticks on loading', async body2 => {
      createPlanPreviewController(opts).trigger(); await fire();
      p(0).resolve(body2 as unknown as PlanPreviewResponse); await flush();
      expect(last()).toEqual({ kind: 'fallback', reason: 'unavailable' });
      expect(consoleWarn).toHaveBeenCalledTimes(1);
    });

    test('an unexpected exception maps to unavailable with one fixed warning', async () => {
      const c = createPlanPreviewController(opts);
      for (let i = 0; i < 2; i++) { c.trigger(); await fire(); p(i).reject(new Error('boom secret')); await flush(); }
      expect(last()).toEqual({ kind: 'fallback', reason: 'unavailable' });
      expect(consoleErr).not.toHaveBeenCalled();
      expect(consoleWarn).toHaveBeenCalledTimes(1);
      expect(consoleWarn.mock.calls[0]).toEqual(['plan preview: unexpected error, using the coverage-only view']);
    });
  });

  describe('429', () => {
    test('a 429 during an armed debounce sends nothing inside the window', async () => {
      const c = createPlanPreviewController(opts);
      c.trigger(); await fire();
      current = body(55); c.trigger();
      p(0).reject({ status: 429, retryAfterSeconds: 30 }); await flush();
      await fire(PREVIEW_DEBOUNCE_MS * 3);
      expect(mockPreview).toHaveBeenCalledTimes(1);
      await fire(30000);
      expect(mockPreview).toHaveBeenCalledTimes(2);
      expect(sent(1).target_coverage).toBe(55);
    });

    test('a second 429 leaves exactly one resume timer', async () => {
      const c = createPlanPreviewController(opts);
      c.trigger(); await fire();
      p(0).reject({ status: 429, retryAfterSeconds: 10 }); await flush();
      expect(jest.getTimerCount()).toBe(1);
      await fire(10000);
      expect(mockPreview).toHaveBeenCalledTimes(2);
      p(1).reject({ status: 429, retryAfterSeconds: 10 }); await flush();
      await fire(10000);
      expect(mockPreview).toHaveBeenCalledTimes(3);
      await fire(30000);
      expect(mockPreview).toHaveBeenCalledTimes(3);
    });

    test('idle reasons win over rate_limited during a pause', async () => {
      const c = createPlanPreviewController(opts);
      c.trigger(); await fire();
      p(0).reject({ status: 429, retryAfterSeconds: 30 }); await flush();
      current = body(80, { target_accounts: [] }); c.trigger();
      expect(last()).toEqual({ kind: 'idle', reason: 'no_accounts' });
      current = body(); c.trigger();
      expect(last()).toEqual({ kind: 'fallback', reason: 'rate_limited', retryAfterSeconds: 30 });
    });

    test('falls back, pauses, then allows one request with the latest form', async () => {
      const c = createPlanPreviewController(opts);
      c.trigger(); await fire();
      p(0).reject({ status: 429, retryAfterSeconds: 30 });
      await flush();
      expect(last()).toEqual({ kind: 'fallback', reason: 'rate_limited', retryAfterSeconds: 30 });
      current = body(55); c.trigger(); await fire(PREVIEW_DEBOUNCE_MS * 5);
      expect(last()).toEqual({ kind: 'fallback', reason: 'rate_limited', retryAfterSeconds: 30 });
      expect(mockPreview).toHaveBeenCalledTimes(1);
      await fire(30000 - PREVIEW_DEBOUNCE_MS * 5 - 1);
      expect(mockPreview).toHaveBeenCalledTimes(1);
      await fire(1);
      expect(mockPreview).toHaveBeenCalledTimes(2);
      expect(sent(1).target_coverage).toBe(55);
      expect(consoleErr).not.toHaveBeenCalled();
    });

    test('missing Retry-After uses the default pause', async () => {
      createPlanPreviewController(opts).trigger(); await fire();
      p(0).reject({ status: 429 });
      await flush();
      expect(last()).toEqual({ kind: 'fallback', reason: 'rate_limited', retryAfterSeconds: 60 });
    });
  });

  test('non-ok amount_status passes through as ok with the status intact', async () => {
    createPlanPreviewController(opts).trigger(); await fire();
    p(0).resolve(resp('incomplete_pricing'));
    await flush();
    expect(last()).toEqual({ kind: 'ok', response: expect.objectContaining({ amount_status: 'incomplete_pricing' }) });
  });

  test('unsupported is surfaced distinctly with the response', async () => {
    createPlanPreviewController(opts).trigger(); await fire();
    p(0).resolve(resp('unsupported'));
    await flush();
    expect(last()).toEqual({ kind: 'fallback', reason: 'unsupported', response: expect.objectContaining({ amount_status: 'unsupported' }) });
  });

  describe('destroy', () => {
    test('cancels the debounce timer', async () => {
      const c = createPlanPreviewController(opts);
      c.trigger(); c.destroy();
      await fire(PREVIEW_DEBOUNCE_MS * 2);
      expect(mockPreview).not.toHaveBeenCalled();
    });

    test('cancels the in-flight request and ignores a late reply', async () => {
      const c = createPlanPreviewController(opts);
      c.trigger(); await fire();
      const before = states.length;
      c.destroy();
      expect(p(0).signal?.aborted).toBe(true);
      p(0).resolve(resp()); await flush();
      expect(states).toHaveLength(before);
    });

    test('cancels the rate-limit resume timer and ignores later triggers', async () => {
      const c = createPlanPreviewController(opts);
      c.trigger(); await fire();
      p(0).reject({ status: 429, retryAfterSeconds: 5 }); await flush();
      c.destroy();
      await fire(10000);
      expect(mockPreview).toHaveBeenCalledTimes(1);
    });

    test('trigger after destroy does nothing', async () => {
      const c = createPlanPreviewController(opts);
      c.destroy();
      c.trigger(); await fire();
      expect(mockPreview).not.toHaveBeenCalled();
      expect(states).toHaveLength(0);
    });
  });

  test('an exception in onState does not break the controller', async () => {
    opts.onState = () => { throw new Error('dom gone'); };
    const c = createPlanPreviewController(opts);
    c.trigger(); await fire();
    p(0).resolve(resp()); await flush();
    c.trigger(); await fire();
    expect(mockPreview).toHaveBeenCalledTimes(2);
    expect(consoleErr).not.toHaveBeenCalled();
  });
});

describe('a ladder from selected recommendations (groups body)', () => {
  const grouped = (extra: Partial<PlanPreviewRequest> = {}): PlanPreviewRequest => ({
    ramp_schedule: 'weekly-25pct', notification_days_before: 3, target_accounts: ['a1'],
    groups: [{ provider: 'aws', service: 'ec2', term: 1, payment: 'no-upfront', coverage: 80, recommendation_ids: ['r1'] }], ...extra,
  });
  const start = (): PlanPreviewControllerOptions => { const c = createPlanPreviewController(opts); c.trigger(); return opts; };

  it('sends the request without flat service fields', async () => {
    current = grouped();
    start();
    await fire();
    expect(mockPreview).toHaveBeenCalledTimes(1);
    expect(sent(0).groups).toHaveLength(1);
  });

  it('says to select an account instead of sending a body the server refuses', async () => {
    current = grouped({ target_accounts: [] });
    start();
    await fire();
    expect(mockPreview).not.toHaveBeenCalled();
    expect(last()).toEqual({ kind: 'idle', reason: 'no_accounts' });
  });

  it('stays incomplete while a group has no service', async () => {
    current = grouped({ groups: [{ provider: 'aws', service: '', coverage: 80, recommendation_ids: ['r1'] }] });
    start();
    await fire();
    expect(mockPreview).not.toHaveBeenCalled();
    expect(last()).toEqual({ kind: 'idle', reason: 'incomplete' });
  });

  it.each([0, undefined])('stays incomplete while a group has coverage %s', async coverage => {
    current = grouped({ groups: [{ provider: 'aws', service: 'ec2', coverage, recommendation_ids: ['r1'] }] });
    start();
    await fire();
    expect(mockPreview).not.toHaveBeenCalled();
    expect(last()).toEqual({ kind: 'idle', reason: 'incomplete' });
  });
});

describe('a stored bound ladder (plan_id body)', () => {
  const stored = (extra: Partial<PlanPreviewRequest> = {}): PlanPreviewRequest => ({
    plan_id: '11111111-1111-1111-1111-111111111111', ramp_schedule: 'weekly-25pct', notification_days_before: 3, target_accounts: ['a1'], ...extra,
  });

  it('sends the request without service fields, the server owns them', async () => {
    current = stored();
    createPlanPreviewController(opts).trigger();
    await fire();
    expect(mockPreview).toHaveBeenCalledTimes(1);
    expect(sent(0).plan_id).toBe('11111111-1111-1111-1111-111111111111');
  });

  it('still needs a valid custom ramp', async () => {
    current = stored({ ramp_schedule: 'custom', custom_step_percent: 0, custom_interval_days: 7 });
    createPlanPreviewController(opts).trigger();
    await fire();
    expect(mockPreview).not.toHaveBeenCalled();
    expect(last()).toEqual({ kind: 'idle', reason: 'incomplete' });
  });
});

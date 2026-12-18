/**
 * Ladder timeline: planned purchases layout and UTC date filters (issue #753),
 * chart teardown on navigation (issue #667) and run progress (S13). Split from
 * ladder-timeline.test.ts to stay under the 500-line ceiling.
 */

// The harness registers the module mocks, so it must be imported first.
import { event, run, tokenColors } from './ladder-timeline-harness';
import { listAccountsMinimal } from '../api/accounts';
import { getLadderEvents, getLadderRuns, resolveLadderEvent, type LadderEvent, type LadderRun } from '../api/ladder';
import { initLadderTimeline, disposeLadderTimeline } from '../ladder-timeline';
import { canAccess } from '../permissions';
import { Chart } from 'chart.js';

beforeEach(() => {
  jest.clearAllMocks();
  Object.entries(tokenColors).forEach(([name, value]) => document.documentElement.style.setProperty(name, value));
  jest.mocked(canAccess).mockReturnValue(true);
  document.body.innerHTML = '<section id="timeline"></section>';
  jest.mocked(listAccountsMinimal).mockResolvedValue([{ id: 'account', name: 'Account', external_id: '123', provider: 'aws' }]);
  jest.mocked(getLadderEvents).mockResolvedValue([event]);
  jest.mocked(getLadderRuns).mockResolvedValue([run]);
});

describe('planned purchases layout and UTC date filters (issue #753)', () => {
  const date = (edge: 'from' | 'to'): HTMLInputElement => document.querySelector<HTMLInputElement>(`[data-date="${edge}"]`)!;
  const type = (edge: 'from' | 'to', value: string): void => { date(edge).value = value; date(edge).dispatchEvent(new Event('change')); };
  const error = (): HTMLElement => document.getElementById('ladder-timeline-date-error')!;
  const summary = (): string => document.querySelector('[data-summary]')!.textContent ?? '';

  test('renders its own card with labelled controls and plain-text UTC dates', async () => {
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    const card = document.querySelector('#timeline > fieldset.settings-category')!;
    expect(card.querySelector('legend')).toHaveTextContent('Planned purchases');
    card.querySelectorAll('.ladder-timeline-controls select, .ladder-timeline-controls input').forEach(control => {
      expect(card.querySelector(`label[for="${control.id}"]`)).not.toBeNull();
      expect(control.closest('.form-group')).not.toBeNull();
    });
    expect(card.querySelector('input[type="datetime-local"]')).toBeNull();
    expect(date('from').type).toBe('text');
    expect(date('from').value).toMatch(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}(:\d{2})?$/);
    expect(date('to')).toHaveAttribute('placeholder', 'YYYY-MM-DD HH:MM');
    expect(card.querySelector('[data-reset]')).toHaveClass('btn-tertiary');
  });

  test('valid dates filter and normalize; invalid dates are flagged and ignored until cleared', async () => {
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    type('from', '');
    type('to', '2029-12-31');
    expect(date('to').value).toBe('2029-12-31 23:59:59');
    expect(summary()).toContain('0 of 1');
    type('to', '2030-01-01');
    expect(summary()).toContain('1 of 1');
    type('to', '01.01.2029');
    expect(date('to')).toHaveAttribute('aria-invalid', 'true');
    expect(error()).not.toHaveClass('hidden');
    expect(error()).toHaveTextContent('To date "01.01.2029" is not a valid UTC date');
    expect(summary()).toContain('1 of 1');
    document.querySelector<HTMLButtonElement>('#timeline [data-reset]')!.click();
    expect(date('to')).not.toHaveAttribute('aria-invalid');
    expect(error()).toHaveClass('hidden');
    expect(date('to').value).toBe('');
  });
});

describe('chart teardown on navigation (issue #667)', () => {
  const chartInstance = (index: number): { destroy: jest.Mock } => jest.mocked(Chart).mock.results[index]!.value as { destroy: jest.Mock };

  test('dispose destroys the chart, stops pending loads and init builds a fresh one', async () => {
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    expect(Chart).toHaveBeenCalledTimes(1);
    let release!: (value: LadderEvent[]) => void;
    jest.mocked(getLadderEvents).mockImplementationOnce(() => new Promise(resolve => { release = resolve; }));
    document.querySelector<HTMLButtonElement>('[data-reload]')!.click();
    disposeLadderTimeline();
    expect(chartInstance(0).destroy).toHaveBeenCalled();
    release([event]);
    await Promise.resolve(); await Promise.resolve(); await Promise.resolve();
    expect(Chart).toHaveBeenCalledTimes(1);
    disposeLadderTimeline();
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    expect(Chart).toHaveBeenCalledTimes(2);
  });

  test('a hidden section is not initialized and releases the previous chart', async () => {
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    document.body.classList.add('hidden');
    const calls = jest.mocked(getLadderEvents).mock.calls.length;
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    document.body.classList.remove('hidden');
    expect(chartInstance(0).destroy).toHaveBeenCalled();
    expect(Chart).toHaveBeenCalledTimes(1);
    expect(listAccountsMinimal).toHaveBeenCalledTimes(1);
    expect(getLadderEvents).toHaveBeenCalledTimes(calls);
  });
});

describe('run progress (S13)', () => {
  const load = async (patch: Record<string, unknown>) => {
    jest.mocked(getLadderRuns).mockResolvedValue([{ ...run, ...patch } as LadderRun]);
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    const select = document.querySelector<HTMLSelectElement>('[data-filter="run_id"]')!;
    select.value = 'run'; select.dispatchEvent(new Event('change'));
    return document.querySelector<HTMLElement>('[data-run-progress]')!;
  };
  test('mixed counts omit zero buckets and highlight failed', async () => {
    const el = await load({ tranche_counts: { scheduled: 2, fired: 1, completed: 3, failed: 1, canceled: 0 } });
    expect(el.hidden).toBe(false);
    expect(el.textContent).toBe('Tranches: 2 scheduled, 1 fired, 3 completed, 1 failed.');
    expect(el.querySelector('.ladder-run-failed')!.textContent).toBe('1 failed');
    expect(el.querySelector('[data-status="canceled"]')).toBeNull();
  });
  test('all zero, missing and malformed render nothing', async () => {
    expect((await load({ tranche_counts: { scheduled: 0, fired: 0, completed: 0, failed: 0, canceled: 0 } })).hidden).toBe(true);
    expect((await load({})).hidden).toBe(true);
    const el = await load({ tranche_counts: { scheduled: '<img src=x onerror=alert(1)>', fired: -1, completed: 1.5, failed: NaN, evil: 5 } });
    expect(el.hidden).toBe(true);
    expect(el.querySelector('img')).toBeNull();
  });
  test('only failed is highlighted alone', async () => {
    const el = await load({ tranche_counts: { scheduled: 0, fired: 0, completed: 0, failed: 4, canceled: 0 } });
    expect(el.textContent).toBe('Tranches: 4 failed.');
    expect(el.querySelectorAll('.ladder-run-failed')).toHaveLength(1);
  });
  test('delayed first step true, false and missing', async () => {
    const on = await load({ delayed_first_step: true });
    expect(on.hidden).toBe(false);
    expect(on.querySelector('[data-delayed]')!.textContent).toBe('Delayed first step');
    expect(on.querySelector('[data-delayed]')!.getAttribute('title')).toBe('Delayed first step');
    expect(on.textContent).toBe('Delayed first step: The first tranche is scheduled later than the 24 hour fire window after the run started, so it will not be claimed and this ramp will not buy.');
    expect((await load({ delayed_first_step: false })).hidden).toBe(true);
    expect((await load({})).hidden).toBe(true);
  });
  test('counts and delayed flag combine', async () => {
    const el = await load({ tranche_counts: { scheduled: 1, fired: 0, completed: 0, failed: 0, canceled: 0 }, delayed_first_step: true });
    expect(el.textContent).toContain('Tranches: 1 scheduled. Delayed first step: ');
  });
  test('switching runs replaces then clears the paragraph', async () => {
    const run2 = { ...run, id: 'run2', tranche_counts: { scheduled: 0, fired: 0, completed: 5, failed: 0, canceled: 0 } };
    const run1 = { ...run, tranche_counts: { scheduled: 3, fired: 0, completed: 0, failed: 0, canceled: 0 }, delayed_first_step: true };
    jest.mocked(getLadderEvents).mockResolvedValue([event, { ...event, id: 'two', run_id: 'run2' }]);
    jest.mocked(getLadderRuns).mockResolvedValue([run1, run2] as LadderRun[]);
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    const select = document.querySelector<HTMLSelectElement>('[data-filter="run_id"]')!;
    const el = document.querySelector<HTMLElement>('[data-run-progress]')!;
    const pick = (value: string) => { select.value = value; select.dispatchEvent(new Event('change')); };
    pick('run');
    expect(el.textContent).toContain('3 scheduled');
    expect(el.querySelector('[data-delayed]')).not.toBeNull();
    pick('run2');
    expect(el.textContent).toBe('Tranches: 5 completed.');
    pick('');
    expect(el.hidden).toBe(true);
    expect(el.textContent).toBe('');
  });
});

describe('timeline copy and fired tranche resolve (L-05)', () => {
  const flush = async (): Promise<void> => { for (let i = 0; i < 6; i++) await Promise.resolve(); };
  const firedEvent: LadderEvent = { ...event, id: 'fired-1', status: 'fired', execution_id: 'exec-1' };

  test('timeline and editor copy accurately reflect default-off automated execution', async () => {
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    const help = document.querySelector('.ladder-timeline .settings-help')!.textContent ?? '';
    expect(help).not.toContain('not executed yet');
    expect(help).toContain('Auto Approve');

    document.querySelector<HTMLButtonElement>('[data-event]')!.click();
    const modalText = document.querySelector('.ladder-event-editor')!.textContent ?? '';
    expect(modalText).not.toContain('Purchases are not executed by this editor');
    expect(modalText).toContain('Auto Approve');
    document.querySelector<HTMLButtonElement>('.ladder-event-editor [data-cancel]')!.click();
  });

  test('Resolve button renders only for fired tranches when execute:purchases is granted', async () => {
    jest.mocked(getLadderEvents).mockResolvedValue([event, firedEvent, { ...event, id: 'failed-1', status: 'failed' }]);
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    document.querySelector<HTMLButtonElement>('[data-reset]')!.click();
    expect(document.querySelector('[data-resolve="one"]')).toBeNull();
    expect(document.querySelector('[data-resolve="failed-1"]')).toBeNull();
    expect(document.querySelector('[data-resolve="fired-1"]')).not.toBeNull();

    jest.mocked(canAccess).mockImplementation((action, resource) => !(action === 'execute' && resource === 'purchases'));
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    document.querySelector<HTMLButtonElement>('[data-reset]')!.click();
    expect(document.querySelector('[data-resolve="fired-1"]')).toBeNull();
  });

  test('Resolve modal validates reason, supports cloud_check, guards double submit, and reloads on success', async () => {
    let finish!: (res: Awaited<ReturnType<typeof resolveLadderEvent>>) => void;
    jest.mocked(resolveLadderEvent).mockImplementation(() => new Promise(resolve => { finish = resolve; }));
    jest.mocked(getLadderEvents).mockResolvedValue([firedEvent]);
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    document.querySelector<HTMLButtonElement>('[data-reset]')!.click();

    document.querySelector<HTMLButtonElement>('[data-resolve="fired-1"]')!.click();
    const modal = document.querySelector('.ladder-tranche-resolver')!;
    expect(modal).not.toBeNull();
    const form = modal.querySelector<HTMLFormElement>('form')!;
    const reason = modal.querySelector<HTMLTextAreaElement>('#ladder-resolve-reason')!;
    const alert = modal.querySelector<HTMLElement>('#ladder-resolve-error')!;

    reason.value = 'too short';
    form.dispatchEvent(new Event('submit', { cancelable: true }));
    expect(alert.textContent).toContain('10 to 300');
    expect(resolveLadderEvent).not.toHaveBeenCalled();

    reason.value = 'verified no purchase exists in AWS console';
    const ack = modal.querySelector<HTMLInputElement>('#ladder-resolve-ack')!;
    ack.checked = true;
    ack.dispatchEvent(new Event('change'));
    const region = modal.querySelector<HTMLInputElement>('#ladder-resolve-region')!;
    region.value = 'us-east-1';
    form.dispatchEvent(new Event('submit', { cancelable: true }));
    form.dispatchEvent(new Event('submit', { cancelable: true }));
    expect(resolveLadderEvent).toHaveBeenCalledTimes(1);
    expect(resolveLadderEvent).toHaveBeenCalledWith('fired-1', expect.objectContaining({
      outcome: 'failed',
      reason: 'verified no purchase exists in AWS console',
      acknowledge_unknown_outcome: true,
      cloud_check: expect.objectContaining({
        checked_account_id: '123',
        checked_region: 'us-east-1',
        checked_service: 'compute-sp',
      }),
    }));

    finish({ id: 'fired-1', status: 'failed', status_reason: 'operator:failed:unverified', replayed: false });
    await flush();
    expect(document.querySelector('.ladder-tranche-resolver')).toBeNull();
    expect(getLadderEvents).toHaveBeenCalledTimes(2);
  });

  test('Resolve error retains draft in modal', async () => {
    jest.mocked(resolveLadderEvent).mockRejectedValue(new Error('Conflict: tranche changed'));
    jest.mocked(getLadderEvents).mockResolvedValue([firedEvent]);
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    document.querySelector<HTMLButtonElement>('[data-reset]')!.click();
    document.querySelector<HTMLButtonElement>('[data-resolve="fired-1"]')!.click();

    const modal = document.querySelector('.ladder-tranche-resolver')!;
    const reason = modal.querySelector<HTMLTextAreaElement>('#ladder-resolve-reason')!;
    reason.value = 'verified no purchase exists in AWS console';
    modal.querySelector<HTMLFormElement>('form')!.dispatchEvent(new Event('submit', { cancelable: true }));
    await flush();
    expect(document.querySelector('.ladder-tranche-resolver')).not.toBeNull();
    expect(modal.querySelector('#ladder-resolve-error')!.textContent).toContain('Conflict: tranche changed');
    expect(reason.value).toBe('verified no purchase exists in AWS console');
  });

  test('Resolve modal close-X dismisses without console.error', async () => {
    const errSpy = jest.spyOn(console, 'error').mockImplementation(() => undefined);
    try {
      jest.mocked(getLadderEvents).mockResolvedValue([firedEvent]);
      await initLadderTimeline(document.getElementById('timeline')!, [], false);
      document.querySelector<HTMLButtonElement>('[data-reset]')!.click();
      document.querySelector<HTMLButtonElement>('[data-resolve="fired-1"]')!.click();

      const modal = document.querySelector('.ladder-tranche-resolver')!;
      expect(modal.querySelector('#ladder-resolve-close-btn')).not.toBeNull();
      modal.querySelector<HTMLButtonElement>('.modal-header .modal-close')!.click();
      expect(document.querySelector('.ladder-tranche-resolver')).toBeNull();
      expect(errSpy).not.toHaveBeenCalled();
    } finally {
      errSpy.mockRestore();
    }
  });

  test('Resolve modal rejects bad account/region, future checked_at, and ignores Escape while pending', async () => {
    let rejectResolve!: (e: Error) => void;
    jest.mocked(resolveLadderEvent).mockImplementation(() => new Promise((_, reject) => { rejectResolve = reject; }));
    jest.mocked(getLadderEvents).mockResolvedValue([firedEvent]);
    await initLadderTimeline(document.getElementById('timeline')!, [], false);
    document.querySelector<HTMLButtonElement>('[data-reset]')!.click();
    document.querySelector<HTMLButtonElement>('[data-resolve="fired-1"]')!.click();

    const modal = document.querySelector<HTMLElement>('.ladder-tranche-resolver')!;
    const form = modal.querySelector<HTMLFormElement>('form')!;
    const reason = modal.querySelector<HTMLTextAreaElement>('#ladder-resolve-reason')!;
    const ack = modal.querySelector<HTMLInputElement>('#ladder-resolve-ack')!;
    const acct = modal.querySelector<HTMLInputElement>('#ladder-resolve-account')!;
    const region = modal.querySelector<HTMLInputElement>('#ladder-resolve-region')!;
    const checkedAt = modal.querySelector<HTMLInputElement>('#ladder-resolve-checked-at')!;
    const alert = modal.querySelector<HTMLElement>('#ladder-resolve-error')!;

    reason.value = 'verified no purchase exists in AWS console';
    ack.checked = true;
    ack.dispatchEvent(new Event('change'));

    // Invalid account ID
    acct.value = 'bad account!';
    region.value = 'us-east-1';
    form.dispatchEvent(new Event('submit', { cancelable: true }));
    expect(alert.textContent).toContain('valid account ID');
    expect(resolveLadderEvent).not.toHaveBeenCalled();

    // Invalid region (uppercase/spaces)
    acct.value = '123456789012';
    region.value = 'US East';
    form.dispatchEvent(new Event('submit', { cancelable: true }));
    expect(alert.textContent).toContain('valid account ID');
    expect(resolveLadderEvent).not.toHaveBeenCalled();

    // Future checked_at
    region.value = 'us-east-1';
    checkedAt.value = '2099-01-01T00:00:00';
    form.dispatchEvent(new Event('submit', { cancelable: true }));
    expect(alert.textContent).toContain('not in the future');
    expect(resolveLadderEvent).not.toHaveBeenCalled();

    // Valid submit enters pending state and blocks Escape until settled
    checkedAt.value = '2026-01-01T00:00:00';
    form.dispatchEvent(new Event('submit', { cancelable: true }));
    expect(resolveLadderEvent).toHaveBeenCalledTimes(1);
    const closeX = modal.querySelector<HTMLButtonElement>('.modal-header .modal-close')!;
    expect(closeX.disabled).toBe(true);
    modal.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    expect(document.querySelector('.ladder-tranche-resolver')).not.toBeNull();

    rejectResolve(new Error('Server error'));
    await flush();
    expect(closeX.disabled).toBe(false);
    modal.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
    expect(document.querySelector('.ladder-tranche-resolver')).toBeNull();
  });
});

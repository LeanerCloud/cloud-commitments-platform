// The Automation card's informational lines (global switch, 4-eyes) and the footer's armed summary with its
// steps-1/2 warning. Runs against the real index.html.
import { setupHtmlDom } from './html-harness';
import { openNewPlanModal, closePlanModal, setupPlanHandlers, _resetRampHandlersForTest } from '../plans';
import { editPlan } from '../plansflow/planEdit';
import { setPlanPreviewState } from '../plansflow/planAutomationInfo';
import type { PlanPreviewResponse } from '../api/types-plans-history';
import type { PlanPreviewState } from '../plan-preview-data';
import { formatDate } from '../utils';
import { okResponse } from './mocks/planPreviewFixture';
import { plansState } from '../plansflow/plansState';
import { updatePlanAccountIdsField } from '../plansflow/planAccounts';
import * as api from '../api';
import * as state from '../state';

jest.mock('../api', () => ({
  getPlan: jest.fn(), createPlan: jest.fn(), getConfig: jest.fn(),
  listPlanAccounts: jest.fn().mockResolvedValue([]), listAccountsMinimal: jest.fn().mockResolvedValue([]),
}));
jest.mock('../state', () => ({
  getCurrentUser: jest.fn(),
  subscribeProvider: jest.fn().mockReturnValue(() => {}), subscribeAccount: jest.fn().mockReturnValue(() => {}),
}));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

const PURCHASER = { id: 'u-1', email: 'p@example.com', effectivePermissions: [{ action: 'execute', resource: 'purchases' }, { action: 'view', resource: 'config' }] };
const NO_CONFIG = { id: 'u-2', email: 'q@example.com', effectivePermissions: [{ action: 'execute', resource: 'purchases' }] };
const NON_FAKED = ['hrtime', 'nextTick', 'performance', 'queueMicrotask', 'requestAnimationFrame', 'cancelAnimationFrame', 'requestIdleCallback', 'cancelIdleCallback', 'setImmediate', 'clearImmediate', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] as const;

const el = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;
const shown = (id: string): string => (el(id).classList.contains('hidden') ? '' : el(id).textContent ?? '');
const summary = (): string => shown('plan-armed-summary-text');
const warning = (): string => shown('plan-armed-warning');
const flush = async (): Promise<void> => { await Promise.resolve(); await Promise.resolve(); };
function set(id: string, value: string, event = 'input'): void {
  const input = el<HTMLInputElement>(id);
  input.value = value;
  input.dispatchEvent(new Event(event, { bubbles: true }));
}
function toggle(id: string, checked: boolean): void {
  const input = el<HTMLInputElement>(id);
  input.checked = checked;
  input.dispatchEvent(new Event('change', { bubbles: true }));
}
function chooseRamp(value: string): void {
  const radio = document.querySelector<HTMLInputElement>(`input[name="ramp-schedule"][value="${value}"]`)!;
  radio.checked = true;
  radio.dispatchEvent(new Event('change', { bubbles: true }));
}
function configIs(global: Record<string, unknown>): void { (api.getConfig as jest.Mock).mockResolvedValue({ global }); }
async function openArmed(cap = '5000'): Promise<void> {
  openNewPlanModal();
  await flush();
  plansState.planSelectedAccounts = [{ id: 'a1', name: 'Prod', external_id: '111' }];
  updatePlanAccountIdsField();
  set('plan-max-step-commitment', cap);
}

beforeEach(() => {
  jest.useFakeTimers({ now: new Date('2026-12-03T10:30:00Z'), doNotFake: [...NON_FAKED] });
  jest.clearAllMocks();
  setupHtmlDom();
  _resetRampHandlersForTest();
  setupPlanHandlers();
  plansState.pendingPlanRecommendations = [];
  plansState.planSelectedAccounts = [];
  const store = new Map<string, string>();
  const session = sessionStorage as unknown as Record<'getItem' | 'setItem' | 'removeItem', jest.Mock>;
  session.getItem.mockImplementation((k: string) => store.get(k) ?? null);
  session.setItem.mockImplementation((k: string, v: string) => { store.set(k, v); });
  session.removeItem.mockImplementation((k: string) => { store.delete(k); });
  (state.getCurrentUser as jest.Mock).mockReturnValue(PURCHASER);
  configIs({ auto_purchase_enabled: true });
});
afterEach(() => { closePlanModal(); setPlanPreviewState(null); jest.useRealTimers(); });

const linkIn = (id: string): HTMLAnchorElement | null => el(id).querySelector('a');

describe('Global Auto-Purchase link', () => {
  it('links the setting name in the off line and the armed summary, to a new tab', async () => {
    configIs({ auto_purchase_enabled: false });
    await openArmed();
    for (const id of ['plan-auto-purchase-state', 'plan-armed-summary-text']) {
      const a = linkIn(id)!;
      expect(a.textContent).toBe('Global Auto-Purchase');
      expect(a.getAttribute('href')).toBe('/admin/purchasing#global-auto-purchase');
      expect(a.target).toBe('_blank');
      expect(a.rel).toBe('noopener');
    }
  });

  it('adds no link when the switch is on, the state is unavailable or the read failed', async () => {
    await openArmed();
    expect(linkIn('plan-auto-purchase-state')).toBeNull();
    closePlanModal();
    (state.getCurrentUser as jest.Mock).mockReturnValue(NO_CONFIG);
    await openArmed();
    expect(linkIn('plan-auto-purchase-state')).toBeNull();
    expect(linkIn('plan-armed-summary-text')).toBeNull();
    closePlanModal();
    (state.getCurrentUser as jest.Mock).mockReturnValue(PURCHASER);
    (api.getConfig as jest.Mock).mockRejectedValue(new Error('down'));
    await openArmed();
    expect(linkIn('plan-auto-purchase-state')).toBeNull();
  });

  it('leaves the link node untouched when the same state renders again', async () => {
    configIs({ auto_purchase_enabled: false });
    await openArmed();
    const a = linkIn('plan-auto-purchase-state')!;
    set('plan-max-step-commitment', '6000');
    expect(linkIn('plan-auto-purchase-state')).toBe(a);
  });
});

describe('returning to an open ladder modal', () => {
  const comeBack = async (): Promise<void> => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'visible' });
    document.dispatchEvent(new Event('visibilitychange'));
    await flush();
  };

  it('re-reads the switch without blanking the line while the read is pending, then shows the new state', async () => {
    configIs({ auto_purchase_enabled: false });
    await openArmed();
    const before = (api.getConfig as jest.Mock).mock.calls.length;
    let resolve!: (v: unknown) => void;
    (api.getConfig as jest.Mock).mockReturnValue(new Promise((r) => { resolve = r; }));
    const text = el('plan-auto-purchase-state').textContent;
    await comeBack();
    expect((api.getConfig as jest.Mock).mock.calls.length).toBe(before + 1);
    expect(text).not.toBe('');
    expect(el('plan-auto-purchase-state').textContent).toBe(text);
    resolve({ global: { auto_purchase_enabled: true } });
    await flush();
    expect(shown('plan-auto-purchase-state')).toBe('Global Auto-Purchase is on.');
  });

  it('does not read while the ladder modal is closed', async () => {
    configIs({ auto_purchase_enabled: false });
    await openArmed();
    closePlanModal();
    const before = (api.getConfig as jest.Mock).mock.calls.length;
    await comeBack();
    expect((api.getConfig as jest.Mock).mock.calls.length).toBe(before);
  });
});

describe('informational gate lines', () => {
  it('says the global switch is on', async () => {
    await openArmed();
    expect(shown('plan-auto-purchase-state')).toBe('Global Auto-Purchase is on.');
    expect(shown('plan-four-eyes-state')).toBe('');
    expect(el('plan-auto-purchase-state').classList.contains('plan-info-warn')).toBe(false);
  });

  it('says the ladder saves but nothing buys while the global switch is off, and leaves Save enabled', async () => {
    configIs({ auto_purchase_enabled: false });
    await openArmed();
    expect(shown('plan-auto-purchase-state')).toBe('Global Auto-Purchase is off. The ladder will save, but no step runs automatically until an admin turns it on.');
    expect((document.querySelector('button[type="submit"][form="plan-form"]') as HTMLButtonElement).disabled).toBe(false);
    expect(el('plan-auto-purchase-state').classList.contains('plan-info-warn')).toBe(true);
  });

  it('says the state is unavailable to a user without view:config, without calling the API', async () => {
    (state.getCurrentUser as jest.Mock).mockReturnValue(NO_CONFIG);
    await openArmed();
    expect(api.getConfig).not.toHaveBeenCalled();
    expect(shown('plan-auto-purchase-state')).toBe('Global Auto-Purchase state is unavailable to you; the ladder saves either way.');
  });

  it('explains the second approver and the purchase delay when 4-eyes is on', async () => {
    configIs({ auto_purchase_enabled: true, require_different_approver: true, purchase_delay_hours: 48 });
    await openArmed();
    expect(shown('plan-four-eyes-state')).toBe('Each step still waits for a second approver (4-eyes approval is on), plus the purchase delay after approval (48 hours).');
  });

  it('leaves the delay clause out when the delay is 0, and the whole line out while the box is unticked', async () => {
    configIs({ auto_purchase_enabled: true, require_different_approver: true, purchase_delay_hours: 0 });
    await openArmed();
    expect(shown('plan-four-eyes-state')).toBe('Each step still waits for a second approver (4-eyes approval is on).');
    toggle('plan-auto-purchase', false);
    expect(shown('plan-four-eyes-state')).toBe('');
  });
});

describe('armed summary', () => {
  it('is hidden until the ladder would be armed: box, Enabled and a valid cap', async () => {
    openNewPlanModal();
    await flush();
    expect(summary()).toBe('');
    set('plan-max-step-commitment', '5000');
    expect(summary()).not.toBe('');
    toggle('plan-enabled', false);
    expect(summary()).toBe('');
    toggle('plan-enabled', true);
    toggle('plan-auto-purchase', false);
    expect(summary()).toBe('');
    toggle('plan-auto-purchase', true);
    set('plan-max-step-commitment', '12x');
    expect(summary()).toBe('');
    expect(el('plan-armed-summary').classList.contains('hidden')).toBe(true);
  });

  it('is hidden while the Savings Plans gate blocks Save', async () => {
    await openArmed();
    set('plan-service', 'savings-plans-compute', 'change');
    chooseRamp('weekly-25pct');
    expect(summary()).toBe('');
  });

  it('is a polite live region in the footer, next to the buttons', () => {
    const box = el('plan-armed-summary');
    expect(box.getAttribute('aria-live')).toBe('polite');
    expect(box.getAttribute('role')).toBe('status');
    expect(box.parentElement?.classList.contains('modal-buttons')).toBe(true);
  });

  it('states the limit and the Immediate first-purchase date', async () => {
    await openArmed();
    expect(summary()).toBe('Will buy automatically up to $5,000 per step. First purchase on or after Dec 6, 2026 (UTC), after a 3-day notice.');
    expect(warning()).toBe('');
  });

  it('formats a limit with cents to the cent', async () => {
    await openArmed('1234.5');
    expect(summary()).toContain('up to $1,234.50 per step');
  });

  it('follows the notice days', async () => {
    await openArmed();
    set('plan-notify-days', '1');
    expect(summary()).toContain('Dec 4, 2026 (UTC), after a 1-day notice');
    set('plan-notify-days', '30');
    expect(summary()).toContain('Jan 2, 2027 (UTC), after a 30-day notice');
  });

  it('drops the date sentence while the notice days are invalid', async () => {
    await openArmed();
    set('plan-notify-days', '0');
    expect(summary()).toBe('Will buy automatically up to $5,000 per step.');
  });

  it('does not warn for weekly or monthly ramps once steps are spaced by the full interval', async () => {
    await openArmed();
    chooseRamp('weekly-25pct');
    expect(summary()).toContain('First purchase on or after Dec 10, 2026 (UTC)');
    expect(warning()).toBe('');
    chooseRamp('monthly-10pct');
    expect(warning()).toBe('');
    set('plan-notify-days', '30');
    expect(warning()).toBe('');
  });

  it('does not warn for the Immediate ramp', async () => {
    await openArmed();
    chooseRamp('weekly-25pct');
    chooseRamp('immediate');
    expect(warning()).toBe('');
  });

  it.each([
    ['2', '3', ''],
    ['3', '3', ''],
    ['7', '3', ''],
    ['14', '3', ''],
  ])('custom interval %s days with notice %s: warning %j', async (interval, notice, expected) => {
    await openArmed();
    chooseRamp('custom');
    set('ramp-interval-days', interval);
    set('plan-notify-days', notice);
    if (expected === '') expect(warning()).toBe(''); else expect(warning()).toContain(expected);
  });

  it('does not warn for a one-step custom ramp, and drops the summary date while the step percent is invalid', async () => {
    await openArmed();
    chooseRamp('custom');
    set('ramp-interval-days', '7');
    set('ramp-step-percent', '60');
    expect(warning()).toBe('');
    set('ramp-step-percent', '0');
    expect(summary()).toBe('Will buy automatically up to $5,000 per step.');
  });

  it('on edit states the limit only: the saved schedule keeps its own dates', async () => {
    (api.getPlan as jest.Mock).mockResolvedValue({
      id: 'plan-1', name: 'Saved', enabled: true, auto_purchase: true, max_step_commitment: 750, notification_days_before: 3,
      services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
      ramp_schedule: { type: 'weekly', percent_per_step: 25, step_interval_days: 7 },
    });
    await editPlan('plan-1');
    expect(summary()).toBe('Will buy automatically up to $750 per step.');
    expect(warning()).toBe('');
  });

  it('hedges the wording while the global switch is off, with no date or warning', async () => {
    configIs({ auto_purchase_enabled: false });
    await openArmed();
    chooseRamp('weekly-25pct');
    expect(summary()).toBe('Nothing buys automatically while Global Auto-Purchase is off. Once it is on, this ladder buys up to $5,000 per step.');
    expect(warning()).toBe('');
  });

  it('says "if the global switch is on" when the state is unknown, keeping the date', async () => {
    (state.getCurrentUser as jest.Mock).mockReturnValue(NO_CONFIG);
    await openArmed();
    expect(summary()).toBe('Will buy automatically up to $5,000 per step if Global Auto-Purchase is on. First purchase on or after Dec 6, 2026 (UTC), after a 3-day notice.');
  });

  it('rewrites a live region only when its text changes', async () => {
    await openArmed();
    const observer = new MutationObserver(() => {});
    observer.observe(el('plan-armed-summary'), { childList: true, characterData: true, subtree: true });
    observer.observe(el('plan-auto-purchase-state'), { childList: true, characterData: true, subtree: true });
    observer.takeRecords();
    set('plan-max-step-commitment', '5000');
    set('plan-name', 'Another name');
    expect(observer.takeRecords()).toHaveLength(0);
    set('plan-max-step-commitment', '6000');
    expect(observer.takeRecords().length).toBeGreaterThan(0);
    observer.disconnect();
  });

  describe('the priced preview', () => {
    const priced = (patch: Partial<PlanPreviewResponse> = {}): PlanPreviewState => ({ kind: 'ok', response: { ...okResponse, ...patch } });
    const cap = (): string => shown('plan-preview-cap-state');
    const currency = (): string => shown('plan-preview-currency-state');

    it('never hides the panel: one date set comes from the preview, so the old footer-only class is gone', async () => {
      await openArmed();
      expect(el('plan-modal').className).not.toContain('plan-footer-has-dates');
      setPlanPreviewState(priced());
      expect(el('plan-modal').className).not.toContain('plan-footer-has-dates');
    });

    it('quotes the first step that buys when earlier steps buy nothing', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      setPlanPreviewState(priced({ steps: okResponse.steps.map((s, i) => (i === 0 ? { ...s, no_purchase_reason: 'target_met' as const } : s)) }));
      expect(summary()).toContain(`First purchase on or after ${formatDate(okResponse.steps[1]!.date)} (UTC)`);
    });

    it('says no step buys anything instead of quoting a date, when the preview has none', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      setPlanPreviewState(priced({ steps: okResponse.steps.map(s => ({ ...s, no_purchase_reason: 'stalled_after_failure' as const })) }));
      expect(summary()).toBe('Will buy automatically up to $5,000 per step. No step in this preview buys anything.');
      expect(warning()).toBe('');
    });

    it('drops the steps 1 and 2 gap warning when step 1 buys nothing', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      setPlanPreviewState(priced({ steps: [
        { ...okResponse.steps[0]!, date: '2026-12-12', no_purchase_reason: 'target_met' as const },
        { ...okResponse.steps[1]!, date: '2026-12-13' },
        ...okResponse.steps.slice(2),
      ] }));
      expect(summary()).toContain('First purchase on or after Dec 13, 2026 (UTC)');
      expect(warning()).toBe('');
    });

    it('drops the steps 1 and 2 gap warning when step 2 buys nothing', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      setPlanPreviewState(priced({ steps: [
        { ...okResponse.steps[0]!, date: '2026-12-12' },
        { ...okResponse.steps[1]!, date: '2026-12-13', no_purchase_reason: 'target_met' as const },
        ...okResponse.steps.slice(2),
      ] }));
      expect(warning()).toBe('');
    });

    it('quotes the preview step dates in the summary and warns only if step 1 delay compresses the gap', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      const clientDate = formatDate('2026-12-10');
      expect(summary()).toContain(clientDate);
      setPlanPreviewState(priced());
      expect(summary()).toContain(`First purchase on or after ${formatDate('2026-12-09')} (UTC)`);
      expect(summary()).not.toContain(clientDate);
      expect(warning()).toBe('');
      setPlanPreviewState(priced({
        steps: [
          { ...okResponse.steps[0]!, date: '2026-12-12' },
          ...okResponse.steps.slice(1),
        ],
      }));
      expect(warning()).toBe(`Steps 1 and 2 buy only 4 days apart (${formatDate('2026-12-12')}, ${formatDate('2026-12-16')}) because step 1 is delayed.`);
    });

    it('falls back to the client rule when the preview goes away', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      setPlanPreviewState(priced());
      setPlanPreviewState(null);
      expect(summary()).toContain(formatDate('2026-12-10'));
    });

    it('drops the preview dates while a request is pending, so a stale date is never quoted', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      setPlanPreviewState(priced());
      set('plan-notify-days', '10');
      setPlanPreviewState({ kind: 'loading' });
      expect(summary()).toContain(`First purchase on or after ${formatDate('2026-12-13')} (UTC), after a 10-day notice.`);
      expect(warning()).toBe('');
    });

    it('ignores an ok status whose money fields are missing', async () => {
      await openArmed('5000');
      chooseRamp('weekly-25pct');
      setPlanPreviewState({ kind: 'ok', response: { ...okResponse, steps: okResponse.steps.map(s => ({ ...s, monthly_savings: null })) } });
      expect(cap()).toBe('');
      expect(summary()).toContain(formatDate('2026-12-10'));
    });

    it('ignores an unpriced preview', async () => {
      await openArmed();
      chooseRamp('weekly-25pct');
      setPlanPreviewState({ kind: 'ok', response: { ...okResponse, amount_status: 'no_recommendations' } });
      expect(summary()).toContain(formatDate('2026-12-10'));
    });

    it('says a step is above the limit, and leaves Save enabled', async () => {
      await openArmed('5000');
      setPlanPreviewState(priced());
      expect(cap()).toBe('Step 1 commits $16,800, above the limit, so it will not be bought automatically.');
      expect((document.querySelector('button[type="submit"][form="plan-form"]') as HTMLButtonElement).disabled).toBe(false);
      set('plan-max-step-commitment', '20000');
      expect(cap()).toBe('');
    });

    it('does not flag a step that commits exactly the limit', async () => {
      await openArmed('16800');
      setPlanPreviewState(priced());
      expect(cap()).toBe('');
    });

    it('says the USD limit cannot be checked for another currency, and not the step line', async () => {
      await openArmed('5000');
      setPlanPreviewState(priced({ currency: 'EUR' }));
      expect(currency()).toBe('These recommendations are priced in EUR; the USD limit cannot be checked, so no step will be bought automatically.');
      expect(cap()).toBe('');
    });

    it('shows neither line for a manual ladder', async () => {
      await openArmed('5000');
      setPlanPreviewState(priced());
      toggle('plan-auto-purchase', false);
      expect([cap(), currency()]).toEqual(['', '']);
    });

    it('keeps no date on an edit of an armed ladder, whose summary states the limit only', async () => {
      (api.getPlan as jest.Mock).mockResolvedValue({
        id: 'plan-1', name: 'Saved', enabled: true, auto_purchase: true, max_step_commitment: 750, notification_days_before: 3,
        services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
        ramp_schedule: { type: 'weekly', percent_per_step: 25, step_interval_days: 7 },
      });
      await editPlan('plan-1');
      setPlanPreviewState(priced());
      expect(summary()).toBe('Will buy automatically up to $750 per step.');
    });
  });
});

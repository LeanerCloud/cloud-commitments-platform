// The Automation card's informational lines (global switch, 4-eyes) and the footer's armed summary with its
// steps-1/2 warning. Runs against the real index.html.
import { setupHtmlDom } from './html-harness';
import { openNewPlanModal, closePlanModal, setupPlanHandlers, _resetRampHandlersForTest } from '../plans';
import { editPlan } from '../plansflow/planEdit';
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
afterEach(() => { closePlanModal(); jest.useRealTimers(); });

describe('informational gate lines', () => {
  it('says the global switch is on', async () => {
    await openArmed();
    expect(shown('plan-auto-purchase-state')).toBe('Global Auto-Purchase is on.');
    expect(shown('plan-four-eyes-state')).toBe('');
    expect(el('plan-auto-purchase-state').classList.contains('plan-info-warn')).toBe(false);
  });

  it('says the plan saves but nothing buys while the global switch is off, and leaves Save enabled', async () => {
    configIs({ auto_purchase_enabled: false });
    await openArmed();
    expect(shown('plan-auto-purchase-state')).toBe('Global Auto-Purchase is off. The plan will save, but no step runs automatically until an admin turns it on in Settings.');
    expect((document.querySelector('button[type="submit"][form="plan-form"]') as HTMLButtonElement).disabled).toBe(false);
    expect(el('plan-auto-purchase-state').classList.contains('plan-info-warn')).toBe(true);
  });

  it('says the state is unavailable to a user without view:config, without calling the API', async () => {
    (state.getCurrentUser as jest.Mock).mockReturnValue(NO_CONFIG);
    await openArmed();
    expect(api.getConfig).not.toHaveBeenCalled();
    expect(shown('plan-auto-purchase-state')).toBe('Global Auto-Purchase state is unavailable to you; the plan saves either way.');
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
  it('is hidden until the plan would be armed: box, Enabled and a valid cap', async () => {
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

  it('warns that weekly steps 1 and 2 are only the notice apart', async () => {
    await openArmed();
    chooseRamp('weekly-25pct');
    expect(summary()).toContain('First purchase on or after Dec 10, 2026 (UTC)');
    expect(warning()).toBe('Steps 1 and 2 buy only 3 days apart (Dec 10, 2026, Dec 13, 2026) because of a known scheduling issue; untick Auto-Purchase or use the Immediate ramp to avoid it.');
  });

  it('warns for monthly, and not once the notice reaches the interval', async () => {
    await openArmed();
    chooseRamp('monthly-10pct');
    expect(warning()).toContain('only 3 days apart');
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
    ['7', '3', 'only 3 days apart'],
    ['14', '3', 'only 3 days apart'],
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
    expect(summary()).toBe('Nothing buys automatically while the global switch is off. Once it is on, this plan buys up to $5,000 per step.');
    expect(warning()).toBe('');
  });

  it('says "if the global switch is on" when the state is unknown, keeping the date', async () => {
    (state.getCurrentUser as jest.Mock).mockReturnValue(NO_CONFIG);
    await openArmed();
    expect(summary()).toBe('Will buy automatically up to $5,000 per step if the global switch is on. First purchase on or after Dec 6, 2026 (UTC), after a 3-day notice.');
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

  describe('the preview panel dates', () => {
    const hidden = (): boolean => el('plan-modal').classList.contains('plan-footer-has-dates');

    it('are hidden while the footer shows dates, so two date sets never disagree', async () => {
      await openArmed();
      expect(hidden()).toBe(true);
      toggle('plan-auto-purchase', false);
      expect(hidden()).toBe(false);
    });

    it('stay on an edit of an armed plan, whose summary states the limit only', async () => {
      (api.getPlan as jest.Mock).mockResolvedValue({
        id: 'plan-1', name: 'Saved', enabled: true, auto_purchase: true, max_step_commitment: 750, notification_days_before: 3,
        services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
        ramp_schedule: { type: 'weekly', percent_per_step: 25, step_interval_days: 7 },
      });
      await editPlan('plan-1');
      expect(summary()).toBe('Will buy automatically up to $750 per step.');
      expect(hidden()).toBe(false);
    });

    it('stay when the summary has no dates: global off or no summary', async () => {
      configIs({ auto_purchase_enabled: false });
      await openArmed();
      expect(hidden()).toBe(false);
      closePlanModal();
      configIs({ auto_purchase_enabled: true });
      openNewPlanModal();
      await flush();
      expect(hidden()).toBe(false);
    });
  });
});

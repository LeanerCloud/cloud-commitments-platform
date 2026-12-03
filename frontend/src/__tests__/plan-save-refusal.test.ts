// A purchaser whose grant cannot arm gets a 403 on Save: it is shown inside the Automation card, and a new plan
// can be saved as a manual plan once. Runs against the real index.html.
import { setupHtmlDom } from './html-harness';
import { openNewPlanModal, closePlanModal, setupPlanHandlers, _resetRampHandlersForTest } from '../plans';
import { editPlan } from '../plansflow/planEdit';
import { savePlan, savePlanAsManual } from '../plansflow/planSave';
import { showToast } from '../toast';
import { plansState } from '../plansflow/plansState';
import { updatePlanAccountIdsField } from '../plansflow/planAccounts';
import * as api from '../api';
import * as state from '../state';

jest.mock('../api', () => ({
  getPlan: jest.fn(), createPlan: jest.fn(), updatePlan: jest.fn(), setPlanAccounts: jest.fn(),
  getPlans: jest.fn().mockResolvedValue({ plans: [] }), getPlannedPurchases: jest.fn().mockResolvedValue({ purchases: [] }),
  getConfig: jest.fn().mockResolvedValue({ global: { auto_purchase_enabled: true } }),
  listPlanAccounts: jest.fn().mockResolvedValue([]), listAccountsMinimal: jest.fn().mockResolvedValue([]),
}));
jest.mock('../state', () => ({
  getCurrentUser: jest.fn(), getCurrentAccountIDs: jest.fn().mockReturnValue([]), getCurrentProvider: jest.fn().mockReturnValue(''),
  subscribeProvider: jest.fn().mockReturnValue(() => {}), subscribeAccount: jest.fn().mockReturnValue(() => {}),
}));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

const PURCHASER = { id: 'u-1', email: 'p@example.com', effectivePermissions: [{ action: 'execute', resource: 'purchases' }] };
const GRANT_DENIED = 'permission denied: account scope does not cover this ladder';
const SECOND_DENIED = 'permission denied: create ladders';
const el = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;
const visible = (id: string): boolean => !el(id).classList.contains('hidden');
const refusal = (): string => (visible('plan-save-refusal') ? el('plan-save-refusal-text').textContent ?? '' : '');
const submit = (): Promise<void> => savePlan({ preventDefault: jest.fn() } as unknown as Event);
const reject = (status: number, message: string, details?: Record<string, unknown>): Error => Object.assign(new Error(message), { status, details });
const errorToasts = (): unknown[][] => (showToast as jest.Mock).mock.calls.filter(([t]) => t.kind === 'error');
function set(id: string, value: string): void {
  const input = el<HTMLInputElement>(id);
  input.value = value;
  input.dispatchEvent(new Event('input', { bubbles: true }));
}
function toggle(id: string, checked: boolean): void {
  el<HTMLInputElement>(id).checked = checked;
  el(id).dispatchEvent(new Event('change', { bubbles: true }));
}
async function openCreate(cap = '5000'): Promise<void> {
  openNewPlanModal();
  plansState.planSelectedAccounts = [{ id: 'a1', name: 'Prod', external_id: '111' }];
  updatePlanAccountIdsField();
  set('plan-max-step-commitment', cap);
  set('plan-notify-days', '5');
  await Promise.resolve();
}

beforeEach(() => {
  jest.clearAllMocks();
  jest.spyOn(console, 'error').mockImplementation(() => {});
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
  (api.getConfig as jest.Mock).mockResolvedValue({ global: { auto_purchase_enabled: true } });
});
afterEach(() => { closePlanModal(); });

describe('403 on an armed create', () => {
  beforeEach(() => { (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(403, GRANT_DENIED)); });

  it('shows the server message inside the Automation card instead of a toast, and moves focus to it', async () => {
    await openCreate();
    await submit();
    expect(refusal()).toBe(`The ladder was not saved: ${GRANT_DENIED}`);
    expect(errorToasts()).toEqual([]);
    expect(el('plan-save-refusal').closest('#plan-automation-card')).not.toBeNull();
    expect(el('plan-save-refusal').getAttribute('role')).toBe('alert');
    expect(document.activeElement).toBe(el('plan-save-refusal'));
    expect(el('plan-modal').classList.contains('hidden')).toBe(false);
  });

  it('offers Save as manual ladder with a hint that says what it keeps', async () => {
    await openCreate();
    await submit();
    expect(visible('plan-save-manual')).toBe(true);
    expect(el('plan-save-manual').textContent).toBe('Save as manual ladder');
    expect(el('plan-save-refusal-hint').textContent).toContain('keeps the Enabled setting and the limit');
  });

  it('does not depend on the message text', async () => {
    (api.createPlan as jest.Mock).mockReset().mockRejectedValueOnce(reject(403, 'anything at all'));
    await openCreate();
    await submit();
    expect(refusal()).toBe('The ladder was not saved: anything at all');
    expect(visible('plan-save-manual')).toBe(true);
  });

  it('re-submits with auto_purchase false and the same enabled, limit and other fields', async () => {
    await openCreate();
    await submit();
    el<HTMLButtonElement>('plan-save-manual').click();
    await Promise.resolve();
    await Promise.resolve();
    const [first, second] = (api.createPlan as jest.Mock).mock.calls.map(([body]) => body);
    expect(first).toMatchObject({ auto_purchase: true, enabled: true, max_step_commitment: 5000 });
    expect(second).toEqual({ ...first, auto_purchase: false });
    expect(second.enabled).toBe(true);
    expect(second.max_step_commitment).toBe(5000);
    expect(second.notification_days_before).toBe(5);
  });

  it('unticks the box, closes the modal and says the ladder is manual when the retry succeeds', async () => {
    (api.createPlan as jest.Mock).mockResolvedValueOnce({});
    await openCreate();
    await submit();
    el<HTMLButtonElement>('plan-save-manual').click();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(el('plan-modal').classList.contains('hidden')).toBe(true);
    expect(showToast).toHaveBeenCalledWith(expect.objectContaining({ kind: 'success', message: 'Ladder created as a manual ladder: Auto-Purchase is off' }));
  });

  it('keeps the message visible with the button disabled while the retry is in flight, and sends one retry for two clicks', async () => {
    let finish!: (value: unknown) => void;
    (api.createPlan as jest.Mock).mockReturnValueOnce(new Promise((resolve) => { finish = resolve; }));
    await openCreate();
    await submit();
    const button = el<HTMLButtonElement>('plan-save-manual');
    button.click();
    await Promise.resolve();
    expect(button.disabled).toBe(true);
    expect(visible('plan-save-refusal')).toBe(true);
    button.click();
    await savePlanAsManual();
    expect(api.createPlan).toHaveBeenCalledTimes(2);
    finish({});
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(api.createPlan).toHaveBeenCalledTimes(2);
  });

  it('a second 403 shows its own message, with no button and no further request', async () => {
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(403, SECOND_DENIED));
    await openCreate();
    await submit();
    el<HTMLButtonElement>('plan-save-manual').click();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(refusal()).toBe(`The ladder was not saved: ${SECOND_DENIED}`);
    expect(visible('plan-save-manual')).toBe(false);
    expect(visible('plan-save-refusal-hint')).toBe(false);
    expect(errorToasts()).toEqual([]);
    expect(api.createPlan).toHaveBeenCalledTimes(2);
    expect(el<HTMLInputElement>('plan-auto-purchase').checked).toBe(false);
    expect(el<HTMLButtonElement>('plan-save-manual').disabled).toBe(false);
  });

  it('drops the old refusal and its button when the retry fails for another reason', async () => {
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(409, 'a ladder with this name already exists'));
    await openCreate();
    await submit();
    el<HTMLButtonElement>('plan-save-manual').click();
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(visible('plan-save-refusal')).toBe(false);
    expect(visible('plan-save-manual')).toBe(false);
    expect(errorToasts()).toHaveLength(1);
  });

  it('saves the unticked box to the draft, so a restore does not tick it again', async () => {
    jest.useFakeTimers();
    try {
      (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(403, SECOND_DENIED));
      await openCreate();
      await submit();
      await jest.advanceTimersByTimeAsync(10_000);
      const draft = (): { fields: Record<string, unknown> } => JSON.parse(sessionStorage.getItem('cudly:plan-form-draft') as string);
      expect(draft().fields['plan-auto-purchase']).toBe(true);
      el<HTMLButtonElement>('plan-save-manual').click();
      await jest.advanceTimersByTimeAsync(10_000);
      expect(draft().fields['plan-auto-purchase']).toBe(false);
    } finally {
      jest.useRealTimers();
    }
  });

  it('clears when the form is edited, and when the modal closes', async () => {
    await openCreate();
    await submit();
    set('plan-max-step-commitment', '6000');
    expect(visible('plan-save-refusal')).toBe(false);
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(403, GRANT_DENIED));
    await submit();
    expect(visible('plan-save-refusal')).toBe(true);
    closePlanModal();
    expect(visible('plan-save-refusal')).toBe(false);
  });
});

describe('403 that is not an arm refusal', () => {
  it('keeps the toast when the box is unticked', async () => {
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(403, GRANT_DENIED));
    await openCreate();
    toggle('plan-auto-purchase', false);
    await submit();
    expect(visible('plan-save-refusal')).toBe(false);
    expect(errorToasts()).toHaveLength(1);
  });

  it('keeps the toast when the ladder is disabled, so it cannot arm', async () => {
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(403, GRANT_DENIED));
    await openCreate();
    toggle('plan-enabled', false);
    await submit();
    expect(visible('plan-save-refusal')).toBe(false);
    expect(errorToasts()).toHaveLength(1);
  });

  it('keeps the toast for a 500 on an armed create', async () => {
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(500, 'boom'));
    await openCreate();
    await submit();
    expect(visible('plan-save-refusal')).toBe(false);
    expect(errorToasts()).toHaveLength(1);
  });
});

describe('403 on an edit', () => {
  const SAVED = {
    id: 'plan-1', name: 'Saved', enabled: true, auto_purchase: true, max_step_commitment: 100, notification_days_before: 3,
    services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
    ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0 },
  };

  async function openEdit(): Promise<void> {
    (api.getPlan as jest.Mock).mockResolvedValue(SAVED);
    await editPlan('plan-1');
    plansState.planSelectedAccounts = [{ id: 'a1', name: 'Prod', external_id: '111' }];
    updatePlanAccountIdsField();
    set('plan-max-step-commitment', '900');
  }

  it('shows the message only: no manual save, and no request that would disarm a live ladder', async () => {
    (api.updatePlan as jest.Mock).mockRejectedValue(reject(403, GRANT_DENIED));
    await openEdit();
    await submit();
    expect(refusal()).toBe(`The ladder was not saved: ${GRANT_DENIED}`);
    expect(visible('plan-save-manual')).toBe(false);
    expect(visible('plan-save-refusal-hint')).toBe(false);
    expect(errorToasts()).toEqual([]);
    await savePlanAsManual();
    expect(api.updatePlan).toHaveBeenCalledTimes(1);
    expect(api.createPlan).not.toHaveBeenCalled();
    expect((api.updatePlan as jest.Mock).mock.calls[0][1]).toMatchObject({ auto_purchase: true });
  });
});

describe('auto_purchase_requires_cap on Save', () => {
  it('shows a field error on the limit and the gate message, with focus on the limit and no toast', async () => {
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(400, 'max_step_commitment is required while auto_purchase is enabled', { code: 'auto_purchase_requires_cap' }));
    await openCreate();
    await submit();
    const cap = el<HTMLInputElement>('plan-max-step-commitment');
    expect(cap.getAttribute('aria-invalid')).toBe('true');
    expect(document.getElementById(cap.getAttribute('aria-describedby')!.split(' ').pop()!)?.textContent).toBe('The server refused this ladder: a limit is required while Auto-Purchase is on.');
    expect(visible('plan-cap-gate')).toBe(true);
    expect(el('plan-cap-gate').textContent).toBe('Enter an automatic buying limit, or untick Auto-Purchase to create a manual ladder.');
    expect(document.activeElement).toBe(cap);
    expect(errorToasts()).toEqual([]);
  });

  it('is matched on the code: another 400 keeps the toast', async () => {
    (api.createPlan as jest.Mock).mockRejectedValueOnce(reject(400, 'max_step_commitment is required while auto_purchase is enabled', { code: 'something_else' }));
    await openCreate();
    await submit();
    expect(errorToasts()).toHaveLength(1);
    expect(el('plan-max-step-commitment').getAttribute('aria-invalid')).toBeNull();
  });
});

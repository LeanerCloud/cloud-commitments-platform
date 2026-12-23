// A ladder created from the Opportunities selection schedules its planned purchases right after the plan exists.
import { setupHtmlDom } from './html-harness';
import { openNewPlanModal, openCreatePlanModal, closePlanModal, setupPlanHandlers, _resetRampHandlersForTest } from '../plans';
import { savePlan, savePlanAsManual } from '../plansflow/planSave';
import { showToast } from '../toast';
import { plansState } from '../plansflow/plansState';
import { updatePlanAccountIdsField } from '../plansflow/planAccounts';
import { suggestedPurchaseStartDate } from '../lib/calendar-date';
import { AUTO_PURCHASE_OFF_REFUSAL } from '../plansflow/addPurchases';
import * as api from '../api';
import * as state from '../state';

jest.mock('../api', () => ({
  getPlan: jest.fn(), createPlan: jest.fn(), updatePlan: jest.fn(), setPlanAccounts: jest.fn(), createPlannedPurchases: jest.fn(),
  getPlans: jest.fn().mockResolvedValue({ plans: [] }), getPlannedPurchases: jest.fn().mockResolvedValue({ purchases: [] }),
  getConfig: jest.fn().mockResolvedValue({ global: { auto_purchase_enabled: true } }),
  listPlanAccounts: jest.fn().mockResolvedValue([]), listAccountsMinimal: jest.fn().mockResolvedValue([]),
}));
jest.mock('../state', () => ({
  getCurrentUser: jest.fn(), getCurrentAccountIDs: jest.fn().mockReturnValue([]), getCurrentProvider: jest.fn().mockReturnValue(''),
  subscribeProvider: jest.fn().mockReturnValue(() => {}), subscribeAccount: jest.fn().mockReturnValue(() => {}),
}));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

const SELECTION = [
  { id: 'rec-1', provider: 'aws', service: 'ec2', term: 3, payment: 'all-upfront' },
] as unknown as readonly api.Recommendation[];
const PERMS = [{ action: 'execute', resource: 'purchases' }, { action: 'update', resource: 'purchases' }];
const el = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;
const submit = (): Promise<void> => savePlan({ preventDefault: jest.fn() } as unknown as Event);
const toasts = (): Array<{ message: string; kind: string }> => (showToast as jest.Mock).mock.calls.map(([t]) => t);
const reject = (status: number, message: string, details?: Record<string, unknown>): Error => Object.assign(new Error(message), { status, details });
function set(id: string, value: string): void {
  const input = el<HTMLInputElement>(id);
  input.value = value;
  input.dispatchEvent(new Event('input', { bubbles: true }));
}
function chooseRamp(value: string): void {
  const radio = document.querySelector<HTMLInputElement>(`input[name="ramp-schedule"][value="${value}"]`)!;
  radio.checked = true;
  radio.dispatchEvent(new Event('change', { bubbles: true }));
}
async function finishOpen(): Promise<void> {
  plansState.planSelectedAccounts = [{ id: 'a1', name: 'Prod', external_id: '111' }];
  updatePlanAccountIdsField();
  set('plan-max-step-commitment', '5000');
  set('plan-notify-days', '5');
  await Promise.resolve();
}
const openFromSelection = async (): Promise<void> => { openCreatePlanModal(SELECTION); await finishOpen(); };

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
  (state.getCurrentUser as jest.Mock).mockReturnValue({ id: 'u-1', email: 'p@example.com', effectivePermissions: PERMS });
  (api.createPlan as jest.Mock).mockResolvedValue({ id: 'new-plan' });
  (api.createPlannedPurchases as jest.Mock).mockImplementation(async (_id: string, count: number) => ({ created: count }));
});
afterEach(() => { closePlanModal(); });

describe('ladder created from the Opportunities selection', () => {
  it('shows the option ticked, with a label bound to the checkbox', async () => {
    await openFromSelection();
    expect(el('plan-schedule-purchases-option').classList.contains('hidden')).toBe(false);
    expect(el<HTMLInputElement>('plan-schedule-purchases').checked).toBe(true);
    expect(document.querySelector('label[for="plan-schedule-purchases"]')?.textContent).toBe('Also schedule the planned purchases now');
  });

  it('creates the plan, then schedules one purchase per ramp step from the suggested date', async () => {
    await openFromSelection();
    chooseRamp('weekly-25pct');
    await submit();
    expect(api.createPlan).toHaveBeenCalledTimes(1);
    expect(api.createPlannedPurchases).toHaveBeenCalledWith('new-plan', 4, suggestedPurchaseStartDate(5, new Date()));
    expect((api.createPlan as jest.Mock).mock.invocationCallOrder[0]).toBeLessThan((api.createPlannedPurchases as jest.Mock).mock.invocationCallOrder[0]!);
    expect(api.getPlannedPurchases).toHaveBeenCalled();
    expect(toasts().map((t) => t.message)).toEqual(['Ladder created and 4 purchases scheduled']);
  });

  it('skips scheduling when the checkbox is unticked', async () => {
    await openFromSelection();
    el<HTMLInputElement>('plan-schedule-purchases').checked = false;
    await submit();
    expect(api.createPlan).toHaveBeenCalledTimes(1);
    expect(api.createPlannedPurchases).not.toHaveBeenCalled();
    expect(toasts().map((t) => t.message)).toEqual(['Ladder created successfully']);
  });

  it('keeps the created plan and reports the failure loudly when scheduling is rejected', async () => {
    (api.createPlannedPurchases as jest.Mock).mockRejectedValue(reject(400, 'start date too soon'));
    await openFromSelection();
    await submit();
    expect(api.createPlan).toHaveBeenCalledTimes(1);
    expect(toasts()).toEqual([expect.objectContaining({
      kind: 'error',
      message: 'Ladder created, but its purchases were not scheduled: start date too soon. Use Add Purchases on the ladder card.',
    })]);
    expect(el('plan-modal').classList.contains('hidden')).toBe(true);
    expect(api.getPlans).toHaveBeenCalled();
  });

  it('explains a 409 auto-purchase-disabled refusal with the standard text', async () => {
    (api.createPlannedPurchases as jest.Mock).mockRejectedValue(reject(409, 'conflict', { code: 'auto_purchase_disabled_globally' }));
    await openFromSelection();
    await submit();
    expect(toasts()[0]).toMatchObject({ kind: 'error', message: `Ladder created, but its purchases were not scheduled: ${AUTO_PURCHASE_OFF_REFUSAL}. Use Add Purchases on the ladder card.` });
  });

  it('uses the ramp chosen when Save was pressed, not one picked while the create is in flight', async () => {
    let resolveCreate!: (plan: { id: string }) => void;
    (api.createPlan as jest.Mock).mockReturnValue(new Promise((resolve) => { resolveCreate = resolve; }));
    await openFromSelection();
    chooseRamp('weekly-25pct');
    const saving = submit();
    chooseRamp('monthly-10pct');
    resolveCreate({ id: 'new-plan' });
    await saving;
    expect(api.createPlannedPurchases).toHaveBeenCalledWith('new-plan', 4, expect.any(String));
  });

  it('reports the count the API created when it differs from the count requested', async () => {
    (api.createPlannedPurchases as jest.Mock).mockResolvedValue({ created: 3 });
    await openFromSelection();
    chooseRamp('weekly-25pct');
    await submit();
    expect(toasts()[0]!.message).toBe('Ladder created and 3 purchases scheduled');
  });

  it('does not schedule a disabled ladder', async () => {
    await openFromSelection();
    el<HTMLInputElement>('plan-enabled').checked = false;
    await submit();
    expect(api.createPlan).toHaveBeenCalledTimes(1);
    expect(api.createPlannedPurchases).not.toHaveBeenCalled();
    expect(toasts().map((t) => t.message)).toEqual(['Ladder created successfully']);
  });

  it('keeps the manual-ladder notice and appends the scheduled count after a Save as manual retry', async () => {
    (api.createPlan as jest.Mock).mockReset().mockRejectedValueOnce(reject(403, 'denied')).mockResolvedValueOnce({ id: 'new-plan' });
    await openFromSelection();
    await submit();
    expect(api.createPlannedPurchases).not.toHaveBeenCalled();
    await savePlanAsManual();
    expect(api.createPlannedPurchases).toHaveBeenCalledWith('new-plan', 1, expect.any(String));
    expect(toasts().map((t) => t.message)).toEqual(['Ladder created as a manual ladder: Auto-Purchase is off. 1 purchase scheduled']);
  });

  it('re-ticks the option when the modal is reopened after it was unticked', async () => {
    await openFromSelection();
    el<HTMLInputElement>('plan-schedule-purchases').checked = false;
    openCreatePlanModal(SELECTION);
    expect(el<HTMLInputElement>('plan-schedule-purchases').checked).toBe(true);
  });

  it('hides the option when opened without a selection', () => {
    openCreatePlanModal();
    expect(el('plan-schedule-purchases-option').classList.contains('hidden')).toBe(true);
  });

  it('shows the generic message for a non-409 error that carries the auto-purchase code', async () => {
    (api.createPlannedPurchases as jest.Mock).mockRejectedValue(reject(500, 'boom', { code: 'auto_purchase_disabled_globally' }));
    await openFromSelection();
    await submit();
    expect(toasts()[0]!.message).toBe('Ladder created, but its purchases were not scheduled: boom. Use Add Purchases on the ladder card.');
  });

  it('clamps a ramp of more than 52 steps to 52 and says so', async () => {
    await openFromSelection();
    chooseRamp('custom');
    set('ramp-step-percent', '1');
    set('ramp-interval-days', '7');
    await submit();
    expect(api.createPlannedPurchases).toHaveBeenCalledWith('new-plan', 52, expect.any(String));
    expect(toasts()[0]!.message).toContain('Ladder created and 52 purchases scheduled');
    expect(toasts()[0]!.message).toContain('100 steps');
  });
});

describe('user without update:purchases', () => {
  it('gets no option and no scheduling call', async () => {
    (state.getCurrentUser as jest.Mock).mockReturnValue({ id: 'u-2', email: 'a@example.com', effectivePermissions: [{ action: 'execute', resource: 'purchases' }] });
    await openFromSelection();
    expect(el('plan-schedule-purchases-option').classList.contains('hidden')).toBe(true);
    await submit();
    expect(api.createPlan).toHaveBeenCalledTimes(1);
    expect(api.createPlannedPurchases).not.toHaveBeenCalled();
    expect(toasts().map((t) => t.message)).toEqual(['Ladder created successfully']);
  });
});

describe('plain New ladder', () => {
  it('hides the option again after a from-selection ladder was closed', async () => {
    await openFromSelection();
    closePlanModal();
    openNewPlanModal();
    expect(el('plan-schedule-purchases-option').classList.contains('hidden')).toBe(true);
  });

  it('hides the option and never schedules', async () => {
    openNewPlanModal();
    await finishOpen();
    expect(el('plan-schedule-purchases-option').classList.contains('hidden')).toBe(true);
    await submit();
    expect(api.createPlan).toHaveBeenCalledTimes(1);
    expect(api.createPlannedPurchases).not.toHaveBeenCalled();
    expect(toasts().map((t) => t.message)).toEqual(['Ladder created successfully']);
  });
});

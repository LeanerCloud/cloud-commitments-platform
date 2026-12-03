// Auto-Purchase is ticked by default on new plans for users who may spend, and two gates keep Save off for
// plans the API would refuse (no cap; Savings Plans on a multi-step ramp). Runs against the real index.html.
import { setupHtmlDom } from './html-harness';
import { openNewPlanModal, openCreatePlanModal, closePlanModal, setupPlanHandlers, restorePlanDraft, _resetRampHandlersForTest } from '../plans';
import { editPlan } from '../plansflow/planEdit';
import { savePlan } from '../plansflow/planSave';
import { showToast } from '../toast';
import { plansState } from '../plansflow/plansState';
import { updatePlanAccountIdsField } from '../plansflow/planAccounts';
import * as api from '../api';
import * as state from '../state';

jest.mock('../api', () => ({
  getPlan: jest.fn(), createPlan: jest.fn(), getConfig: jest.fn().mockResolvedValue({ global: { auto_purchase_enabled: true } }),
  listPlanAccounts: jest.fn().mockResolvedValue([]), listAccountsMinimal: jest.fn().mockResolvedValue([]),
}));
jest.mock('../state', () => ({
  getCurrentUser: jest.fn(),
  subscribeProvider: jest.fn().mockReturnValue(() => {}), subscribeAccount: jest.fn().mockReturnValue(() => {}),
}));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

const PURCHASER = { id: 'u-1', email: 'p@example.com', effectivePermissions: [{ action: 'execute', resource: 'purchases' }] };
const PLAN_CREATOR = { id: 'u-2', email: 'c@example.com', effectivePermissions: [{ action: 'create', resource: 'plans' }] };
const PURCHASER_GROUP_MEMBER = { id: 'u-3', email: 'g@example.com', groups: ['00000000-0000-5000-8000-000000000007'] };
const KEY = 'cudly:plan-form-draft';
const CAP_MESSAGE = 'Enter an automatic buying limit, or untick Auto-Purchase to create a manual ladder.';
const SP_MESSAGE = 'Savings Plans need the Immediate ramp while Auto-Purchase is on. Choose Immediate, or untick Auto-Purchase.';

const el = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;
const auto = (): HTMLInputElement => el('plan-auto-purchase');
const save = (): HTMLButtonElement => document.querySelector('button[type="submit"][form="plan-form"]') as HTMLButtonElement;
const gate = (id: string): string => (el(id).classList.contains('hidden') ? '' : el(id).textContent ?? '');
const withAccount = (): void => {
  plansState.planSelectedAccounts = [{ id: 'a1', name: 'Prod', external_id: '111' }];
  updatePlanAccountIdsField();
};
function typeCap(value: string): void {
  const cap = el<HTMLInputElement>('plan-max-step-commitment');
  cap.value = value;
  cap.dispatchEvent(new Event('input', { bubbles: true }));
}
function chooseRamp(value: string): void {
  const radio = document.querySelector<HTMLInputElement>(`input[name="ramp-schedule"][value="${value}"]`)!;
  radio.checked = true;
  radio.dispatchEvent(new Event('change', { bubbles: true }));
}
function chooseService(value: string): void {
  el<HTMLSelectElement>('plan-service').value = value;
  el('plan-service').dispatchEvent(new Event('change', { bubbles: true }));
}
function asUser(user: unknown): void { (state.getCurrentUser as jest.Mock).mockReturnValue(user); }

beforeEach(() => {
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
  asUser(PURCHASER);
});
afterEach(() => { closePlanModal(); });

describe('default', () => {
  it('ticks Auto-Purchase on a new ladder for a user with execute:purchases and requires the cap', () => {
    openNewPlanModal();
    expect(auto().checked).toBe(true);
    expect(el<HTMLInputElement>('plan-max-step-commitment').required).toBe(true);
  });

  it('is not in the HTML', () => {
    expect(auto().hasAttribute('checked')).toBe(false);
  });

  it('leaves the box unticked for a user who cannot execute purchases', () => {
    asUser(PLAN_CREATOR);
    openNewPlanModal();
    expect(auto().checked).toBe(false);
    expect(el<HTMLInputElement>('plan-max-step-commitment').required).toBe(false);
  });

  it('leaves the box unticked when permissions did not load, even for a Purchaser group member', () => {
    asUser(PURCHASER_GROUP_MEMBER);
    openNewPlanModal();
    expect(auto().checked).toBe(false);
    expect(el<HTMLInputElement>('plan-max-step-commitment').required).toBe(false);
  });

  it('leaves the box unticked when nobody is signed in', () => {
    asUser(null);
    openNewPlanModal();
    expect(auto().checked).toBe(false);
  });

  it('ticks it again after the form was reset by an earlier ladder', () => {
    openNewPlanModal();
    auto().checked = false;
    closePlanModal();
    openNewPlanModal();
    expect(auto().checked).toBe(true);
  });

  it('ticks it when a ladder is created from a selection', () => {
    openCreatePlanModal([{ id: 'r1', provider: 'aws', service: 'ec2', term: 3, payment: 'no-upfront' }] as unknown as readonly api.Recommendation[]);
    expect(auto().checked).toBe(true);
  });

  const SAVED = (autoPurchase: boolean) => ({
    id: 'plan-1', name: 'Saved', enabled: true, auto_purchase: autoPurchase, max_step_commitment: null, notification_days_before: 3,
    services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
    ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0 },
  });

  it('keeps a saved manual ladder manual when it is edited', async () => {
    (api.getPlan as jest.Mock).mockResolvedValue(SAVED(false));
    await editPlan('plan-1');
    expect(auto().checked).toBe(false);
    expect(gate('plan-cap-gate')).toBe('');
  });

  it('keeps a saved automatic ladder automatic when it is edited', async () => {
    (api.getPlan as jest.Mock).mockResolvedValue(SAVED(true));
    await editPlan('plan-1');
    expect(auto().checked).toBe(true);
  });

  it('keeps the value a restored draft saved, ticked or not', async () => {
    for (const saved of [false, true]) {
      setupHtmlDom();
      _resetRampHandlersForTest();
      setupPlanHandlers();
      sessionStorage.setItem(KEY, JSON.stringify({
        userId: 'u-1', savedAt: Date.now(), planId: '', ramp: 'immediate', accounts: [], fields: { 'plan-name': 'Kept', 'plan-auto-purchase': saved },
      }));
      await expect(restorePlanDraft()).resolves.toBe(true);
      expect(auto().checked).toBe(saved);
      expect(el<HTMLInputElement>('plan-max-step-commitment').required).toBe(saved);
      closePlanModal();
    }
  });
});

describe('cap gate', () => {
  it('blocks Save and explains while the box is ticked and the cap is empty', () => {
    openNewPlanModal();
    withAccount();
    expect(save().disabled).toBe(true);
    expect(gate('plan-cap-gate')).toBe(CAP_MESSAGE);
    expect(el('plan-cap-gate').getAttribute('role')).toBe('status');
    expect(el('plan-cap-gate').getAttribute('aria-live')).toBe('polite');
    expect(el('plan-max-step-commitment').getAttribute('aria-describedby')).toContain('plan-cap-gate');
  });

  it('treats a whitespace-only cap as empty', () => {
    openNewPlanModal();
    withAccount();
    typeCap('   ');
    expect(save().disabled).toBe(true);
    expect(gate('plan-cap-gate')).toBe(CAP_MESSAGE);
  });

  it('clears when a cap is typed', () => {
    openNewPlanModal();
    withAccount();
    typeCap('250');
    expect(save().disabled).toBe(false);
    expect(gate('plan-cap-gate')).toBe('');
  });

  it('clears when the box is unticked', () => {
    openNewPlanModal();
    withAccount();
    auto().checked = false;
    auto().dispatchEvent(new Event('change', { bubbles: true }));
    expect(save().disabled).toBe(false);
    expect(gate('plan-cap-gate')).toBe('');
  });

  it('keeps blocking a disabled ladder whose box is ticked and limit empty', () => {
    openNewPlanModal();
    withAccount();
    el<HTMLInputElement>('plan-enabled').checked = false;
    el('plan-enabled').dispatchEvent(new Event('change', { bubbles: true }));
    expect(save().disabled).toBe(true);
    expect(gate('plan-cap-gate')).toBe(CAP_MESSAGE);
  });

  it('never blocks a user who cannot execute purchases', () => {
    asUser(PLAN_CREATOR);
    openNewPlanModal();
    withAccount();
    expect(save().disabled).toBe(false);
  });
});

describe('Savings Plans gate', () => {
  beforeEach(() => {
    openNewPlanModal();
    withAccount();
    typeCap('250');
    chooseService('savings-plans-compute');
  });

  it('allows the Immediate ramp', () => {
    expect(save().disabled).toBe(false);
    expect(gate('plan-sp-gate')).toBe('');
  });

  it.each(['weekly-25pct', 'monthly-10pct'])('blocks the %s ramp', (ramp) => {
    chooseRamp(ramp);
    expect(save().disabled).toBe(true);
    expect(gate('plan-sp-gate')).toBe(SP_MESSAGE);
    expect(save().title).toBe(SP_MESSAGE);
    expect(el('plan-sp-gate').getAttribute('aria-live')).toBe('polite');
  });

  it('clears when the ramp goes back to Immediate', () => {
    chooseRamp('weekly-25pct');
    chooseRamp('immediate');
    expect(save().disabled).toBe(false);
    expect(gate('plan-sp-gate')).toBe('');
  });

  it('clears when Auto-Purchase is unticked, or the ladder is disabled', () => {
    chooseRamp('weekly-25pct');
    el<HTMLInputElement>('plan-enabled').checked = false;
    el('plan-enabled').dispatchEvent(new Event('change', { bubbles: true }));
    expect(save().disabled).toBe(false);
    el<HTMLInputElement>('plan-enabled').checked = true;
    el('plan-enabled').dispatchEvent(new Event('change', { bubbles: true }));
    expect(save().disabled).toBe(true);
    auto().checked = false;
    auto().dispatchEvent(new Event('change', { bubbles: true }));
    expect(save().disabled).toBe(false);
  });

  it('does not block a service that is not Savings Plans', () => {
    chooseService('ec2');
    chooseRamp('weekly-25pct');
    expect(save().disabled).toBe(false);
  });

  it.each([['50', true], ['51', false], ['25', true], ['100', false]])('custom step of %s%% blocks: %s (the API counts floor(100/step) steps)', (percent, blocked) => {
    chooseRamp('custom');
    el<HTMLInputElement>('ramp-step-percent').value = percent;
    el('ramp-step-percent').dispatchEvent(new Event('input', { bubbles: true }));
    expect(save().disabled).toBe(blocked);
    expect(gate('plan-sp-gate')).toBe(blocked ? SP_MESSAGE : '');
  });

  it.each(['0', '1e2', '5e1', '50.0', '', '2.5', '-3'])('blocks a custom step %j: an unreadable percent counts as several steps, and the range error speaks too', (percent) => {
    chooseRamp('custom');
    el<HTMLInputElement>('ramp-step-percent').value = percent;
    el('ramp-step-percent').dispatchEvent(new Event('input', { bubbles: true }));
    expect(gate('plan-sp-gate')).toBe(SP_MESSAGE);
    expect(save().disabled).toBe(true);
    const range = el('ramp-step-percent-range-error');
    expect(range.classList.contains('hidden')).toBe(percent === '');
    if (percent !== '') expect(range.textContent).toBe('Must be a whole number between 1 and 100');
  });

  it.each(['5e1', '50.0'])('savePlan reads %j with the same parser as the gate: refused before any request', async (percent) => {
    chooseService('ec2');
    chooseRamp('custom');
    el<HTMLInputElement>('ramp-step-percent').value = percent;
    await savePlan({ preventDefault: jest.fn() } as unknown as Event);
    expect(showToast).toHaveBeenCalledWith(expect.objectContaining({ kind: 'error', message: 'Ramp Step Percent must be a whole number between 1 and 100' }));
    expect(api.createPlan).not.toHaveBeenCalled();
  });

  it.each([
    ['plan-notify-days', '3.0', 'Notification Days must be a whole number between 1 and 30'],
    ['ramp-interval-days', '7.0', 'Ramp Interval Days must be a whole number between 1 and 365'],
  ])('savePlan refuses %s %j with the shared parser: refused before any request', async (id, value, message) => {
    chooseService('ec2');
    chooseRamp('custom');
    el<HTMLInputElement>(id).value = value;
    await savePlan({ preventDefault: jest.fn() } as unknown as Event);
    expect(showToast).toHaveBeenCalledWith(expect.objectContaining({ kind: 'error', message }));
    expect(api.createPlan).not.toHaveBeenCalled();
  });

  it('blocks a selection that includes a Savings Plans recommendation', () => {
    closePlanModal();
    openCreatePlanModal([{ id: 'r1', provider: 'aws', service: 'savings-plans-compute', term: 3, payment: 'no-upfront' }] as unknown as readonly api.Recommendation[]);
    withAccount();
    typeCap('250');
    expect(save().disabled).toBe(false);
    chooseRamp('weekly-25pct');
    expect(gate('plan-sp-gate')).toBe(SP_MESSAGE);
  });

  it('blocks a mixed selection where only one recommendation is Savings Plans', () => {
    closePlanModal();
    openCreatePlanModal([
      { id: 'r1', provider: 'aws', service: 'ec2', term: 3, payment: 'no-upfront' },
      { id: 'r2', provider: 'aws', service: 'savings-plans-compute', term: 3, payment: 'no-upfront' },
    ] as unknown as readonly api.Recommendation[]);
    withAccount();
    typeCap('250');
    expect(save().disabled).toBe(false);
    chooseRamp('weekly-25pct');
    expect(gate('plan-sp-gate')).toBe(SP_MESSAGE);
  });

  it('does not block a mixed selection without Savings Plans', () => {
    closePlanModal();
    openCreatePlanModal([
      { id: 'r1', provider: 'aws', service: 'ec2', term: 3, payment: 'no-upfront' },
      { id: 'r2', provider: 'aws', service: 'rds', term: 3, payment: 'no-upfront' },
    ] as unknown as readonly api.Recommendation[]);
    withAccount();
    typeCap('250');
    chooseRamp('weekly-25pct');
    expect(save().disabled).toBe(false);
  });

  it('savePlan refuses with the same message when the gate holds (scripted submit)', async () => {
    closePlanModal();
    openCreatePlanModal([{ id: 'r1', provider: 'aws', service: 'savings-plans-compute', term: 3, payment: 'no-upfront' }] as unknown as readonly api.Recommendation[]);
    withAccount();
    typeCap('250');
    chooseRamp('weekly-25pct');
    await savePlan({ preventDefault: jest.fn() } as unknown as Event);
    expect(showToast).toHaveBeenCalledWith(expect.objectContaining({ kind: 'error', message: SP_MESSAGE }));
    expect(api.createPlan).not.toHaveBeenCalled();
  });
});

describe('editing a ladder with several services', () => {
  const BOUND = (services: string[]) => ({
    id: 'plan-b', name: 'Bound', enabled: true, auto_purchase: true, max_step_commitment: 500, notification_days_before: 3,
    services: Object.fromEntries(services.map((service) => [`aws:${service}`, { provider: 'aws', service, enabled: true, term: 1, payment: 'no-upfront', coverage: 80, bound_count: 2 }])),
    ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0, current_step: 0, total_steps: 1, allocation_mode: 'bound_groups' },
  });

  it('blocks a multi-step ramp from the ladder own services, although the service select is blank', async () => {
    (api.getPlan as jest.Mock).mockResolvedValue(BOUND(['ec2', 'savings-plans-compute']));
    await editPlan('plan-b');
    expect(el<HTMLSelectElement>('plan-service').value).toBe('');
    chooseRamp('weekly-25pct');
    expect(gate('plan-sp-gate')).toBe(SP_MESSAGE);
    chooseRamp('immediate');
    expect(gate('plan-sp-gate')).toBe('');
  });

  it('does not block a multi-service ladder without Savings Plans', async () => {
    (api.getPlan as jest.Mock).mockResolvedValue(BOUND(['ec2', 'rds']));
    await editPlan('plan-b');
    chooseRamp('weekly-25pct');
    expect(gate('plan-sp-gate')).toBe('');
  });

  it('forgets the services once the modal closes', async () => {
    (api.getPlan as jest.Mock).mockResolvedValue(BOUND(['ec2', 'savings-plans-compute']));
    await editPlan('plan-b');
    closePlanModal();
    expect(plansState.editingServices).toEqual([]);
  });
});

describe('modal openers', () => {
  it.each([
    ['openNewPlanModal', () => openNewPlanModal()],
    ['openCreatePlanModal', () => openCreatePlanModal()],
  ])('%s forgets the services of an earlier edit', (_name, open) => {
    plansState.editingServices = ['savings-plans-compute'];
    open();
    expect(plansState.editingServices).toEqual([]);
  });
});

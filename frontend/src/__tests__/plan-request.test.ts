// The one form-to-request builder behind Save and the live preview. Runs against the real index.html.
import { setupHtmlDom } from './html-harness';
import { openNewPlanModal, closePlanModal, setupPlanHandlers, _resetRampHandlersForTest } from '../plans';
import { plansState } from '../plansflow/plansState';
import { updatePlanAccountIdsField } from '../plansflow/planAccounts';
import { buildPlanRequest, buildPlanPreviewRequest } from '../plansflow/planRequest';
import { editPlan } from '../plansflow/planEdit';
import { PLAN_ACCOUNTS_CHANGED } from '../plan-preview-data';
import * as api from '../api';
import * as state from '../state';

jest.mock('../api', () => ({
  getPlan: jest.fn(), createPlan: jest.fn(), getConfig: jest.fn().mockResolvedValue({ global: {} }),
  listPlanAccounts: jest.fn().mockResolvedValue([]), listAccountsMinimal: jest.fn().mockResolvedValue([]),
}));
jest.mock('../state', () => ({
  getCurrentUser: jest.fn(),
  subscribeProvider: jest.fn().mockReturnValue(() => {}), subscribeAccount: jest.fn().mockReturnValue(() => {}),
}));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

const PURCHASER = { id: 'u-1', email: 'p@example.com', effectivePermissions: [{ action: 'execute', resource: 'purchases' }] };
const el = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;
const set = (id: string, value: string): void => { el<HTMLInputElement>(id).value = value; };
const ramp = (value: string): void => { el<HTMLInputElement>('plan-modal').querySelector<HTMLInputElement>(`input[name="ramp-schedule"][value="${value}"]`)!.checked = true; };

beforeEach(() => {
  setupHtmlDom();
  _resetRampHandlersForTest();
  setupPlanHandlers();
  plansState.pendingPlanRecommendations = [];
  (state.getCurrentUser as jest.Mock).mockReturnValue(PURCHASER);
  openNewPlanModal();
  plansState.planSelectedAccounts = [{ id: 'a1', name: 'Prod', external_id: '111' }, { id: 'a2', name: 'Dev', external_id: '222' }];
  updatePlanAccountIdsField();
  set('plan-name', 'Ladder'); set('plan-coverage', '80'); set('plan-notify-days', '3');
  el<HTMLSelectElement>('plan-provider').value = 'aws'; el<HTMLSelectElement>('plan-service').value = 'ec2';
  el<HTMLSelectElement>('plan-term').value = '1';
  el<HTMLInputElement>('plan-auto-purchase').checked = false;
});
afterEach(() => closePlanModal());

const ok = (preview = false) => {
  const r = buildPlanRequest({ preview });
  if (!r.ok) throw new Error(r.message);
  return r.plan;
};

describe('buildPlanRequest', () => {
  it('builds the flat create body with the selected accounts', () => {
    ramp('weekly-25pct');
    set('plan-max-step-commitment', '5000');
    el<HTMLInputElement>('plan-auto-purchase').checked = true;
    expect(ok()).toMatchObject({
      name: 'Ladder', provider: 'aws', service: 'ec2', term: 1, target_coverage: 80, ramp_schedule: 'weekly-25pct',
      notification_days_before: 3, auto_purchase: true, max_step_commitment: 5000, target_accounts: ['a1', 'a2'],
    });
  });

  it('gives the preview the same fields minus what the endpoint ignores', () => {
    ramp('weekly-25pct');
    set('plan-max-step-commitment', '5000');
    el<HTMLInputElement>('plan-auto-purchase').checked = true;
    const { auto_purchase: a, enabled: e, max_step_commitment: m, ...saved } = ok(false) as unknown as Record<string, unknown>;
    expect([a, e, m]).toEqual([true, true, 5000]);
    const { auto_purchase: pa, enabled: pe, max_step_commitment: pm, ...preview } = ok(true) as unknown as Record<string, unknown>;
    expect([pa, pe, pm]).toEqual([false, false, null]);
    expect(preview).toEqual(saved);
  });

  it.each(['5e1', '50.0', '1e2', '0', '2.5', '', ' '])('refuses a custom step percent of %j with one message for Save and preview', (value) => {
    ramp('custom'); set('ramp-step-percent', value); set('ramp-interval-days', '7');
    for (const preview of [false, true]) {
      const r = buildPlanRequest({ preview });
      expect(r).toMatchObject({ ok: false, message: 'Ramp Step Percent must be a whole number between 1 and 100' });
    }
  });

  it('sends a custom ramp as whole numbers', () => {
    ramp('custom'); set('ramp-step-percent', '50'); set('ramp-interval-days', '14');
    expect(ok()).toMatchObject({ ramp_schedule: 'custom', custom_step_percent: 50, custom_interval_days: 14 });
  });

  it('points a bad limit at its field and only for Save', () => {
    el<HTMLInputElement>('plan-auto-purchase').checked = true;
    expect(buildPlanRequest()).toMatchObject({ ok: false, focusId: 'plan-max-step-commitment' });
    expect(buildPlanRequest({ preview: true }).ok).toBe(true);
  });

  it('returns an empty account list instead of failing, so the preview can say "select an account"', () => {
    plansState.planSelectedAccounts = [];
    updatePlanAccountIdsField();
    expect(ok().target_accounts).toEqual([]);
  });

  it.each([['plan-coverage', '101'], ['plan-coverage', '1.5'], ['plan-coverage', ''], ['plan-notify-days', '0'], ['plan-notify-days', '31']])('refuses %s=%j', (id, value) => {
    set(id, value);
    expect(buildPlanRequest({ preview: true }).ok).toBe(false);
  });
});

describe('editingInProgress', () => {
  const saved = (ramp: Record<string, unknown>) => ({
    id: 'plan-1', name: 'Saved', enabled: true, auto_purchase: false, notification_days_before: 3,
    services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
    ramp_schedule: { type: 'weekly', percent_per_step: 25, step_interval_days: 7, ...ramp },
  });
  it.each([
    ['a step already bought', { current_step: 1 }, true],
    ['a bound ladder in progress', { allocation_mode: 'bound_groups', current_step: 1 }, true],
    ['a bound ladder not started', { allocation_mode: 'bound_groups', current_step: 0 }, false],
    ['a ladder not started', { current_step: 0 }, false],
  ])('is %s: %s', async (_name, ramp, expected) => {
    (api.getPlan as jest.Mock).mockResolvedValue(saved(ramp));
    await editPlan('plan-1');
    expect(plansState.editingInProgress).toBe(expected);
    closePlanModal();
    expect(plansState.editingInProgress).toBe(false);
  });
});

describe('buildPlanPreviewRequest', () => {
  const saved = (mode?: string) => ({
    id: 'plan-1', name: 'Saved', enabled: true, auto_purchase: false, notification_days_before: 3,
    services: { 'aws/ec2#g1': { provider: 'aws', service: 'ec2', group_id: 'g1', enabled: true, term: 1, payment: 'no-upfront', coverage: 80, bound_count: 2 } },
    ramp_schedule: { type: 'weekly', percent_per_step: 25, step_interval_days: 7, current_step: 0, ...(mode ? { allocation_mode: mode } : {}) },
  });
  const edit = async (plan: ReturnType<typeof saved>) => {
    (api.getPlan as jest.Mock).mockResolvedValue(plan);
    await editPlan('plan-1');
    plansState.planSelectedAccounts = [{ id: 'a1', name: 'Prod', external_id: '111' }];
    updatePlanAccountIdsField();
  };

  it('names the stored ladder of a bound edit and sends no service fields', async () => {
    await edit(saved('bound_groups'));
    const body = buildPlanPreviewRequest();
    expect(body).toMatchObject({ plan_id: 'plan-1', target_accounts: ['a1'], notification_days_before: 3 });
    expect(body).not.toHaveProperty('provider');
    expect(body).not.toHaveProperty('groups');
  });

  it('sends no plan_id for a flat edit or a new ladder', async () => {
    ramp('weekly-25pct');
    expect(buildPlanPreviewRequest()).not.toHaveProperty('plan_id');
    await edit(saved());
    expect(buildPlanPreviewRequest()).toMatchObject({ provider: 'aws' });
    expect(buildPlanPreviewRequest()).not.toHaveProperty('plan_id');
  });
});

it('announces an account change so the preview reprices', () => {
  const heard = jest.fn();
  document.addEventListener(PLAN_ACCOUNTS_CHANGED, heard);
  updatePlanAccountIdsField();
  document.removeEventListener(PLAN_ACCOUNTS_CHANGED, heard);
  expect(heard).toHaveBeenCalledTimes(1);
});

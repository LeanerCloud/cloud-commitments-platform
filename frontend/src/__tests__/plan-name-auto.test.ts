// The default ladder name follows the selected services and the ramp, until the user types their own.
import { setupHtmlDom } from './html-harness';
import { openNewPlanModal, openCreatePlanModal, closePlanModal, setupPlanHandlers, _resetRampHandlersForTest } from '../plans';
import { applyPlanForm } from '../lib/plan-form-draft';
import { plansState } from '../plansflow/plansState';
import * as api from '../api';

jest.mock('../api', () => ({
  getPlan: jest.fn(), createPlan: jest.fn(), getConfig: jest.fn().mockResolvedValue({ global: { auto_purchase_enabled: true } }),
  listPlanAccounts: jest.fn().mockResolvedValue([]), listAccountsMinimal: jest.fn().mockResolvedValue([]),
}));
jest.mock('../state', () => ({
  getCurrentUser: jest.fn(),
  subscribeProvider: jest.fn().mockReturnValue(() => {}), subscribeAccount: jest.fn().mockReturnValue(() => {}),
}));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

const name = (): HTMLInputElement => document.getElementById('plan-name') as HTMLInputElement;
function chooseRamp(value: string): void {
  const radio = document.querySelector<HTMLInputElement>(`input[name="ramp-schedule"][value="${value}"]`)!;
  radio.checked = true;
  radio.dispatchEvent(new Event('change', { bubbles: true }));
}
function type(value: string): void {
  name().value = value;
  name().dispatchEvent(new Event('input', { bubbles: true }));
}
const recs = (...services: string[]): readonly api.Recommendation[] =>
  services.map((service, i) => ({ id: `r${i}`, provider: 'aws', service, term: 1, payment: 'no-upfront' })) as unknown as readonly api.Recommendation[];

beforeEach(() => {
  jest.clearAllMocks();
  setupHtmlDom();
  _resetRampHandlersForTest();
  setupPlanHandlers();
  plansState.pendingPlanRecommendations = [];
  plansState.planSelectedAccounts = [];
});
afterEach(() => { closePlanModal(); });

describe('default name and the selected services', () => {
  it('names a two-service selection after both services', () => {
    openCreatePlanModal(recs('compute', 'relational-db'));
    chooseRamp('monthly-10pct');
    expect(name().value).toBe('Compute + Relational DB Monthly 10% Ramp-up (10 months)');
  });

  it('summarises more than two services', () => {
    openCreatePlanModal(recs('compute', 'relational-db', 'cache'));
    chooseRamp('monthly-10pct');
    expect(name().value).toBe('Mixed (3 services) Monthly 10% Ramp-up (10 months)');
  });

  it('lists the services alphabetically whatever the selection order', () => {
    openCreatePlanModal(recs('relational-db', 'compute'));
    chooseRamp('monthly-10pct');
    expect(name().value).toBe('Compute + Relational DB Monthly 10% Ramp-up (10 months)');
  });

  it('keeps the single-service format and lists a repeated service once', () => {
    openCreatePlanModal(recs('compute', 'compute'));
    chooseRamp('monthly-10pct');
    expect(name().value).toBe('Compute Monthly 10% Ramp-up (10 months)');
  });
});

describe('typed name', () => {
  it('is kept when a ramp is picked afterwards', () => {
    openNewPlanModal();
    type('Q1 savings');
    chooseRamp('weekly-25pct');
    expect(name().value).toBe('Q1 savings');
  });

  it('follows the ramp while untouched', () => {
    openNewPlanModal();
    chooseRamp('weekly-25pct');
    expect(name().value).toContain('Weekly 25% Ramp-up');
  });

  it('follows the ramp again once the field is cleared', () => {
    openNewPlanModal();
    type('Q1 savings');
    type('');
    chooseRamp('weekly-25pct');
    expect(name().value).toContain('Weekly 25% Ramp-up');
  });

  it('is forgotten when the modal is reopened', () => {
    openNewPlanModal();
    type('Q1 savings');
    closePlanModal();
    openNewPlanModal();
    chooseRamp('weekly-25pct');
    expect(name().value).toContain('Weekly 25% Ramp-up');
  });

  it('is kept when it was restored without an input event', () => {
    openNewPlanModal();
    applyPlanForm(document.getElementById('plan-form') as HTMLFormElement, { ramp: 'immediate', fields: { 'plan-name': 'Restored draft' } });
    chooseRamp('weekly-25pct');
    expect(name().value).toBe('Restored draft');
  });
});

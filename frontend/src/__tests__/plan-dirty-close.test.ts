// Closing a ladder form with unsaved changes asks first; a clean form closes at once.
import * as api from '../api';
import { editPlan } from '../plansflow/planEdit';
import { openNewPlanModal, openCreatePlanModal, closePlanModal, requestClosePlanModal, setupPlanHandlers, _resetRampHandlersForTest } from '../plans';
import { initRouter } from '../navigation';
import { setPathname } from './navigation-harness';
import { dismissOpenConfirms } from '../confirmDialog';
import * as state from '../state';

jest.mock('../api', () => ({ getPlan: jest.fn(), listPlanAccounts: jest.fn().mockResolvedValue([]), listAccountsMinimal: jest.fn().mockResolvedValue([]) }));
jest.mock('../state', () => ({
  getCurrentUser: jest.fn(), getCurrentProvider: jest.fn().mockReturnValue('all'),
  subscribeProvider: jest.fn().mockReturnValue(() => {}), subscribeAccount: jest.fn().mockReturnValue(() => {}),
}));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

function buildPlanModalDOM(): void {
  _resetRampHandlersForTest(); // listeners bind to the DOM built below
  const radios = ['immediate', 'weekly-25pct', 'monthly-10pct', 'custom']
    .map((v, i) => `<input type="radio" name="ramp-schedule" value="${v}"${i ? '' : ' checked'}>`).join('');
  document.body.innerHTML = `<div id="plan-modal"><h3 id="plan-modal-title"></h3><form id="plan-form">
    <input type="hidden" id="plan-id"><input type="text" id="plan-name"><input type="hidden" id="plan-account-ids">
    <div id="plan-accounts-selected"></div><textarea id="plan-description"></textarea>
    <select id="plan-provider"><option value="aws">AWS</option><option value="azure">Azure</option></select>
    <select id="plan-service"><optgroup label="AWS" data-provider="aws"><option value="ec2">EC2</option></optgroup></select>
    <select id="plan-term"><option value="1">1</option></select><select id="plan-payment"><option value="no-upfront">No</option></select>
    <input type="number" id="plan-coverage" value="80"><input type="checkbox" id="plan-auto-purchase">
    <input type="number" id="plan-notify-days" value="3"><input type="checkbox" id="plan-enabled" checked>
    ${radios}
    <div id="custom-ramp-config" class="hidden"><input type="number" id="ramp-step-percent" value="20"><input type="number" id="ramp-interval-days" value="7"></div></form></div>`;
}


function backSessionStorage(): void {
  const store = new Map<string, string>();
  const m = sessionStorage as unknown as Record<'getItem' | 'setItem' | 'removeItem' | 'clear', jest.Mock>;
  m.getItem.mockImplementation((k: string) => store.get(k) ?? null);
  m.setItem.mockImplementation((k: string, v: string) => { store.set(k, v); });
  m.removeItem.mockImplementation((k: string) => { store.delete(k); });
  m.clear.mockImplementation(() => store.clear());
}
const KEY = 'cudly:plan-form-draft';
const el = <T extends HTMLElement>(id: string): T => document.getElementById(id) as T;
const modal = (): HTMLElement => el('plan-modal');
const prompts = (): HTMLElement[] => Array.from(document.querySelectorAll<HTMLElement>('.modal-confirm-backdrop'));
const click = (label: string): void => {
  Array.from(document.querySelectorAll<HTMLButtonElement>('.modal-confirm button')).find(b => b.textContent === label)!.click();
};
function edit(): void {
  const name = el<HTMLInputElement>('plan-name');
  name.value = 'Edited';
  name.dispatchEvent(new Event('input', { bubbles: true }));
}
const flush = async (): Promise<void> => { await Promise.resolve(); await Promise.resolve(); await jest.advanceTimersByTimeAsync(400); };
const pressEscape = (target: Element): void => {
  target.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
};
function back(id: number): void {
  setPathname('/home');
  window.dispatchEvent(new PopStateEvent('popstate', { state: { id } }));
}

describe('discard prompt for a dirty ladder form', () => {
  let go: jest.SpyInstance;
  beforeAll(() => initRouter());
  beforeEach(async () => {
    jest.useFakeTimers();
    backSessionStorage();
    sessionStorage.clear();
    (state.getCurrentUser as jest.Mock).mockReturnValue({ id: 'u1', email: 'a@example.com', groups: [] });
    document.body.innerHTML = '';
    buildPlanModalDOM();
    document.body.insertAdjacentHTML('beforeend', ['home', 'plans'].map(t => `<button class="tab-btn" data-tab="${t}"></button><div id="${t}-tab" class="tab-content active"></div>`).join(''));
    setPathname('/plans');
    setupPlanHandlers();
    openNewPlanModal();
    await flush();
    go = jest.spyOn(window.history, 'go').mockImplementation(() => undefined);
  });
  afterEach(() => {
    go.mockRestore();
    dismissOpenConfirms();
    closePlanModal();
    jest.useRealTimers();
  });

  it('closes a clean form at once, by every path', async () => {
    requestClosePlanModal();
    expect(modal().classList.contains('hidden')).toBe(true);
    openNewPlanModal();
    await flush();
    pressEscape(el('plan-name'));
    expect(modal().classList.contains('hidden')).toBe(true);
    expect(prompts()).toHaveLength(0);
  });

  it('asks before closing a dirty form and keeps it open on Keep editing', async () => {
    edit();
    await flush();
    requestClosePlanModal();
    expect(prompts()).toHaveLength(1);
    expect(document.querySelector('.modal-confirm-title')!.textContent).toBe('Discard your changes to this ladder?');
    expect(document.activeElement!.textContent).toBe('Keep editing');
    expect(Array.from(document.querySelectorAll('.modal-confirm button')).map(b => b.textContent)).toContain('Discard changes');
    click('Keep editing');
    await flush();
    expect(modal().classList.contains('hidden')).toBe(false);
    expect(el<HTMLInputElement>('plan-name').value).toBe('Edited');
    expect(sessionStorage.getItem(KEY)).not.toBeNull();
  });

  it('closes on Discard changes and clears the session draft only then', async () => {
    edit();
    await flush();
    requestClosePlanModal();
    expect(sessionStorage.getItem(KEY)).not.toBeNull();
    click('Discard changes');
    await flush();
    expect(modal().classList.contains('hidden')).toBe(true);
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('routes Escape through the prompt from the form and from outside it, without a second prompt', async () => {
    edit();
    await flush();
    pressEscape(el('plan-name'));
    expect(prompts()).toHaveLength(1);
    expect(modal().classList.contains('hidden')).toBe(false);
    pressEscape(document.body); // Escape inside the prompt only cancels the prompt
    await flush();
    expect(prompts()).toHaveLength(0);
    expect(modal().classList.contains('hidden')).toBe(false);
    (document.activeElement as HTMLElement | null)?.blur();
    pressEscape(document.body);
    expect(prompts()).toHaveLength(1);
    pressEscape(el('plan-name'));
    await flush();
    expect(prompts()).toHaveLength(0);
  });

  it('does not stack a second prompt on repeated Cancel', async () => {
    edit();
    await flush();
    requestClosePlanModal();
    requestClosePlanModal();
    expect(prompts()).toHaveLength(1);
  });

  it('is not prompted by a form whose edit was put back', async () => {
    const original = el<HTMLInputElement>('plan-name').value;
    edit();
    el<HTMLInputElement>('plan-name').value = original;
    el<HTMLInputElement>('plan-name').dispatchEvent(new Event('input', { bubbles: true }));
    await flush();
    requestClosePlanModal();
    expect(prompts()).toHaveLength(0);
    expect(modal().classList.contains('hidden')).toBe(true);
  });

  it('keeps the user on the page when Back hits a dirty form, and prompts once', async () => {
    edit();
    await flush();
    back(3);
    expect(prompts()).toHaveLength(1);
    expect(modal().classList.contains('hidden')).toBe(false);
    expect(el('plans-tab').classList.contains('active')).toBe(true);
    expect(go).toHaveBeenCalledWith(-3);
    back(0); // the echo of history.go(-3) lands on the current entry
    expect(prompts()).toHaveLength(1);
  });

  it('treats Back with the prompt open as Keep editing and does not re-prompt', async () => {
    edit();
    await flush();
    requestClosePlanModal();
    back(2);
    await flush();
    back(0);
    await flush();
    expect(prompts()).toHaveLength(0);
    expect(modal().classList.contains('hidden')).toBe(false);
    expect(el('plans-tab').classList.contains('active')).toBe(true);
    expect(go).toHaveBeenCalledWith(-2);
  });

  it('lets Back through a clean form: the dialog closes and the page switches', () => {
    back(1);
    expect(modal().classList.contains('hidden')).toBe(true);
    expect(el('home-tab').classList.contains('active')).toBe(true);
  });

  it('closes without a prompt when a save succeeds', async () => {
    edit();
    await flush();
    closePlanModal(); // what a successful Save calls
    expect(prompts()).toHaveLength(0);
    expect(modal().classList.contains('hidden')).toBe(true);
    expect(sessionStorage.getItem(KEY)).toBeNull();
  });

  it('does not count chips that load after open as an edit: Edit and Ladder from selected', async () => {
    const acct = { id: 'a1', name: 'Prod', external_id: 'x1', provider: 'aws' };
    (api.listPlanAccounts as jest.Mock).mockImplementation(() => new Promise(r => setTimeout(() => r([acct]), 200)));
    (api.getPlan as jest.Mock).mockResolvedValue({
      id: 'p1', name: 'Saved', enabled: true, auto_purchase: false,
      services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
      ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0 },
    });
    closePlanModal();
    await editPlan('p1');
    await jest.advanceTimersByTimeAsync(300);
    expect(el('plan-accounts-selected').children).toHaveLength(1);
    requestClosePlanModal();
    expect(prompts()).toHaveLength(0);

    (api.listAccountsMinimal as jest.Mock).mockImplementation(() => new Promise(r => setTimeout(() => r([acct]), 200)));
    openCreatePlanModal([{ id: 'r1', provider: 'aws', service: 'ec2', cloud_account_id: 'a1' } as never]);
    await jest.advanceTimersByTimeAsync(300);
    expect(el('plan-accounts-selected').children).toHaveLength(1);
    requestClosePlanModal();
    expect(prompts()).toHaveLength(0);
    (api.listPlanAccounts as jest.Mock).mockResolvedValue([]);
    (api.listAccountsMinimal as jest.Mock).mockResolvedValue([]);
  });

  it('stays dirty when the user edits before the chips arrive', async () => {
    (api.listPlanAccounts as jest.Mock).mockImplementation(() => new Promise(r => setTimeout(() => r([{ id: 'a1', name: 'Prod', external_id: 'x1', provider: 'aws' }]), 200)));
    (api.getPlan as jest.Mock).mockResolvedValue({
      id: 'p1', name: 'Saved', enabled: true, auto_purchase: false,
      services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
      ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0 },
    });
    closePlanModal();
    await editPlan('p1');
    edit();
    await jest.advanceTimersByTimeAsync(300);
    requestClosePlanModal();
    expect(prompts()).toHaveLength(1);
    (api.listPlanAccounts as jest.Mock).mockResolvedValue([]);
  });

  it('removes the prompt when a save finishes while it is open', async () => {
    edit();
    await flush();
    requestClosePlanModal();
    expect(prompts()).toHaveLength(1);
    closePlanModal();
    expect(prompts()).toHaveLength(0);
  });

  it('treats a real Back to an entry with the same id as navigation, and ignores only our own undo', async () => {
    closePlanModal();
    back(9);
    openNewPlanModal();
    edit();
    await flush();
    back(9); // a Back to an entry carrying the current id is still a Back
    expect(prompts()).toHaveLength(1);
    expect(go).not.toHaveBeenCalled();
    click('Keep editing');
    await flush();
    back(14);
    expect(go).toHaveBeenCalledWith(-5);
    back(9); // the echo of that undo
    expect(prompts()).toHaveLength(1);
  });
});

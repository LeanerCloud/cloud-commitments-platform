// Plan cards: a pre-limit plan with Auto-Purchase on and no limit says it will not buy, and re-enabling a disabled
// one is refused by the server with a coded 400 that shows on the card, not as a toast.
import { loadPlans, TOGGLE_FORBIDDEN_FALLBACK_MESSAGE } from '../plansflow/planCards';
import { showToast } from '../toast';
import * as api from '../api';

jest.mock('../api', () => ({
  getPlans: jest.fn(), patchPlan: jest.fn(), getPlannedPurchases: jest.fn().mockResolvedValue({ purchases: [] }),
  listPlanAccounts: jest.fn().mockResolvedValue([]),
}));
jest.mock('../state', () => ({ getCurrentAccountIDs: jest.fn().mockReturnValue([]), getCurrentProvider: jest.fn().mockReturnValue(''), getCurrentUser: jest.fn() }));
jest.mock('../permissions', () => ({ canAccess: jest.fn().mockReturnValue(true) }));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

const NOTE = 'Auto-Purchase on, no limit: will not buy';
const NEEDS_LIMIT = 'Set an automatic buying limit or turn off Auto-Purchase before enabling this ladder.';
const plan = (over: Record<string, unknown>): Record<string, unknown> => ({
  id: 'p1', name: 'Ladder', enabled: true, auto_purchase: true, max_step_commitment: null, notification_days_before: 3,
  services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
  ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0, current_step: 0, total_steps: 1 },
  ...over,
});
const list = (): HTMLElement => document.getElementById('plans-list') as HTMLElement;
const badge = (): string => list().querySelector('.plan-status .badge')?.textContent ?? '';
const rejection = (status: number, code?: string, message = 'server text'): Error =>
  Object.assign(new Error(message), { status, details: code ? { code } : undefined });
async function render(plans: Array<Record<string, unknown>>): Promise<void> {
  (api.getPlans as jest.Mock).mockResolvedValue({ plans });
  await loadPlans();
}
async function toggleCard(): Promise<void> {
  list().querySelector<HTMLInputElement>('[data-action="toggle-plan"]')!.click();
  await new Promise((resolve) => setTimeout(resolve, 0));
}

beforeEach(() => {
  jest.clearAllMocks();
  jest.spyOn(console, 'error').mockImplementation(() => {});
  document.body.innerHTML = '<div id="plans-list"></div><div id="planned-purchases-list"></div><button id="new-plan-btn"></button>';
});

describe('no-limit status', () => {
  it('says an enabled auto ladder with no limit will not buy, and does not call it Active', async () => {
    await render([plan({})]);
    expect(list().textContent).toContain(NOTE);
    expect(badge()).toBe('No limit');
  });

  it('says it on a disabled legacy ladder too, keeping its Disabled status', async () => {
    await render([plan({ enabled: false })]);
    expect(list().textContent).toContain(NOTE);
    expect(badge()).toBe('Disabled');
  });

  it.each([
    ['an auto ladder with a limit', { max_step_commitment: 500 }],
    ['a manual ladder without one', { auto_purchase: false }],
    ['a limit of zero is still a limit', { max_step_commitment: 0 }],
  ])('stays silent for %s', async (_name, over) => {
    await render([plan(over)]);
    expect(list().textContent).not.toContain(NOTE);
    expect(badge()).not.toBe('No limit');
  });
});

describe('enabling a disabled legacy ladder from the card', () => {
  beforeEach(async () => { await render([plan({ enabled: false })]); });

  it('shows the limit message on the card, puts the switch back and does not toast or reload', async () => {
    (api.patchPlan as jest.Mock).mockRejectedValue(rejection(400, 'auto_purchase_requires_cap'));
    await toggleCard();
    const note = list().querySelector<HTMLElement>('[data-plan-error]')!;
    expect(note.classList.contains('hidden')).toBe(false);
    expect(note.textContent).toBe(NEEDS_LIMIT);
    expect(note.getAttribute('role')).toBe('alert');
    const toggle = list().querySelector<HTMLInputElement>('[data-action="toggle-plan"]')!;
    expect(toggle.checked).toBe(false);
    expect(toggle.getAttribute('aria-describedby')).toBe(note.id);
    expect(note.closest('.plan-card')).not.toBeNull();
    expect(showToast).not.toHaveBeenCalled();
    expect(api.getPlans).toHaveBeenCalledTimes(1);
    expect(api.patchPlan).toHaveBeenCalledWith('p1', { enabled: true });
  });

  it('is matched on the code: any other failure keeps the toast and the reload', async () => {
    (api.patchPlan as jest.Mock).mockRejectedValue(rejection(400, 'something_else'));
    await toggleCard();
    expect(showToast).toHaveBeenCalledWith(expect.objectContaining({ kind: 'error', message: 'Failed to update ladder' }));
    expect(api.getPlans).toHaveBeenCalledTimes(2);
  });

  it('keeps the toast for a 500', async () => {
    (api.patchPlan as jest.Mock).mockRejectedValue(rejection(500));
    await toggleCard();
    expect(showToast).toHaveBeenCalledTimes(1);
  });

  it('hides the message again as soon as the next attempt starts', async () => {
    (api.patchPlan as jest.Mock).mockRejectedValueOnce(rejection(400, 'auto_purchase_requires_cap')).mockReturnValueOnce(new Promise(() => {}));
    await toggleCard();
    expect(list().querySelector('[data-plan-error]')!.classList.contains('hidden')).toBe(false);
    await toggleCard();
    expect(list().querySelector('[data-plan-error]')!.classList.contains('hidden')).toBe(true);
  });
});

describe('enabling an armed ladder when authorization fails with 403', () => {
  const SERVER_403 = 'permission denied: arming grant does not cover all accounts on this ladder';

  beforeEach(async () => {
    await render([plan({ enabled: false, auto_purchase: true, max_step_commitment: 500 })]);
  });

  it('shows the server 403 message inline on the card, reverts the switch, and does not toast or reload', async () => {
    (api.patchPlan as jest.Mock).mockRejectedValue(rejection(403, undefined, SERVER_403));
    await toggleCard();
    const note = list().querySelector<HTMLElement>('[data-plan-error]')!;
    expect(note.classList.contains('hidden')).toBe(false);
    expect(note.textContent).toBe(SERVER_403);
    expect(note.getAttribute('role')).toBe('alert');
    const toggle = list().querySelector<HTMLInputElement>('[data-action="toggle-plan"]')!;
    expect(toggle.checked).toBe(false);
    expect(toggle.getAttribute('aria-describedby')).toBe(note.id);
    expect(showToast).not.toHaveBeenCalled();
    expect(api.getPlans).toHaveBeenCalledTimes(1);
    expect(api.patchPlan).toHaveBeenCalledWith('p1', { enabled: true });
  });

  it.each([
    ['an empty message', ''],
    ['a whitespace-only message', '   '],
  ])('falls back safely on a 403 with %s', async (_label, message) => {
    (api.patchPlan as jest.Mock).mockRejectedValue(rejection(403, undefined, message));
    await toggleCard();
    const note = list().querySelector<HTMLElement>('[data-plan-error]')!;
    expect(note.classList.contains('hidden')).toBe(false);
    expect(note.textContent).toBe(TOGGLE_FORBIDDEN_FALLBACK_MESSAGE);
    const toggle = list().querySelector<HTMLInputElement>('[data-action="toggle-plan"]')!;
    expect(toggle.checked).toBe(false);
    expect(showToast).not.toHaveBeenCalled();
    expect(api.getPlans).toHaveBeenCalledTimes(1);
  });

  it('clears the 403 message as soon as the next toggle attempt starts', async () => {
    (api.patchPlan as jest.Mock)
      .mockRejectedValueOnce(rejection(403, undefined, SERVER_403))
      .mockReturnValueOnce(new Promise(() => {}));
    await toggleCard();
    expect(list().querySelector('[data-plan-error]')!.classList.contains('hidden')).toBe(false);
    await toggleCard();
    expect(list().querySelector('[data-plan-error]')!.classList.contains('hidden')).toBe(true);
  });
});

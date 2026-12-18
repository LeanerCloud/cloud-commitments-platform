/**
 * Add Purchases modal: double-submit guard, step cap, global auto-purchase
 * and global auto-purchase notice.
 */
import './plans-range-validation-harness';
import { openAddPurchasesModal, AUTO_PURCHASE_DISABLED_NOTICE, AUTO_PURCHASE_OFF_REFUSAL } from '../plansflow/addPurchases';
import * as api from '../api';
import { canAccess } from '../permissions';

jest.mock('../permissions', () => ({ canAccess: jest.fn().mockReturnValue(true) }));
import { flushPromises } from './flush-promises';

const create = api.createPlannedPurchases as jest.Mock;
const getConfig = api.getConfig as jest.Mock;
const count = (): HTMLInputElement => document.getElementById('add-purchases-count') as HTMLInputElement;
const form = (): HTMLFormElement => document.getElementById('add-purchases-form') as HTMLFormElement;
const submit = (): HTMLButtonElement => document.querySelector('#add-purchases-modal button[type="submit"]') as HTMLButtonElement;
const notice = (): HTMLElement => document.getElementById('add-purchases-auto-notice') as HTMLElement;

beforeEach(() => {
  jest.clearAllMocks();
  document.body.replaceChildren();
  getConfig.mockResolvedValue({ global: { auto_purchase_enabled: true } });
});

describe('Add Purchases in-flight guard', () => {
  it('sends one POST for a double submit and disables the button while pending', async () => {
    let resolve!: (v: unknown) => void;
    create.mockReturnValue(new Promise(r => { resolve = r; }));
    await openAddPurchasesModal('p1', 'Ladder', 3);

    form().dispatchEvent(new Event('submit', { cancelable: true }));
    form().dispatchEvent(new Event('submit', { cancelable: true }));

    expect(create).toHaveBeenCalledTimes(1);
    expect(submit().disabled).toBe(true);
    resolve({});
    await flushPromises();
  });

  it('re-enables the button and allows a retry after a failure', async () => {
    create.mockRejectedValueOnce(new Error('boom')).mockResolvedValue({});
    await openAddPurchasesModal('p1', 'Ladder', 3);

    form().dispatchEvent(new Event('submit', { cancelable: true }));
    await flushPromises();
    expect(submit().disabled).toBe(false);
    expect(document.getElementById('add-purchases-error')!.textContent).toBe('boom');

    form().dispatchEvent(new Event('submit', { cancelable: true }));
    await flushPromises();
    expect(create).toHaveBeenCalledTimes(2);
  });
});

describe('Add Purchases step cap', () => {
  it('caps the count at the ladder remaining steps and says so', async () => {
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: false, stepsLeft: 3 });
    expect(count().max).toBe('3');
    expect(document.getElementById('add-purchases-modal')!.textContent).toContain('at most 3');

    count().value = '4';
    count().dispatchEvent(new Event('input'));
    expect(submit().disabled).toBe(true);
    form().dispatchEvent(new Event('submit', { cancelable: true }));
    await flushPromises();
    expect(create).not.toHaveBeenCalled();
    expect(document.getElementById('add-purchases-error')!.textContent).toContain('between 1 and 3');
  });

  it.each([NaN, 80])('keeps the 52 cap when stepsLeft is %s', async stepsLeft => {
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: false, stepsLeft });
    expect(count().max).toBe('52');
  });
});

describe('Add Purchases on a completed ladder', () => {
  it('disables submit and says no steps are left', async () => {
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: false, stepsLeft: 0 });
    expect(submit().disabled).toBe(true);
    expect(document.getElementById('add-purchases-error')!.textContent).toContain('no steps left');
    form().dispatchEvent(new Event('submit', { cancelable: true }));
    await flushPromises();
    expect(create).not.toHaveBeenCalled();
  });
});

describe('Add Purchases per-dialog submit state', () => {
  it('a reopened dialog for another ladder is not blocked by the first one pending request', async () => {
    let resolveA!: (v: unknown) => void;
    create.mockReturnValueOnce(new Promise(r => { resolveA = r; })).mockReturnValue(new Promise(() => undefined));
    await openAddPurchasesModal('A', 'Ladder A', 3);
    form().dispatchEvent(new Event('submit', { cancelable: true }));
    expect(create).toHaveBeenCalledTimes(1);

    await openAddPurchasesModal('B', 'Ladder B', 3);
    const dialogB = document.getElementById('add-purchases-modal');
    form().dispatchEvent(new Event('submit', { cancelable: true }));
    expect(create).toHaveBeenCalledTimes(2);
    expect(create).toHaveBeenLastCalledWith('B', 1, expect.any(String));

    resolveA({});
    await flushPromises();
    expect(document.getElementById('add-purchases-modal')).toBe(dialogB);
  });

  it('re-enables submit through the validity sync, not unconditionally', async () => {
    create.mockRejectedValue(new Error('boom'));
    await openAddPurchasesModal('p1', 'Ladder', 3);
    form().dispatchEvent(new Event('submit', { cancelable: true }));
    count().value = '0';
    count().dispatchEvent(new Event('input'));
    await flushPromises();
    expect(submit().disabled).toBe(true);
  });
});

describe('Add Purchases global auto-purchase notice', () => {
  it('shows the notice up front for an auto-purchase ladder when the global switch is off', async () => {
    getConfig.mockResolvedValue({ global: { auto_purchase_enabled: false } });
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: true, stepsLeft: 5 });
    await flushPromises();
    expect(notice().textContent).toBe(AUTO_PURCHASE_DISABLED_NOTICE);
    const link = notice().querySelector('a')!;
    expect(link.textContent).toBe('Global Auto-Purchase');
    expect(link.getAttribute('href')).toBe('/admin/purchasing#global-auto-purchase');
    expect(link.target).toBe('_blank');
  });

  it('stays hidden when the global switch is on', async () => {
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: true, stepsLeft: 5 });
    await flushPromises();
    expect(notice().textContent).toBe('');
  });

  it('does not read the config without view access to config', async () => {
    (canAccess as jest.Mock).mockReturnValueOnce(false);
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: true, stepsLeft: 5 });
    await flushPromises();
    expect(getConfig).not.toHaveBeenCalled();
  });

  it('does not read the config for a non-auto ladder', async () => {
    getConfig.mockResolvedValue({ global: { auto_purchase_enabled: false } });
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: false, stepsLeft: 5 });
    await flushPromises();
    expect(getConfig).not.toHaveBeenCalled();
    expect(notice().textContent).toBe('');
  });
});

describe('Add Purchases 409 for the global switch', () => {
  const refuse = (status: number, details?: Record<string, unknown>) =>
    create.mockRejectedValue(Object.assign(new Error('automatic purchasing is disabled globally'), { status, details }));
  const errorBox = (): HTMLElement => document.getElementById('add-purchases-error') as HTMLElement;
  const send = async (): Promise<void> => {
    await openAddPurchasesModal('p1', 'Ladder', 3);
    form().dispatchEvent(new Event('submit', { cancelable: true }));
    await flushPromises();
  };

  it('branches on the code and links the setting', async () => {
    refuse(409, { code: 'auto_purchase_disabled_globally' });
    await send();
    expect(errorBox().textContent).toBe(AUTO_PURCHASE_OFF_REFUSAL);
    expect(errorBox().querySelector('a')!.getAttribute('href')).toBe('/admin/purchasing#global-auto-purchase');
  });

  it('shows the same text without a link when the user cannot view config', async () => {
    refuse(409, { code: 'auto_purchase_disabled_globally' });
    (canAccess as jest.Mock).mockImplementation((_a: string, r: string) => r !== 'config');
    await send();
    (canAccess as jest.Mock).mockReturnValue(true);
    expect(errorBox().textContent).toBe(AUTO_PURCHASE_OFF_REFUSAL);
    expect(errorBox().querySelector('a')).toBeNull();
  });

  it('keeps the raw message for an uncoded 409 and for another status with the code', async () => {
    refuse(409);
    await send();
    expect(errorBox().textContent).toBe('automatic purchasing is disabled globally');
    expect(errorBox().querySelector('a')).toBeNull();
    refuse(400, { code: 'auto_purchase_disabled_globally' });
    await send();
    expect(errorBox().textContent).toBe('automatic purchasing is disabled globally');
  });
});

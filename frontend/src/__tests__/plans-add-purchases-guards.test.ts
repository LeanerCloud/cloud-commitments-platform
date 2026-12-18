/**
 * Add Purchases modal: double-submit guard, step cap, global auto-purchase
 * and global auto-purchase notice.
 */
import './plans-range-validation-harness';
import { openAddPurchasesModal, AUTO_PURCHASE_DISABLED_NOTICE } from '../plansflow/addPurchases';
import * as api from '../api';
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

  it.each([NaN, 0, 80])('keeps the 52 cap when stepsLeft is %s', async stepsLeft => {
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: false, stepsLeft });
    expect(count().max).toBe('52');
  });
});

describe('Add Purchases global auto-purchase notice', () => {
  it('shows the notice up front for an auto-purchase ladder when the global switch is off', async () => {
    getConfig.mockResolvedValue({ global: { auto_purchase_enabled: false } });
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: true, stepsLeft: 5 });
    await flushPromises();
    expect(notice().classList.contains('hidden')).toBe(false);
    expect(notice().textContent).toBe(AUTO_PURCHASE_DISABLED_NOTICE);
  });

  it('stays hidden when the global switch is on', async () => {
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: true, stepsLeft: 5 });
    await flushPromises();
    expect(notice().classList.contains('hidden')).toBe(true);
  });

  it('does not read the config for a non-auto ladder', async () => {
    getConfig.mockResolvedValue({ global: { auto_purchase_enabled: false } });
    await openAddPurchasesModal('p1', 'Ladder', 3, { autoPurchase: false, stepsLeft: 5 });
    await flushPromises();
    expect(getConfig).not.toHaveBeenCalled();
    expect(notice().classList.contains('hidden')).toBe(true);
  });
});

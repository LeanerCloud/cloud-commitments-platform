/**
 * Global Auto-Purchase switch in Admin > Purchasing policies > Approval
 * controls. The toggle saves on its own (never via the shared Save button),
 * arming needs a confirm and execute:purchases, and an ambiguous failure
 * re-reads the server instead of guessing.
 */
jest.mock('../api', () => ({
  getConfig: jest.fn(),
  updateConfig: jest.fn(),
}));
jest.mock('../state', () => ({ getCurrentUser: jest.fn() }));
jest.mock('../toast', () => ({ showToast: jest.fn() }));

import fs from 'fs';
import path from 'path';
import * as api from '../api';
import * as state from '../state';
import { showToast } from '../toast';
import { applyReadOnlySettings } from '../modules/settings-fields';
import { autoPurchaseSwitchDisabled, autoPurchaseWriteCount, initAutoPurchaseSwitch } from '../settingsflow/autoPurchaseSwitch';

type Perm = { action: string; resource: string };
const PURCHASER: Perm[] = [{ action: 'update', resource: 'config' }, { action: 'execute', resource: 'purchases' }];
const ADMIN_NO_PURCHASER: Perm[] = [{ action: 'admin', resource: '*' }];
const VIEWER: Perm[] = [{ action: 'view', resource: 'config' }];

function login(perms: Perm[]): void {
  (state.getCurrentUser as jest.Mock).mockReturnValue({
    id: 'u', email: 'u@example.com', groups: [], effectivePermissions: perms,
  });
}

function buildDom(): void {
  document.body.innerHTML = `
    <section id="purchasing-panel">
      <input type="checkbox" id="setting-auto-purchase-enabled" data-gate="self">
      <p id="setting-auto-purchase-note" class="hidden"></p>
      <p id="setting-auto-purchase-error" class="hidden" role="alert"></p>
      <input type="checkbox" id="setting-require-different-approver">
    </section>`;
}

const toggle = (): HTMLInputElement => document.getElementById('setting-auto-purchase-enabled') as HTMLInputElement;
const errorText = (): string => document.getElementById('setting-auto-purchase-error')?.textContent ?? '';
const flush = (): Promise<void> => new Promise((r) => setTimeout(r, 0));
const flip = async (): Promise<void> => {
  toggle().checked = !toggle().checked;
  toggle().dispatchEvent(new Event('change', { bubbles: true }));
  await flush();
};
const dialog = (): HTMLElement | null => document.querySelector('.modal-confirm-backdrop');
const confirmBtn = (): HTMLButtonElement => document.querySelector('.modal-confirm .btn-destructive') as HTMLButtonElement;
const apiErr = (message: string, status: number): Error => Object.assign(new Error(message), { status });

describe('Global Auto-Purchase switch', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    (api.updateConfig as jest.Mock).mockResolvedValue({ status: 'ok' });
    buildDom();
    login(PURCHASER);
  });
  afterEach(() => { document.querySelectorAll('.modal-confirm-backdrop').forEach((n) => n.remove()); });

  it('loads the checked state from the config', () => {
    initAutoPurchaseSwitch(true);
    expect(toggle().checked).toBe(true);
    expect(toggle().disabled).toBe(false);
  });

  it('turning off saves only the key, with no dialog', async () => {
    initAutoPurchaseSwitch(true);
    await flip();
    expect(dialog()).toBeNull();
    expect(api.updateConfig).toHaveBeenCalledTimes(1);
    expect(api.updateConfig).toHaveBeenCalledWith({ auto_purchase_enabled: false });
    expect(showToast).toHaveBeenCalledWith(expect.objectContaining({ kind: 'success' }));
    expect(toggle().checked).toBe(false);
  });

  it('turning on opens a confirm focused on Cancel and saves only after Confirm', async () => {
    initAutoPurchaseSwitch(false);
    await flip();
    expect(api.updateConfig).not.toHaveBeenCalled();
    expect(document.activeElement?.textContent).toBe('Cancel');
    confirmBtn().click();
    await flush();
    expect(api.updateConfig).toHaveBeenCalledTimes(1);
    expect(api.updateConfig).toHaveBeenCalledWith({ auto_purchase_enabled: true });
    expect(toggle().checked).toBe(true);
    expect(toggle().disabled).toBe(false);
  });

  it.each([
    ['Cancel', () => (document.querySelector('.modal-confirm .btn-secondary') as HTMLElement).click()],
    ['close-X', () => (document.querySelector('.modal-confirm-close') as HTMLElement).click()],
    ['backdrop', () => dialog()!.click()],
    ['Escape', () => document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))],
  ])('dismissing the confirm with %s reverts the box and sends nothing', async (_name, dismiss) => {
    initAutoPurchaseSwitch(false);
    await flip();
    dismiss();
    await flush();
    expect(api.updateConfig).not.toHaveBeenCalled();
    expect(toggle().checked).toBe(false);
    expect(toggle().disabled).toBe(false);
  });

  it('returns keyboard focus to the box after the confirm is dismissed', async () => {
    initAutoPurchaseSwitch(false);
    toggle().focus();
    await flip();
    expect(document.activeElement).not.toBe(toggle());
    (document.querySelector('.modal-confirm .btn-secondary') as HTMLElement).click();
    await flush();
    expect(document.activeElement).toBe(toggle());
  });

  it('drops a second change made while the confirm is open', async () => {
    initAutoPurchaseSwitch(false);
    await flip();
    expect(toggle().disabled).toBe(true);
    await flip();
    expect(document.querySelectorAll('.modal-confirm-backdrop')).toHaveLength(1);
    confirmBtn().click();
    await flush();
    expect(api.updateConfig).toHaveBeenCalledTimes(1);
  });

  it('a 403 reverts the box and shows the server text in the alert', async () => {
    (api.updateConfig as jest.Mock).mockRejectedValue(apiErr('the admin API key cannot turn it on', 403));
    initAutoPurchaseSwitch(false);
    await flip();
    confirmBtn().click();
    await flush();
    expect(toggle().checked).toBe(false);
    expect(errorText()).toBe('the admin API key cannot turn it on');
    expect(api.getConfig).not.toHaveBeenCalled();
    await flip();
    expect(errorText()).toBe('');
    document.querySelector<HTMLElement>('.modal-confirm .btn-secondary')?.click();
  });

  it('a 500 re-reads the server and shows what it reports', async () => {
    (api.updateConfig as jest.Mock).mockRejectedValue(apiErr('boom', 500));
    (api.getConfig as jest.Mock).mockResolvedValue({ global: { auto_purchase_enabled: true } });
    initAutoPurchaseSwitch(false);
    await flip();
    confirmBtn().click();
    await flush();
    expect(api.getConfig).toHaveBeenCalledTimes(1);
    expect(toggle().checked).toBe(true);
    expect(errorText()).toBe('Could not confirm the change. Global Auto-Purchase is now on.');
  });

  it('a network failure (status 0) takes the re-read path too', async () => {
    (api.updateConfig as jest.Mock).mockRejectedValue(apiErr('network', 0));
    (api.getConfig as jest.Mock).mockResolvedValue({ global: { auto_purchase_enabled: false } });
    initAutoPurchaseSwitch(false);
    await flip();
    confirmBtn().click();
    await flush();
    expect(toggle().checked).toBe(false);
    expect(errorText()).toBe('Could not confirm the change. Global Auto-Purchase is now off.');
  });

  it('a failed re-read leaves the box indeterminate and disabled with an unknown-state alert', async () => {
    (api.updateConfig as jest.Mock).mockRejectedValue(apiErr('boom', 500));
    (api.getConfig as jest.Mock).mockRejectedValue(apiErr('boom', 500));
    initAutoPurchaseSwitch(true);
    await flip();
    expect(api.updateConfig).toHaveBeenCalledWith({ auto_purchase_enabled: false });
    expect(toggle().indeterminate).toBe(true);
    expect(toggle().disabled).toBe(true);
    applyReadOnlySettings(null);
    expect(toggle().disabled).toBe(true);
    expect(errorText()).toContain('may be on or off');
    expect(errorText()).toContain('Reload this page');
  });

  it('a successful load after an unknown state clears indeterminate and re-enables the box', async () => {
    (api.updateConfig as jest.Mock).mockRejectedValue(apiErr('boom', 500));
    (api.getConfig as jest.Mock).mockRejectedValue(apiErr('boom', 500));
    initAutoPurchaseSwitch(true);
    await flip();
    expect(toggle().indeterminate).toBe(true);
    initAutoPurchaseSwitch(false);
    expect(toggle().indeterminate).toBe(false);
    expect(toggle().checked).toBe(false);
    expect(toggle().disabled).toBe(false);
    expect(errorText()).toBe('');
  });

  it('a load that started during an in-flight write and lands after it does not overwrite the result', async () => {
    let resolve!: (v: unknown) => void;
    (api.updateConfig as jest.Mock).mockReturnValue(new Promise((r) => { resolve = r; }));
    initAutoPurchaseSwitch(true);
    await flip();
    const loadStartedMidWrite = autoPurchaseWriteCount();
    resolve({ status: 'ok' });
    await flush();
    initAutoPurchaseSwitch(true, loadStartedMidWrite);
    expect(toggle().checked).toBe(false);
  });

  it('a load that started before a write does not overwrite the written value', async () => {
    initAutoPurchaseSwitch(true);
    const before = autoPurchaseWriteCount();
    await flip();
    expect(toggle().checked).toBe(false);
    initAutoPurchaseSwitch(true, before);
    expect(toggle().checked).toBe(false);
    initAutoPurchaseSwitch(true, autoPurchaseWriteCount());
    expect(toggle().checked).toBe(true);
  });

  it('after a 500 whose re-read is on, a user without execute:purchases can still turn it off', async () => {
    login([{ action: 'update', resource: 'config' }]);
    (api.updateConfig as jest.Mock).mockRejectedValue(apiErr('boom', 500));
    (api.getConfig as jest.Mock).mockResolvedValue({ global: { auto_purchase_enabled: true } });
    initAutoPurchaseSwitch(true);
    await flip();
    expect(api.updateConfig).toHaveBeenCalledWith({ auto_purchase_enabled: false });
    expect(toggle().checked).toBe(true);
    expect(toggle().disabled).toBe(false);
  });

  it('after a 500 whose re-read is off, a user without execute:purchases cannot arm it', async () => {
    login([{ action: 'update', resource: 'config' }]);
    (api.updateConfig as jest.Mock).mockRejectedValue(apiErr('boom', 500));
    (api.getConfig as jest.Mock).mockResolvedValue({ global: { auto_purchase_enabled: false } });
    initAutoPurchaseSwitch(true);
    await flip();
    expect(toggle().checked).toBe(false);
    expect(toggle().disabled).toBe(true);
  });

  describe('permission gate', () => {
    it('admin without execute:purchases: disabled while off, with a note', () => {
      login(ADMIN_NO_PURCHASER);
      initAutoPurchaseSwitch(false);
      expect(toggle().disabled).toBe(true);
      expect(document.getElementById('setting-auto-purchase-note')?.textContent).toContain('execute:purchases');
    });

    it('admin without execute:purchases: enabled while on, and stays gated after applyReadOnlySettings', () => {
      login(ADMIN_NO_PURCHASER);
      initAutoPurchaseSwitch(true);
      expect(toggle().disabled).toBe(false);
      expect(document.getElementById('setting-auto-purchase-note')?.classList.contains('hidden')).toBe(true);
      initAutoPurchaseSwitch(false);
      applyReadOnlySettings(null);
      expect(toggle().disabled).toBe(true);
    });

    it('applyReadOnlySettings does not re-enable an admin-gated switch (the RI exchange re-run)', () => {
      login(ADMIN_NO_PURCHASER);
      initAutoPurchaseSwitch(false);
      applyReadOnlySettings(null);
      expect(toggle().disabled).toBe(true);
      expect((document.getElementById('setting-require-different-approver') as HTMLInputElement).disabled).toBe(false);
    });

    it('a viewer cannot use the switch either way', () => {
      login(VIEWER);
      initAutoPurchaseSwitch(true);
      expect(toggle().disabled).toBe(true);
      expect(autoPurchaseSwitchDisabled(false)).toBe(true);
      applyReadOnlySettings(null);
      expect(toggle().disabled).toBe(true);
    });

    it('autoPurchaseSwitchDisabled follows update:config and execute:purchases', () => {
      login(PURCHASER);
      expect(autoPurchaseSwitchDisabled(false)).toBe(false);
      login(ADMIN_NO_PURCHASER);
      expect(autoPurchaseSwitchDisabled(false)).toBe(true);
      expect(autoPurchaseSwitchDisabled(true)).toBe(false);
    });
  });
});

test('index.html ships the switch disabled until a load reports the state', () => {
  const html = fs.readFileSync(path.join(__dirname, '..', 'index.html'), 'utf8');
  const doc = new DOMParser().parseFromString(html, 'text/html');
  expect(doc.getElementById('setting-auto-purchase-enabled')?.hasAttribute('disabled')).toBe(true);
});

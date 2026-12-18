import * as api from '../api';
import { friendlyError } from '../api/errors';
import { confirmDialog } from '../confirmDialog';
import { canAccess } from '../permissions';
import { showToast } from '../toast';

const TOGGLE_ID = 'setting-auto-purchase-enabled';
const NOTE_ID = 'setting-auto-purchase-note';
const ERROR_ID = 'setting-auto-purchase-error';

const ARM_NOTE = 'Turning it on needs the execute:purchases permission and access to all accounts.';
const RELOAD_MESSAGE = 'Could not confirm the change, and the current state could not be read: Global Auto-Purchase may be on or off. Reload this page before changing it again.';

let inFlight = false;
// Set when the server's state could not be re-read; the box then stays disabled.
let stateUnknown = false;
// Counts started writes so a settings load that began before one cannot overwrite its result.
let writes = 0;

export function autoPurchaseWriteCount(): number {
  return writes;
}

/** UX-only mirror of the backend gate: arming (off to on) needs execute:purchases. */
export function autoPurchaseSwitchDisabled(checked: boolean): boolean {
  return !canAccess('update', 'config') || (!checked && !canAccess('execute', 'purchases'));
}

function el<T extends HTMLElement>(id: string): T | null {
  return document.getElementById(id) as T | null;
}

function setText(id: string, text: string): void {
  const node = el(id);
  if (!node) return;
  node.textContent = text;
  node.classList.toggle('hidden', text === '');
}

function applyGate(): void {
  const toggle = el<HTMLInputElement>(TOGGLE_ID);
  if (!toggle) return;
  const blocked = !toggle.checked && canAccess('update', 'config') && !canAccess('execute', 'purchases');
  toggle.disabled = inFlight || stateUnknown || autoPurchaseSwitchDisabled(toggle.checked);
  setText(NOTE_ID, blocked ? ARM_NOTE : '');
}

// A 4xx means the server refused the write, so nothing changed.
function isRefusal(err: unknown): boolean {
  const status = (err as { status?: unknown }).status;
  return typeof status === 'number' && status >= 400 && status < 500;
}

// Any other failure may have committed: show what the server reports, never a guess.
async function recover(toggle: HTMLInputElement, previous: boolean, err: unknown): Promise<void> {
  if (isRefusal(err)) {
    toggle.checked = previous;
    setText(ERROR_ID, friendlyError(err));
    return;
  }
  try {
    const cfg = await api.getConfig();
    const on = cfg.global?.auto_purchase_enabled === true;
    toggle.checked = on;
    setText(ERROR_ID, `Could not confirm the change. Global Auto-Purchase is now ${on ? 'on' : 'off'}.`);
  } catch {
    stateUnknown = true;
    toggle.indeterminate = true;
    setText(ERROR_ID, RELOAD_MESSAGE);
  }
}

async function onChange(toggle: HTMLInputElement): Promise<void> {
  if (inFlight) {
    toggle.checked = !toggle.checked;
    return;
  }
  const next = toggle.checked;
  const hadFocus = document.activeElement === toggle;
  inFlight = true;
  writes += 1;
  setText(ERROR_ID, '');
  applyGate();
  try {
    if (next) {
      const confirmed = await confirmDialog({
        title: 'Turn on Global Auto-Purchase?',
        body: "Every enabled ladder with Auto-Purchase ticked will buy its steps on their dates without per-step approval, up to each ladder's limit.",
        confirmLabel: 'Turn on Global Auto-Purchase',
        destructive: true,
        initialFocus: 'cancel',
      });
      if (!confirmed) {
        toggle.checked = !next;
        return;
      }
    }
    await api.updateConfig({ auto_purchase_enabled: next });
    showToast({ message: `Global Auto-Purchase turned ${next ? 'on' : 'off'}.`, kind: 'success' });
  } catch (err) {
    await recover(toggle, !next, err);
  } finally {
    inFlight = false;
    writes += 1;
    applyGate();
    // A disabled control drops focus, so hand it back for keyboard users.
    if (hadFocus && !toggle.disabled) toggle.focus();
  }
}

/** Populate the switch from the loaded config and gate it by permission. */
export function initAutoPurchaseSwitch(on: boolean, writesAtLoadStart?: number): void {
  const toggle = el<HTMLInputElement>(TOGGLE_ID);
  if (!toggle) return;
  if (!inFlight && (writesAtLoadStart === undefined || writesAtLoadStart === writes)) {
    stateUnknown = false;
    toggle.indeterminate = false;
    toggle.checked = on;
    setText(ERROR_ID, '');
  }
  applyGate();
  if (toggle.dataset['wired'] === 'true') return;
  toggle.dataset['wired'] = 'true';
  toggle.addEventListener('change', () => { void onChange(toggle); });
}

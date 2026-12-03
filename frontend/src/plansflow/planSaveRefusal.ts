import { showFieldError } from '../lib/field-errors';
import { CAP_REQUIRED_MESSAGE } from './planRanges';

const MANUAL_HINT = 'You can save it as a manual ladder instead: it keeps the Enabled setting and the limit, and every step waits for approval.';
export const CAP_REFUSED_MESSAGE = 'The server refused this ladder: a limit is required while Auto-Purchase is on.';

const el = (id: string): HTMLElement | null => document.getElementById(id);

export function clearSaveRefusal(): void {
  el('plan-save-refusal')?.classList.add('hidden');
  el('plan-save-manual')?.classList.add('hidden');
  el('plan-save-refusal-hint')?.classList.add('hidden');
}

/** Show the server's refusal inside the Automation card and move focus to it; offer the manual save only on create. */
export function showSaveRefusal(message: string, offerManual: boolean): void {
  const box = el('plan-save-refusal');
  const text = el('plan-save-refusal-text');
  if (!box || !text) return;
  text.textContent = `The ladder was not saved: ${message}`;
  const hint = el('plan-save-refusal-hint');
  if (hint) {
    hint.textContent = MANUAL_HINT;
    hint.classList.toggle('hidden', !offerManual);
  }
  el('plan-save-manual')?.classList.toggle('hidden', !offerManual);
  box.classList.remove('hidden');
  box.focus();
}

/** The server's auto_purchase_requires_cap 400: a field error on the limit plus the gate message. */
export function showCapRefused(): void {
  const cap = el('plan-max-step-commitment') as HTMLInputElement | null;
  const gate = el('plan-cap-gate');
  if (gate) {
    gate.textContent = CAP_REQUIRED_MESSAGE;
    gate.classList.remove('hidden');
  }
  if (!cap) return;
  showFieldError(cap, CAP_REFUSED_MESSAGE);
  cap.focus();
}

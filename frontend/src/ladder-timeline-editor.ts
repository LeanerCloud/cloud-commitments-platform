import type { ApiError } from './api/types';
import { amendLadderEvent, resolveLadderEvent, type LadderEvent, type LadderResolveRequest, type LadderRun } from './api/ladder';
import { openModal, closeModal, modalCloseButtonHtml } from './modal';
import { showToast } from './toast';
import { escapeHtml } from './utils';
import { formatLadderAmount, formatLadderDateTime, formatLadderUnits, ladderAmountUnits, ladderLabel, ladderTotal } from './ladder-timeline-filters';

export function openLadderEventEditor(event: LadderEvent, run: LadderRun, siblings: readonly LadderEvent[], onReload: () => void): void {
  const modal = document.createElement('div');
  modal.className = 'modal hidden ladder-event-editor';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-labelledby', 'ladder-event-title');
  modal.innerHTML = `<div class="modal-content"><div class="modal-header">
    <h3 id="ladder-event-title">Edit planned purchase</h3>${modalCloseButtonHtml('ladder-event-cancel-btn')}</div><form>
    <p>${escapeHtml(ladderLabel('layer_type', event.layer_type))} / ${escapeHtml(ladderLabel('term', event.term))} / ${escapeHtml(ladderLabel('payment_option', event.payment_option))}</p>
    <p>Original plan: ${escapeHtml(formatLadderDateTime(run.started_at))}.
      ${run.actions.filter(action => action.layer === event.layer_type).map(action => `${escapeHtml(action.rationale)}${action.data_sources?.length ? ` Sources: ${escapeHtml(action.data_sources.join(', '))}.` : ''}`).join(' ')}</p>
    <p>These are planning budgets. Saving updates the scheduled budget; automated execution runs separately only when the operator execution switch is on and the account is set to Auto Approve.</p>
    <div class="form-row"><label for="ladder-event-date">Scheduled date and time (UTC)</label>
      <input id="ladder-event-date" type="datetime-local" step="1" required></div>
    <div class="form-row"><label for="ladder-event-amount">Planning budget (${event.amount_basis === 'commitment' ? 'commitment $/hr' : 'on-demand-equivalent $/hr'})</label>
      <input id="ladder-event-amount" inputmode="decimal" required></div>
    <p id="ladder-event-preview" aria-live="polite"></p>
    <p>Original run ceiling: ${escapeHtml(formatLadderAmount(run.total_hourly_commit))}.
      The server also enforces the current per-run cap.</p>
    <p>Reducing a tranche can cause the next planning run to add it back.
      Change target coverage in account settings for a lasting target reduction.</p>
    <p id="ladder-event-error" role="alert"></p>
    <div class="modal-footer"><button type="button" class="btn btn-secondary" id="ladder-event-cancel-btn" data-cancel>Cancel</button>
      <button type="button" class="btn btn-secondary" data-reset>Undo draft changes</button>
      <button type="button" class="btn btn-secondary" data-reload hidden>Reload and discard draft</button>
      <button type="submit" class="btn btn-primary">Save planned purchase</button></div>
    </form></div>`;
  document.body.append(modal);
  const form = modal.querySelector<HTMLFormElement>('form')!;
  const date = modal.querySelector<HTMLInputElement>('#ladder-event-date')!;
  const amount = modal.querySelector<HTMLInputElement>('#ladder-event-amount')!;
  const preview = modal.querySelector<HTMLElement>('#ladder-event-preview')!;
  const error = modal.querySelector<HTMLElement>('#ladder-event-error')!;
  const save = modal.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  const cancel = modal.querySelector<HTMLButtonElement>('[data-cancel]')!;
  const reload = modal.querySelector<HTMLButtonElement>('[data-reload]')!;
  // The header close-X stands in for Cancel, so it is locked with it while a save is pending.
  const closeX = modal.querySelector<HTMLButtonElement>('.modal-header .modal-close');
  let pending = false;
  const initialDate = new Date(event.scheduled_date).toISOString().slice(0, 19);
  const originalTotal = ladderAmountUnits(ladderTotal(siblings));
  const restore = (): void => {
    date.value = initialDate;
    amount.value = event.amount_usd_hr;
    error.textContent = '';
    updatePreview();
  };
  const updatePreview = (): void => {
    try {
      const units = ladderAmountUnits(amount.value);
      const total = originalTotal - ladderAmountUnits(event.amount_usd_hr) + units;
      preview.textContent = `Current run total after this change: ${formatLadderAmount(formatLadderUnits(total))}.`;
      save.disabled = pending || units <= 0n || total > ladderAmountUnits(run.total_hourly_commit);
    } catch {
      preview.textContent = 'Enter a positive decimal with up to six fractional digits.';
      save.disabled = true;
    }
  };
  restore();
  const initialControlDate = date.value;
  amount.addEventListener('input', updatePreview);
  modal.querySelector('[data-reset]')!.addEventListener('click', restore);
  reload.addEventListener('click', () => { closeModal(modal); onReload(); });
  modal.querySelector('[data-cancel]')!.addEventListener('click', () => { if (!pending) closeModal(modal); });
  modal.addEventListener('keydown', e => {
    if (pending && e.key === 'Escape') {
      e.preventDefault();
      e.stopImmediatePropagation();
    }
  }, true);
  form.addEventListener('submit', async e => {
    e.preventDefault();
    if (pending || save.disabled || !form.reportValidity()) return;
    const proposedDate = date.value === initialControlDate ? event.scheduled_date : `${date.value}Z`;
    const proposed = new Date(proposedDate);
    if (!Number.isFinite(proposed.getTime()) || proposed.getTime() <= Date.now()) {
      error.textContent = 'Choose a future date and time in UTC.';
      return;
    }
    pending = true;
    form.querySelectorAll<HTMLInputElement | HTMLButtonElement>('input,button').forEach(input => { input.disabled = true; });
    cancel.disabled = false;
    if (closeX) closeX.disabled = true;
    cancel.setAttribute('aria-disabled', 'true');
    cancel.textContent = 'Save in progress';
    cancel.focus();
    error.textContent = 'Saving planned purchase...';
    try {
      await amendLadderEvent(event.id, { expected_revision: event.revision, scheduled_date: date.value === initialControlDate ? event.scheduled_date : proposed.toISOString(), amount_usd_hr: amount.value });
      closeModal(modal);
      onReload();
    } catch (err) {
      const conflict = (err as ApiError).status === 409;
      reload.hidden = !conflict;
      error.textContent = `${err instanceof Error ? err.message : 'Save failed'}. Your draft is retained.${conflict ? ' The ladder changed; reload it to edit the current values.' : ''}`;
    } finally {
      pending = false;
      form.querySelectorAll<HTMLInputElement | HTMLButtonElement>('input,button').forEach(input => { input.disabled = false; });
      cancel.removeAttribute('aria-disabled');
      if (closeX) closeX.disabled = false;
      cancel.textContent = 'Cancel';
      updatePreview();
    }
  });
  openModal(modal, { initialFocus: '#ladder-event-date', onClose: () => modal.remove() });
}

const RESOLVE_ACCOUNT_RE = /^[A-Za-z0-9_-]{1,64}$/;
const RESOLVE_REGION_RE = /^[a-z0-9-]{1,32}$/;

function hasControlChar(s: string): boolean {
  return Array.from(s).some(ch => {
    const code = ch.codePointAt(0)!;
    return code < 0x20 || code === 0x7f || code === 0xfffd;
  });
}

function buildResolvePayload(
  event: LadderEvent,
  reason: string,
  note: string,
  ack: boolean,
  accountId: string,
  region: string,
  service: string,
  checkedAtValue: string,
): LadderResolveRequest | string {
  if (reason.length < 10 || reason.length > 300) return 'Reason must be 10 to 300 characters.';
  if (note.length > 200) return 'Note must be at most 200 characters.';
  if (hasControlChar(reason) || hasControlChar(note)) return 'Reason and note must not contain control characters.';
  const payload: LadderResolveRequest = { outcome: 'failed', reason };
  if (note) payload.note = note;
  if (!ack) return payload;
  if (!RESOLVE_ACCOUNT_RE.test(accountId) || !RESOLVE_REGION_RE.test(region) || service !== event.layer_type) {
    return `Enter a valid account ID, lowercase region, and service (${event.layer_type}).`;
  }
  const checkedAt = new Date(`${checkedAtValue}Z`);
  if (!Number.isFinite(checkedAt.getTime()) || checkedAt.getTime() > Date.now()) {
    return 'Checked time (UTC) must be a valid timestamp not in the future.';
  }
  payload.acknowledge_unknown_outcome = true;
  payload.cloud_check = {
    checked_account_id: accountId,
    checked_region: region,
    checked_service: service,
    checked_at: checkedAt.toISOString(),
  };
  return payload;
}

export function openLadderTrancheResolver(event: LadderEvent, defaultAccountId: string, onReload: () => void): void {
  const modal = document.createElement('div');
  modal.className = 'modal hidden ladder-tranche-resolver';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-labelledby', 'ladder-resolve-title');
  modal.innerHTML = `<div class="modal-content"><div class="modal-header">
    <h3 id="ladder-resolve-title">Resolve fired tranche as failed</h3>${modalCloseButtonHtml('ladder-resolve-close-btn')}</div><form>
    <p>${escapeHtml(ladderLabel('layer_type', event.layer_type))} / ${escapeHtml(ladderLabel('term', event.term))} / ${escapeHtml(ladderLabel('payment_option', event.payment_option))} (${escapeHtml(formatLadderAmount(event.amount_usd_hr))}, scheduled ${escapeHtml(formatLadderDateTime(event.scheduled_date))})</p>
    <p>Resolving marks this fired tranche as failed and releases its commitment netting. Only confirm after verifying no purchase occurred.</p>
    <div class="form-row"><label for="ladder-resolve-reason">Reason (10 to 300 characters)</label>
      <textarea id="ladder-resolve-reason" rows="3" required minlength="10" maxlength="300" placeholder="Verified no purchase exists in the AWS console"></textarea></div>
    <div class="form-row"><label for="ladder-resolve-note">Note (optional, up to 200 characters)</label>
      <input id="ladder-resolve-note" type="text" maxlength="200"></div>
    <div class="form-row"><label class="form-checkbox-label"><input id="ladder-resolve-ack" type="checkbox"> Execution outcome is unknown; record cloud console check</label></div>
    <div data-cloud-check hidden>
      <div class="form-row"><label for="ladder-resolve-account">Checked AWS account ID</label>
        <input id="ladder-resolve-account" type="text" value="${escapeHtml(defaultAccountId)}"></div>
      <div class="form-row"><label for="ladder-resolve-region">Checked region</label>
        <input id="ladder-resolve-region" type="text" placeholder="us-east-1"></div>
      <div class="form-row"><label for="ladder-resolve-service">Checked service</label>
        <input id="ladder-resolve-service" type="text" value="${escapeHtml(event.layer_type)}" readonly></div>
      <div class="form-row"><label for="ladder-resolve-checked-at">Checked at (UTC)</label>
        <input id="ladder-resolve-checked-at" type="datetime-local" step="1" value="${new Date().toISOString().slice(0, 19)}"></div>
    </div>
    <p id="ladder-resolve-error" role="alert"></p>
    <div class="modal-footer"><button type="button" class="btn btn-secondary" id="ladder-resolve-close-btn" data-cancel>Cancel</button>
      <button type="submit" class="btn btn-danger">Resolve as failed</button></div>
    </form></div>`;
  document.body.append(modal);
  const form = modal.querySelector<HTMLFormElement>('form')!;
  const reason = modal.querySelector<HTMLTextAreaElement>('#ladder-resolve-reason')!;
  const note = modal.querySelector<HTMLInputElement>('#ladder-resolve-note')!;
  const ack = modal.querySelector<HTMLInputElement>('#ladder-resolve-ack')!;
  const cloudBox = modal.querySelector<HTMLElement>('[data-cloud-check]')!;
  const accountInput = modal.querySelector<HTMLInputElement>('#ladder-resolve-account')!;
  const regionInput = modal.querySelector<HTMLInputElement>('#ladder-resolve-region')!;
  const serviceInput = modal.querySelector<HTMLInputElement>('#ladder-resolve-service')!;
  const checkedAtInput = modal.querySelector<HTMLInputElement>('#ladder-resolve-checked-at')!;
  const error = modal.querySelector<HTMLElement>('#ladder-resolve-error')!;
  const cancel = modal.querySelector<HTMLButtonElement>('[data-cancel]')!;
  const submit = modal.querySelector<HTMLButtonElement>('button[type="submit"]')!;
  const closeX = modal.querySelector<HTMLButtonElement>('.modal-header .modal-close');
  let pending = false;

  ack.addEventListener('change', () => { cloudBox.hidden = !ack.checked; });
  cancel.addEventListener('click', () => { if (!pending) closeModal(modal); });
  modal.addEventListener('keydown', e => {
    if (pending && e.key === 'Escape') { e.preventDefault(); e.stopImmediatePropagation(); }
  }, true);
  form.addEventListener('submit', async e => {
    e.preventDefault();
    if (pending) return;
    const payload = buildResolvePayload(
      event, reason.value.trim(), note.value.trim(), ack.checked,
      accountInput.value.trim(), regionInput.value.trim(), serviceInput.value.trim(), checkedAtInput.value,
    );
    if (typeof payload === 'string') { error.textContent = payload; return; }
    pending = true;
    form.querySelectorAll<HTMLInputElement | HTMLTextAreaElement | HTMLButtonElement>('input,textarea,button').forEach(el => { el.disabled = true; });
    if (closeX) closeX.disabled = true;
    submit.textContent = 'Resolving...';
    error.textContent = '';
    try {
      const res = await resolveLadderEvent(event.id, payload);
      closeModal(modal);
      showToast({ message: res.replayed ? 'Tranche already resolved as failed' : 'Tranche resolved as failed', kind: 'success', timeout: 5_000 });
      onReload();
    } catch (err) {
      error.textContent = err instanceof Error ? err.message : 'Resolve failed';
    } finally {
      pending = false;
      form.querySelectorAll<HTMLInputElement | HTMLTextAreaElement | HTMLButtonElement>('input,textarea,button').forEach(el => { el.disabled = false; });
      if (closeX) closeX.disabled = false;
      submit.textContent = 'Resolve as failed';
    }
  });
  openModal(modal, { initialFocus: '#ladder-resolve-reason', onClose: () => modal.remove() });
}

/**
 * Optional Archera quote in the approval confirmation opened from History
 * (issue #799). It is added to the confirm body AFTER buildApprovalDetailsBody
 * has resolved, so the amount, the Approve button and the Cancel button never
 * wait for it. A click asks the read-only execution quote route for one
 * selected recommendation at the amount persisted on the execution. Nothing
 * here is read by the approve request, no figure goes into any request body,
 * and every failure leaves the dialog exactly as it was.
 *
 * Approvals opened from the emailed link never register their recommendations
 * (the token authorizes the approval details only, not the insurance route),
 * so they get no control.
 */

import { getInsuranceExecutionRecommendation } from './api/insurance';
import type { Recommendation } from './api/types';
import { el } from './archera-comparison';
import { insuranceEnabled, NO_QUOTE } from './archera-recommendation';
import { describeOutcome, MSG_CAVEAT, QUOTE_TIMEOUT_MS, rowIdentity, toOutcome, type Outcome, type RowIdentity } from './recsflow/archeraPurchaseQuote';
import { formatTerm } from './utils';

interface Registered { executionId: string; recs: Recommendation[]; accountLabel: (rec: Recommendation) => string }
const registered = new WeakMap<HTMLElement, Registered>();
let sectionSeq = 0;

/** Called by the History path of buildApprovalDetailsBody once the body exists; never by the email-link path. */
export function rememberApprovalRecs(body: HTMLElement, executionId: string, recs: Recommendation[], accountLabel: (rec: Recommendation) => string): void {
  registered.set(body, { executionId, recs, accountLabel });
}

interface Entry { rec: Recommendation; row: RowIdentity }

function quotable(recs: Recommendation[]): Entry[] {
  const out: Entry[] = [];
  for (const rec of recs) {
    const row = rec.selected === true ? rowIdentity(rec) : null;
    if (row) out.push({ rec, row });
  }
  return out;
}

function statusOf(err: unknown): number | undefined {
  return (err as { status?: number } | null)?.status;
}

function buildItem(executionId: string, account: string, entry: Entry, ctrls: Set<AbortController>, isDisposed: () => boolean, dropItem: (item: HTMLElement) => void): HTMLElement {
  const { rec, row } = entry;
  const item = el('div', undefined, 'approval-archera-item');
  const labelId = `approval-archera-label-${++sectionSeq}`;
  const label = el('p', `${account ? `${account}: ` : ''}${rec.resource_type} in ${rec.region}, ${formatTerm(rec.term)}, ${rec.payment}. Hourly commitment ${row.hourly}.`, 'approval-archera-label');
  label.id = labelId;
  const btn = el('button', 'Check Archera quote', 'btn-small approval-archera-btn');
  btn.type = 'button';
  btn.setAttribute('aria-describedby', labelId);
  const status = el('div', undefined, 'approval-archera-status');
  status.setAttribute('role', 'status');
  status.setAttribute('aria-live', 'polite');
  const out = el('div', undefined, 'approval-archera-result');
  item.append(label, btn, status, out);

  const show = (o: Outcome): void => {
    const view = describeOutcome(row, o, 'the amount approved');
    status.textContent = view.status;
    out.replaceChildren();
    out.append(...view.nodes);
  };
  btn.addEventListener('click', () => {
    const mineCtrl = new AbortController();
    ctrls.add(mineCtrl);
    out.replaceChildren();
    status.textContent = 'Loading Archera quote';
    btn.disabled = true;
    btn.setAttribute('aria-busy', 'true');
    const settle = (): boolean => {
      ctrls.delete(mineCtrl);
      if (isDisposed()) return false;
      btn.disabled = false;
      btn.removeAttribute('aria-busy');
      return true;
    };
    const keepFocus = (): void => {
      if (document.activeElement === btn || document.activeElement === document.body) btn.focus();
    };
    getInsuranceExecutionRecommendation(executionId, rec.id, mineCtrl.signal, QUOTE_TIMEOUT_MS).then(q => {
      if (!settle()) return;
      try { show(toOutcome(q)); } catch { show({ kind: 'failed' }); }
      keepFocus();
    }, (err: unknown) => {
      if (!settle()) return;
      const http = statusOf(err);
      if (http === 401 || http === 403) dropItem(item);
      else if (http === 404) { status.textContent = NO_QUOTE; out.replaceChildren(el('p', MSG_CAVEAT, 'archera-note')); keepFocus(); }
      else { show({ kind: 'failed' }); keepFocus(); }
    }).catch(() => undefined);
  });
  return item;
}

function buildSection(executionId: string, accountLabel: (rec: Recommendation) => string, entries: Entry[], ctrls: Set<AbortController>, isDisposed: () => boolean): HTMLElement {
  const section = el('section', undefined, 'approval-archera');
  const titleId = `approval-archera-title-${++sectionSeq}`;
  const title = el('h4', 'Archera quotes (optional)');
  title.id = titleId;
  section.setAttribute('aria-labelledby', titleId);
  section.append(title, el('p', 'Checking a quote does not change what you approve. It is quoted at the amount approved, and is not a guarantee.', 'archera-note'));
  const dropItem = (item: HTMLElement): void => {
    const active = document.activeElement;
    const dialog = section.closest('[role="dialog"]');
    const hadFocus = item.contains(active) || active === document.body;
    item.remove();
    if (!section.querySelector('.approval-archera-item')) section.remove();
    if (hadFocus) (dialog?.querySelector<HTMLElement>('.modal-confirm-actions .btn-secondary') ?? dialog?.querySelector<HTMLElement>('.modal-confirm-close'))?.focus();
  };
  for (const entry of entries) section.appendChild(buildItem(executionId, accountLabel(entry.rec), entry, ctrls, isDisposed, dropItem));
  return section;
}

/**
 * Adds the quote controls to an approval body when Archera is configured.
 * Synchronous work is a lookup only; the gate answer and the controls arrive
 * later. The returned function aborts every request still in flight and must
 * run when the dialog closes. It never throws.
 */
export function mountApprovalQuotes(body: unknown): () => void {
  const ctrls = new Set<AbortController>();
  let disposed = false;
  const dispose = (): void => {
    disposed = true;
    for (const c of ctrls) c.abort();
    ctrls.clear();
  };
  try {
    const reg = body instanceof HTMLElement ? registered.get(body) : undefined;
    const entries = reg ? quotable(reg.recs) : [];
    if (!reg || entries.length === 0) return dispose;
    void insuranceEnabled().then(on => {
      if (!on || disposed) return;
      (body as HTMLElement).appendChild(buildSection(reg.executionId, reg.accountLabel, entries, ctrls, () => disposed));
    }).catch(err => console.warn('Archera quote controls could not be added to the approval dialog:', err));
  } catch (err) {
    console.warn('Archera quote controls could not be added to the approval dialog:', err);
  }
  return dispose;
}

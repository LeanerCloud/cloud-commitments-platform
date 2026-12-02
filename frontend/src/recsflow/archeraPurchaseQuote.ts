/**
 * Optional Archera quote in the purchase modal (issue #799). A click asks the
 * existing read-only route for the CURRENT variant's recommendation id and
 * shows the figures beside the row. It never touches the purchase: nothing
 * here is read by the execute path, no request body gets a quote figure, and
 * every failure leaves the modal exactly as it was.
 */

import { getInsuranceRecommendation } from '../api/insurance';
import type { ArcheraRecommendationComparison, ArcheraRecommendationOffer } from '../api/types';
import { el } from '../archera-comparison';
import { buildQuoteView, insuranceEnabled, NO_QUOTE } from '../archera-recommendation';
import type { LocalRecommendation } from '../types';
import { recsState } from './recsState';

export const QUOTE_TIMEOUT_MS = 25_000;
export const MSG_UNAVAILABLE = 'Archera quote unavailable. Your purchase is not affected.';
export const MSG_MISMATCH = 'The Archera quote does not match this purchase. No figures are shown.';
export const MSG_CAPACITY = 'An Archera quote is available at 100% capacity only.';
export const MSG_CAVEAT = "Archera's own hypothetical figures from your Archera plan; not a bindable quote, not a guarantee, may differ from the price you pay, no currency stated.";

const SERVICE = 'savings-plans-ec2instance';
const SECONDS_PER_YEAR = 31_536_000;

interface RowIdentity { id: string; hourly: string; family: string; planType: string; payment: string; term: 1 | 3 }
type Outcome = { kind: 'quote'; q: ArcheraRecommendationComparison; current: ArcheraRecommendationOffer } | { kind: 'none' } | { kind: 'failed' };
interface Pending { id: string; ctrl: AbortController }

const stored = new Map<string, Outcome>();
const pending = new Map<number, Pending>();
const boxes = new Map<number, HTMLElement>();

function rowIdentity(rec: LocalRecommendation | undefined): RowIdentity | null {
  if (!rec || rec.provider !== 'aws' || rec.service !== SERVICE || !rec.id) return null;
  const d = (rec.details ?? {}) as Record<string, unknown>;
  const hourly = d['hourly_commitment'];
  const family = d['instance_family'];
  const planType = d['plan_type'];
  if ((typeof hourly !== 'number' && typeof hourly !== 'string') || typeof family !== 'string' || typeof planType !== 'string') return null;
  if (!family || !planType || !rec.payment || (rec.term !== 1 && rec.term !== 3)) return null;
  return { id: rec.id, hourly: String(hourly), family, planType, payment: rec.payment.replace(/-/g, '_'), term: rec.term };
}

/** Canonical [digits, exponent] of a positive decimal, so "0.10" equals 0.1 with no float math. */
function canonicalDecimal(s: string): [string, number] | null {
  const m = /^\+?(\d*)\.?(\d*)(?:[eE]([+-]?\d+))?$/.exec(s.trim());
  if (!m || (m[1] === '' && m[2] === '')) return null;
  let digits = (m[1] ?? '') + (m[2] ?? '');
  let exp = Number(m[3] ?? 0) - (m[2] ?? '').length;
  digits = digits.replace(/^0+/, '');
  if (digits === '') return null;
  const trimmed = digits.replace(/0+$/, '');
  exp += digits.length - trimmed.length;
  return [trimmed, exp];
}

function sameDecimal(a: string, b: string): boolean {
  const x = canonicalDecimal(a);
  const y = canonicalDecimal(b);
  return x !== null && y !== null && x[0] === y[0] && x[1] === y[1];
}

/** Duration encodes the term; Archera's contract_term is its insured exit term, so it is not compared. */
function matches(row: RowIdentity, o: ArcheraRecommendationOffer): boolean {
  return o.hourly_selected_commitment !== null && sameDecimal(o.hourly_selected_commitment, row.hourly)
    && o.native_duration_seconds === String(row.term * SECONDS_PER_YEAR)
    && o.native_plan_type === row.planType
    && o.native_instance_family === row.family
    && o.payment_option === row.payment;
}

function liveIdentity(idx: number): RowIdentity | null {
  return rowIdentity(recsState.currentPurchaseRecommendations[idx]);
}

function paint(idx: number): void {
  const box = boxes.get(idx);
  const btn = box?.querySelector('button');
  const status = box?.querySelector<HTMLElement>('.purchase-archera-status');
  const out = box?.querySelector<HTMLElement>('.purchase-archera-result');
  if (!box || !box.isConnected || !btn || !status || !out) return;
  const row = liveIdentity(idx);
  out.replaceChildren();
  btn.disabled = pending.has(idx) || !recsState.checkedPurchaseIndices.has(idx);
  if (pending.has(idx)) btn.setAttribute('aria-busy', 'true'); else btn.removeAttribute('aria-busy');
  const o = pending.has(idx) || !row ? undefined : stored.get(row.id);
  if (pending.has(idx)) { status.textContent = 'Loading Archera quote'; return; }
  if (!o) { status.textContent = ''; return; }
  if (o.kind === 'none') {
    status.textContent = NO_QUOTE;
    out.appendChild(el('p', MSG_CAVEAT, 'archera-note'));
  } else if (o.kind === 'failed') {
    status.textContent = MSG_UNAVAILABLE;
    out.appendChild(el('p', MSG_CAVEAT, 'archera-note'));
  } else if (!row || !matches(row, o.current)) {
    status.textContent = MSG_MISMATCH;
  } else {
    status.textContent = `Archera quote loaded. Quoted hourly commitment ${o.current.hourly_selected_commitment ?? ''}, this purchase ${row.hourly}.`;
    out.append(el('p', MSG_CAVEAT, 'archera-note'), buildQuoteView(o.q, o.current));
  }
}

function request(idx: number): void {
  const row = liveIdentity(idx);
  if (!row) return;
  pending.get(idx)?.ctrl.abort();
  const entry: Pending = { id: row.id, ctrl: new AbortController() };
  pending.set(idx, entry);
  paint(idx);
  const isCurrent = (): boolean => pending.get(idx) === entry;
  void getInsuranceRecommendation(row.id, entry.ctrl.signal, QUOTE_TIMEOUT_MS)
    .then((q): Outcome => {
      if (q?.status === 'unavailable') return { kind: 'none' };
      if (q?.status === 'resource_associated' && q.current) return { kind: 'quote', q, current: q.current };
      return { kind: 'failed' };
    }, (): Outcome => ({ kind: 'failed' }))
    .then(outcome => {
      if (!isCurrent()) return;
      stored.set(entry.id, outcome);
      pending.delete(idx);
      paint(idx);
      const btn = boxes.get(idx)?.querySelector('button');
      if (btn && (document.activeElement === btn || document.activeElement === document.body)) btn.focus();
    });
}

/** Adds the control to a freshly built modal row; rows are rebuilt on every Term/Payment swap. */
export function mountPurchaseQuote(host: HTMLElement, idx: number): void {
  pending.get(idx)?.ctrl.abort();
  pending.delete(idx);
  boxes.delete(idx);
  if (!rowIdentity(recsState.currentPurchaseRecommendations[idx])) return;
  const box = el('div', undefined, 'purchase-archera');
  boxes.set(idx, box);
  void insuranceEnabled().then(on => {
    if (!on || boxes.get(idx) !== box) return;
    if (recsState.currentPurchaseCapacityPercent !== 100) {
      box.appendChild(el('p', MSG_CAPACITY, 'archera-note'));
    } else {
      const btn = el('button', 'Check Archera quote', 'btn-small purchase-archera-btn');
      btn.type = 'button';
      btn.addEventListener('click', () => request(idx));
      const status = el('div', undefined, 'purchase-archera-status');
      status.setAttribute('role', 'status');
      status.setAttribute('aria-live', 'polite');
      box.append(btn, status, el('div', undefined, 'purchase-archera-result'));
    }
    host.appendChild(box);
    paint(idx);
  });
}

/** Repaints a row, e.g. after it is ticked again. */
export function paintPurchaseQuote(idx: number): void {
  paint(idx);
}

/** Unticking a row drops its in-flight request and stored result. */
export function clearPurchaseQuote(idx: number): void {
  const row = liveIdentity(idx);
  pending.get(idx)?.ctrl.abort();
  pending.delete(idx);
  if (row) stored.delete(row.id);
  paint(idx);
}

export function resetPurchaseQuotes(): void {
  for (const p of pending.values()) p.ctrl.abort();
  pending.clear();
  stored.clear();
  boxes.clear();
}

/** Header select-all sets checkboxes without change events: clear unticked rows, repaint ticked ones. */
export function syncPurchaseQuotes(): void {
  for (const idx of [...boxes.keys()]) {
    if (recsState.checkedPurchaseIndices.has(idx)) paint(idx); else clearPurchaseQuote(idx);
  }
}

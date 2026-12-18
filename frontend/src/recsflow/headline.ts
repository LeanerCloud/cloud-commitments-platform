import type { LocalRecommendation } from '../types';
import type { NetSavingsReason } from '../api/types-dashboard-recs';
import { groupRecsByCell } from './groups';
import { pageLevelRange, formatSavingsRange } from './ranges';

/**
 * H5: the two headline "Potential Monthly Savings" tiles show savings net of
 * the usage an EC2 reservation already covers. The backend derives
 * net_savings per rec (never stored; `savings` stays gross); this mapper is
 * the ONLY place the frontend substitutes it, and only for the headline sums.
 * Ranges, payback, the selection box, approvals and CSV keep reading gross
 * `savings`.
 *
 * The estimate is unverified against live Cost Explorer.
 */
export const NET_LABEL_SUFFIX = ' (net of RI overlap)';
export const GROSS_REASON_LABEL_SUFFIX = ' (not netted for RI overlap)';
export const NET_ESTIMATE_NOTE = 'Estimate; unverified against live Cost Explorer.';

const REASON_NOTE: Readonly<Record<NetSavingsReason, string>> = {
  filtered_scope: 'Not netted for RI overlap because a service, region or minimum-savings filter is applied; clear those filters to see the net figure.',
  zero_covered: 'Not netted for RI overlap: the recommendation reports no covered on-demand usage.',
  no_covered_figure: 'Not netted for RI overlap: these recommendations were collected before the covered-usage figure existed; they are netted after the next collection.',
};
// filtered_scope wins: it is the only reason the user can act on from the page.
const REASON_ORDER: readonly NetSavingsReason[] = ['filtered_scope', 'zero_covered', 'no_covered_figure'];

function hasNet(rec: LocalRecommendation): boolean {
  return typeof rec.net_savings === 'number' && Number.isFinite(rec.net_savings);
}

/** First reason (by REASON_ORDER) carried by any rec, or null. */
export function netSavingsReason(recs: readonly LocalRecommendation[]): NetSavingsReason | null {
  const seen = new Set(recs.map((r) => r.net_savings_reason).filter((r): r is NetSavingsReason => !!r));
  return REASON_ORDER.find((r) => seen.has(r)) ?? null;
}

/**
 * Recs for a headline sum: `savings` replaced by `net_savings` where present.
 * All-or-none: when any rec carries a net_savings_reason the gross recs are
 * returned unchanged, so the tile never mixes net and gross cells.
 */
export function headlineRecs(recs: readonly LocalRecommendation[]): readonly LocalRecommendation[] {
  if (netSavingsReason(recs) !== null) return recs;
  return recs.map((r) => (hasNet(r) ? { ...r, savings: r.net_savings as number } : r));
}

export interface HeadlineSavings {
  /** Recs to feed pageLevelRange / the by-service stats for the headline. */
  recs: readonly LocalRecommendation[];
  /** Appended to the tile title; '' when nothing was netted and no reason applies. */
  labelSuffix: string;
  /** Tooltip addition; '' when there is nothing to explain. */
  note: string;
}

export function headlineSavings(recs: readonly LocalRecommendation[]): HeadlineSavings {
  const reason = netSavingsReason(recs);
  if (reason !== null) return { recs, labelSuffix: GROSS_REASON_LABEL_SUFFIX, note: REASON_NOTE[reason] };
  if (!recs.some(hasNet)) return { recs, labelSuffix: '', note: '' };
  const gross = pageLevelRange(groupRecsByCell(recs));
  return {
    recs: headlineRecs(recs),
    labelSuffix: NET_LABEL_SUFFIX,
    note: `Net of savings already covered by existing EC2 reservations. Gross: ${formatSavingsRange(gross.savingsMin, gross.savingsMax)}. ${NET_ESTIMATE_NOTE}`,
  };
}

/**
 * Drops the two derived fields before a rec goes back to the server in a
 * request body: they are computed per list response and must never be sent
 * as if they were stored data.
 */
export function withoutNetSavings<T extends { net_savings?: unknown; net_savings_reason?: unknown }>(
  rec: T,
): Omit<T, 'net_savings' | 'net_savings_reason'> {
  const { net_savings: _net, net_savings_reason: _reason, ...rest } = rec;
  return rest;
}

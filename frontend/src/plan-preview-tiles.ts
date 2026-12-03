import type { PlanPreviewResponse } from './api/types-plans-history';
import { buildKpiTile } from './lib/kpi-tile';
import { formatCurrency, formatDate } from './utils';
import { currencySymbol, planPreviewMoneyAvailable } from './plan-preview-chart';

export const BREAK_EVEN_NONE = 'Not within the term';
const BREAK_EVEN_RULE = 'Cash basis. With no upfront cost it is the first purchase date when the covered on-demand cost exceeds the recurring cost; otherwise it is the first month from which cumulative net cash stays at or above zero.';

export interface PlanPreviewTile { kpi: string; label: string; value: string; title: string }

const monthYear = (date: string): string => new Date(`${date}T00:00:00Z`)
  .toLocaleDateString('en-US', { month: 'short', year: 'numeric', timeZone: 'UTC' });

/** Empty when money is unavailable: these figures are money-derived, so the panel shows none. */
export function planPreviewTiles(r: PlanPreviewResponse): PlanPreviewTile[] {
  if (!planPreviewMoneyAvailable(r)) return [];
  const last = r.steps[r.steps.length - 1]!;
  const rate = last.on_demand_monthly! > 0 ? last.monthly_savings! / last.on_demand_monthly! * 100 : null;
  // A step that buys nothing (target met, stalled) is not a purchase.
  const buying = r.steps.filter(s => !s.no_purchase_reason);
  const purchases = buying.length > 0 ? buying : r.steps;
  const first = purchases[0]!;
  const lastPurchase = purchases[purchases.length - 1]!;
  const upfront = last.upfront ?? 0;
  return [
    { kpi: 'steps', label: 'Steps', value: String(purchases.length), title: 'Purchases in the ramp.' },
    { kpi: 'first-purchase', label: 'First purchase', value: formatDate(first.date), title: 'UTC. Estimated from the notice period and the ramp interval.' },
    { kpi: 'last-purchase', label: 'Last purchase', value: formatDate(lastPurchase.date), title: 'UTC. Assumes each step completes on its date.' },
    { kpi: 'effective-rate', label: 'Effective savings rate', value: rate === null ? '-' : `${rate.toFixed(1)}%`, title: 'Savings as a % of the covered on-demand cost, after the last step.' },
    ...(upfront > 0 ? [{ kpi: 'upfront', label: 'Upfront', value: formatCurrency(upfront, currencySymbol(r.currency), 0), title: 'One-time upfront payments across all steps.' }] : []),
    { kpi: 'break-even', label: 'Projected break-even', value: r.break_even_date ? monthYear(r.break_even_date) : BREAK_EVEN_NONE, title: BREAK_EVEN_RULE },
    { kpi: 'first-expiry', label: 'First expiry', value: r.first_expiry ? formatDate(r.first_expiry) : '-', title: 'The earliest date a purchased commitment ends, assuming each runs its full term.' },
  ];
}

/** Replaces the host's content with the tiles; text only, never markup. */
export function renderPlanPreviewTiles(host: HTMLElement, r: PlanPreviewResponse): void {
  host.textContent = '';
  host.classList.add('plan-preview-tiles');
  for (const t of planPreviewTiles(r)) {
    const tile = buildKpiTile({ kpi: t.kpi, title: t.label, value: t.value });
    tile.title = t.title;
    host.appendChild(tile);
  }
}

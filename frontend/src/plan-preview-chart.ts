import { Chart, registerables, type ChartConfiguration, type ChartDataset } from 'chart.js';
import type { PlanPreviewResponse, PlanPreviewStep } from './api/types-plans-history';
import { formatCurrency, formatDate } from './utils';
import { HOURS_PER_MONTH } from './lib/hours-per-month';
import { upsertChart } from './modules/chart-utils';
import { mountChartLegend, readHidden, type ChartLegendHandle } from './lib/chart-legend';
import { renderChartTable, setChartSummary } from './lib/chart-a11y';
import { applyChartDefaults, chartColor, onThemeChange, surfaceColor } from './lib/chart-theme';

Chart.register(...registerables);

export const PLAN_PREVIEW_LEGEND_KEY = 'cudly.legend.plan-preview';
export const PLAN_PREVIEW_TABLE_ID = 'plan-preview-chart-table';
export const SERIES_ACHIEVED = 'Coverage after step';
export const SERIES_RAMP = 'Planned ramp';
export const SERIES_SAVINGS = 'Monthly savings';
export const SERIES_ON_DEMAND = 'Recommended usage still on-demand';

export interface PlanPreviewChartHandle { destroy(): void; readonly moneyAvailable: boolean }

const DAY_MS = 86_400_000;
const SERIES_LABELS = [SERIES_ACHIEVED, SERIES_RAMP, SERIES_SAVINGS, SERIES_ON_DEMAND];
const stamp = (date: string): number => Date.parse(`${date}T00:00:00Z`);
const tick = (ms: number): string => formatDate(new Date(ms).toISOString().slice(0, 10));
// Axis ticks drop the year when every step falls in one year, so they do not collide on narrow screens.
const shortTick = (ms: number, sameYear: boolean): string => (sameYear
  ? new Date(ms).toLocaleDateString('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' }) : tick(ms));
const pct = (v: number): string => `${Number.isInteger(v) ? v : v.toFixed(1)}%`;

export function currencySymbol(code: string): string {
  try {
    const parts = new Intl.NumberFormat('en-US', { style: 'currency', currency: code, currencyDisplay: 'narrowSymbol' }).formatToParts(0);
    return parts.find(p => p.type === 'currency')?.value ?? code;
  } catch {
    // Malformed code from the server: show it verbatim.
    return `${code} `;
  }
}

/** Money series need an ok status and every money field present; otherwise nothing is plotted for them. */
export function planPreviewMoneyAvailable(r: PlanPreviewResponse): boolean {
  return r.amount_status === 'ok' && r.baseline_on_demand_monthly !== null && r.steps.length > 0
    && r.steps.every(s => s.achieved_percent !== null && s.monthly_savings !== null && s.on_demand_monthly !== null);
}

/** The steps that buy something; the server flags every other step with a no_purchase_reason. */
export function planPreviewBuyingSteps(r: PlanPreviewResponse): PlanPreviewStep[] {
  return r.steps.filter(s => !s.no_purchase_reason);
}

const REASON_TEXT = {
  target_met: () => 'No purchase: the scheduler finds nothing new to buy at this step.',
  grace_deadline: (s: PlanPreviewStep) => `May stall: the Savings Plans hold lasts until ${formatDate(s.hidden_until)}, about when the scheduler stops retrying this step.`,
  stalled_after_failure: () => 'No purchase: an earlier step may stall, so this one may not run.',
} as const;

export function planPreviewStepNotes(s: PlanPreviewStep): string[] {
  const notes: string[] = [];
  if (s.no_purchase_reason) notes.push(REASON_TEXT[s.no_purchase_reason](s));
  if (s.delayed) notes.push(`Held until ${formatDate(s.hidden_until)} by the Savings Plans grace period; buys on ${formatDate(s.date)}.`);
  if (s.held_sp_skipped) notes.push(`Savings Plans part held until ${formatDate(s.hidden_until)}, skipped this step.`);
  return notes;
}

/** Null when money is unavailable: the panel shows its own fallback (the SVG staircase) instead. */
export function planPreviewChartConfig(r: PlanPreviewResponse, targetCoverage: number): ChartConfiguration<'line'> | null {
  if (!planPreviewMoneyAvailable(r)) return null;
  const symbol = currencySymbol(r.currency);
  const money$ = (v: number, digits?: number): string => formatCurrency(v, symbol, digits);
  const hollowFill = surfaceColor();
  const first = stamp(r.steps[0]!.date);
  const last = stamp(r.steps[r.steps.length - 1]!.date);
  const end = last + Math.max((last - first) * 0.1, 7 * DAY_MS);
  const n = r.steps.length;
  const sameYear = new Date(first).getUTCFullYear() === new Date(last).getUTCFullYear();
  // One extra invisible point at the axis end keeps the last value drawn as a run, not a lone dot.
  const series = (label: string, color: string, axis: 'y' | 'y1', style: 'circle' | 'rect' | 'rectRot', values: number[], extra: Partial<ChartDataset<'line'>> = {}): ChartDataset<'line'> => ({
    label, stepped: 'before', yAxisID: axis, borderColor: color, backgroundColor: color, borderWidth: 2, pointBorderWidth: 2,
    pointRadius: [...r.steps.map(() => 5), 0],
    pointHoverRadius: [...r.steps.map(() => 6), 0],
    pointStyle: [...r.steps.map(s => (s.delayed ? 'triangle' as const : style)), style],
    pointBackgroundColor: [...r.steps.map(s => (s.no_purchase_reason ? hollowFill : color)), color],
    data: [...r.steps.map((s, i) => ({ x: stamp(s.date), y: values[i]! })), { x: end, y: values[n - 1]! }],
    ...extra,
  });
  const hidden = readHidden(PLAN_PREVIEW_LEGEND_KEY, SERIES_LABELS);
  const datasets: ChartDataset<'line'>[] = [
    series(SERIES_ACHIEVED, chartColor('--cudly-chart-1'), 'y1', 'circle', r.steps.map(s => s.achieved_percent!)),
    // order -1 draws the dashes over the solid line, so a ramp equal to achieved coverage stays visible.
    series(SERIES_RAMP, chartColor('--cudly-chart-8'), 'y1', 'circle', r.steps.map(s => s.cum_percent * targetCoverage / 100),
      { borderDash: [6, 4], pointRadius: 0, order: -1 }),
    series(SERIES_SAVINGS, chartColor('--cudly-chart-2'), 'y', 'rect', r.steps.map(s => s.monthly_savings!)),
    series(SERIES_ON_DEMAND, chartColor('--cudly-chart-7'), 'y', 'rectRot', r.steps.map(s => r.baseline_on_demand_monthly! - s.on_demand_monthly!)),
  ];
  for (const ds of datasets) ds.hidden = hidden.has(ds.label!);

  const reduceMotion = typeof window.matchMedia === 'function' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
  return {
    type: 'line',
    data: { datasets },
    options: {
      responsive: true, maintainAspectRatio: false, layout: { padding: { left: 14 } }, interaction: { mode: 'index', intersect: false },
      ...(reduceMotion ? { animation: false as const } : {}),
      scales: {
        x: { type: 'linear', min: first - (end - first) * 0.03, max: end, title: { display: true, text: 'Step date' },
          afterBuildTicks: axis => { axis.ticks = r.steps.map(s => ({ value: stamp(s.date) })); },
          ticks: { minRotation: 45, maxRotation: 45, autoSkip: true, callback: v => shortTick(Number(v), sameYear) } },
        y: { position: 'left', beginAtZero: true, title: { display: true, text: `Per month (${r.currency})` }, ticks: { callback: v => money$(Number(v)) } },
        y1: { position: 'right', min: 0, suggestedMax: 100, title: { display: true, text: 'Coverage of recommended usage' },
          grid: { drawOnChartArea: false }, ticks: { callback: v => `${v}%` } },
      },
      plugins: {
        legend: { display: false },
        tooltip: { filter: item => item.dataIndex < n, callbacks: {
          title: items => (items[0] ? `Step ${r.steps[items[0].dataIndex]!.step}: ${tick(items[0].parsed.x as number)}` : ''),
          label: c => `${c.dataset.label}: ${c.dataset.yAxisID === 'y1' ? pct(c.parsed.y as number) : money$(c.parsed.y as number, 2)}`,
          afterBody: items => (items[0] ? planPreviewStepNotes(r.steps[items[0].dataIndex]!) : []),
        } },
      },
    },
  };
}

export const PLAN_PREVIEW_CASH_CAPTION = 'Recurring, upfront and break-even are cash basis and ignore the amortize-upfront setting by design.';
export const PLAN_PREVIEW_TABLE_NOTE = `${PLAN_PREVIEW_CASH_CAPTION} Commitment/mo covers all commitments, upfront amortized.`;
export const PLAN_PREVIEW_TABLE_KEY = 'cudly.legend.plan-preview-table';
export const RATE_COLUMN_ID = 'committed-rate';
export const rateColumnLabel = (symbol: string): string => `Committed ${symbol}/h (all commitments, upfront amortized)`;

function readRateOn(): boolean {
  // The key stores the optional columns switched ON: the $/h column is off until then.
  return readHidden(PLAN_PREVIEW_TABLE_KEY, [RATE_COLUMN_ID]).has(RATE_COLUMN_ID);
}

function writeRateOn(on: boolean): void {
  try {
    localStorage.setItem(PLAN_PREVIEW_TABLE_KEY, JSON.stringify(on ? [RATE_COLUMN_ID] : []));
  } catch {
    // Non-fatal: the in-memory state still applies for this page view.
  }
}

function renderRateChip(canvas: HTMLCanvasElement, details: HTMLElement, label: string, on: boolean): void {
  let btn = details.querySelector<HTMLButtonElement>('.plan-preview-table-chip');
  if (!btn) {
    const row = document.createElement('div');
    row.className = 'chart-legend plan-preview-table-chips';
    row.setAttribute('role', 'group');
    row.setAttribute('aria-label', 'Table columns');
    btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'chart-legend-chip plan-preview-table-chip';
    btn.addEventListener('click', () => {
      const st = bound.get(canvas);
      if (!st) return;
      st.rate = !st.rate;
      writeRateOn(st.rate);
      st.redraw?.();
    });
    row.appendChild(btn);
    details.querySelector('summary')?.insertAdjacentElement('afterend', row);
  }
  btn.textContent = label;
  btn.setAttribute('aria-pressed', String(on));
}

function renderPreviewTable(canvas: HTMLCanvasElement, r: PlanPreviewResponse, targetCoverage: number, view: Pick<Bound, 'hidden' | 'rate'>): void {
  const symbol = currencySymbol(r.currency);
  const $ = (v: number | null): string => formatCurrency(v, symbol, 2);
  const series: Array<[string, (s: PlanPreviewStep) => string]> = [
    [SERIES_ACHIEVED, s => pct(s.achieved_percent!)],
    [SERIES_RAMP, s => pct(s.cum_percent * targetCoverage / 100)],
    [SERIES_SAVINGS, s => $(s.monthly_savings)],
    [SERIES_ON_DEMAND, s => $(r.baseline_on_demand_monthly! - s.on_demand_monthly!)],
  ];
  const cols: Array<[string, (s: PlanPreviewStep) => string]> = series.filter(c => !view.hidden.has(c[0]));
  cols.push(
    ['Commitment/mo', s => $(s.commitment_monthly)],
    ['Recurring/mo', s => $(s.recurring_monthly)],
    ['Upfront to date', s => $(s.upfront)],
  );
  const rateLabel = rateColumnLabel(symbol);
  if (view.rate) cols.push([rateLabel, s => (s.commitment_monthly === null ? $(null) : $(s.commitment_monthly / HOURS_PER_MONTH))]);
  cols.push(['Expires', s => (s.first_expiry ? formatDate(s.first_expiry) : $(null))]);
  // The table goes after the chart's sizing box, never inside a box Chart.js measures.
  renderChartTable(canvas.parentElement ?? canvas, PLAN_PREVIEW_TABLE_ID, {
    caption: 'Ladder preview by step',
    columns: ['Date', ...cols.map(c => c[0]), 'Note'],
    rows: r.steps.map(s => [formatDate(s.date), ...cols.map(c => c[1](s)), planPreviewStepNotes(s).join(' ')]),
  });
  const details = document.getElementById(PLAN_PREVIEW_TABLE_ID);
  if (!details) return;
  details.querySelector('.chart-table-note')?.remove();
  const note = document.createElement('p');
  note.className = 'chart-table-note';
  note.textContent = PLAN_PREVIEW_TABLE_NOTE;
  details.appendChild(note);
  renderRateChip(canvas, details, rateLabel, view.rate);
}

function textAlternative(canvas: HTMLCanvasElement, r: PlanPreviewResponse, targetCoverage: number, view: Pick<Bound, 'hidden' | 'rate'>): void {
  const first = r.steps[0]!;
  const last = r.steps[r.steps.length - 1]!;
  const symbol = currencySymbol(r.currency);
  setChartSummary(canvas, `Ladder preview, ${r.steps.length} step${r.steps.length === 1 ? '' : 's'} from ${formatDate(first.date)} to ${formatDate(last.date)}. `
    + `Savings reach ${formatCurrency(last.monthly_savings, symbol)} per month at ${pct(last.achieved_percent!)} coverage. The table below lists every step.`);
  renderPreviewTable(canvas, r, targetCoverage, view);
}

interface Bound { hidden: ReadonlySet<string>; rate: boolean; redraw: (() => void) | null; chart: Chart | null; legend: ChartLegendHandle | null; stopTheme: (() => void) | null; owner: PlanPreviewChartHandle | null }
const bound = new WeakMap<HTMLCanvasElement, Bound>();

function teardown(canvas: HTMLCanvasElement, state: Bound): void {
  state.stopTheme?.();
  state.legend?.destroy();
  state.chart?.destroy();
  document.getElementById(PLAN_PREVIEW_TABLE_ID)?.remove();
  bound.delete(canvas);
  // A stale handle holding this state must find nothing left to release.
  Object.assign(state, { hidden: new Set(), rate: false, redraw: null, chart: null, legend: null, stopTheme: null, owner: null });
}

/**
 * Draws the plan-preview chart on `canvas` and its legend chips in `legendHost`. Calling it again for the
 * same canvas updates in place (hidden series persist).
 *
 * `targetCoverage` is the plan form's target_coverage percent: the response does not carry it, and the
 * nominal ramp is cum_percent * targetCoverage / 100, so a caller that omits it draws the ramp too high.
 *
 * When money is unavailable (any status but ok, or a null money field) no chart is drawn: any previous chart
 * is destroyed, the legend host is emptied and `moneyAvailable` is false so the panel can show its fallback.
 */
export function renderPlanPreviewChart(canvas: HTMLCanvasElement, legendHost: HTMLElement, response: PlanPreviewResponse, targetCoverage = 100): PlanPreviewChartHandle {
  const prior = bound.get(canvas);
  if (prior) prior.stopTheme?.();
  const state: Bound = prior ?? { hidden: new Set(), rate: false, redraw: null, chart: null, legend: null, stopTheme: null, owner: null };
  const money = planPreviewMoneyAvailable(response);
  const handle: PlanPreviewChartHandle = {
    moneyAvailable: money,
    destroy(): void {
      if (state.owner === handle) teardown(canvas, state);
    },
  };
  state.owner = handle;
  if (!money) {
    teardown(canvas, state);
    legendHost.textContent = '';
    return handle;
  }
  bound.set(canvas, state);
  const paint = (): void => {
    applyChartDefaults(Chart.defaults);
    state.chart = upsertChart(state.chart, canvas, planPreviewChartConfig(response, targetCoverage)! as ChartConfiguration);
    if (state.legend) state.legend.refresh(state.chart);
    else {
      // Seeded from storage once; after that the in-memory state wins so blocked storage still works.
      state.hidden = readHidden(PLAN_PREVIEW_LEGEND_KEY, SERIES_LABELS);
      state.rate = readRateOn();
      state.legend = mountChartLegend(legendHost, state.chart, {
        label: 'Ladder preview series', storageKey: PLAN_PREVIEW_LEGEND_KEY, onToggle: h => { state.hidden = h; state.redraw?.(); },
      });
    }
    state.redraw = () => renderPreviewTable(canvas, response, targetCoverage, state);
    textAlternative(canvas, response, targetCoverage, state);
  };
  paint();
  state.stopTheme = onThemeChange(paint);
  return handle;
}

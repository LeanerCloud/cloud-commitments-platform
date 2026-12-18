import { Chart } from 'chart.js';
import type { PlanPreviewResponse, PlanPreviewStep } from '../api/types-plans-history';
import {
  RATE_COLUMN_ID, rateColumnLabel, PLAN_PREVIEW_LEGEND_KEY, PLAN_PREVIEW_TABLE_ID, PLAN_PREVIEW_TABLE_KEY, SERIES_ACHIEVED, SERIES_ON_DEMAND, SERIES_RAMP, SERIES_SAVINGS,
  planPreviewChartConfig, planPreviewStepNotes, renderPlanPreviewChart,
} from '../plan-preview-chart';
import * as chartUtils from '../modules/chart-utils';
import { okResponse } from './mocks/planPreviewFixture';
import { localStorageMock } from './setup';

const COL_RATE = rateColumnLabel('$');
const ALL = [SERIES_ACHIEVED, SERIES_RAMP, SERIES_SAVINGS, SERIES_ON_DEMAND];
const ok = (patch: Partial<PlanPreviewResponse> = {}): PlanPreviewResponse => ({ ...okResponse, ...patch });
const withStep = (i: number, patch: Partial<PlanPreviewStep>): PlanPreviewResponse =>
  ok({ steps: okResponse.steps.map((s, j) => (j === i ? { ...s, ...patch } : s)) });
const nulled = (s: PlanPreviewStep): PlanPreviewStep => ({ ...s, achieved_percent: null, monthly_savings: null, on_demand_monthly: null, commitment_monthly: null, upfront: null });
const nothing = (status: PlanPreviewResponse['amount_status'] = 'nothing_to_buy'): PlanPreviewResponse =>
  ok({ amount_status: status, baseline_on_demand_monthly: null, steps: okResponse.steps.map(nulled) });
const day = (d: string): number => Date.parse(`${d}T00:00:00Z`);

const store = new Map<string, string>();
let canvas: HTMLCanvasElement;
let host: HTMLElement;
const chips = (): HTMLButtonElement[] => Array.from(host.querySelectorAll('button'));
// jsdom has no 2D context, so the chart never registers itself: take the instance upsertChart returned.
let upsert: jest.SpyInstance;
const live = (): Chart => upsert.mock.results[upsert.mock.results.length - 1]!.value as Chart;
let handles: Array<{ destroy(): void }> = [];
const render = (...a: Parameters<typeof renderPlanPreviewChart>) => { const h = renderPlanPreviewChart(...a); handles.push(h); return h; };
const labels = (): string[] => live().data.datasets.map(d => d.label!);
// eslint-disable-next-line @typescript-eslint/no-explicit-any
const ds = (label: string) => live().data.datasets.find(d => d.label === label) as unknown as Record<string, any>;
const ys = (label: string): number[] => (ds(label).data as Array<{ y: number }>).map(p => p.y);
const cfg = (r: PlanPreviewResponse, t = 80) => planPreviewChartConfig(r, t)!;
const cb = (r: PlanPreviewResponse) => cfg(r).options!.plugins!.tooltip!.callbacks!;
const item = (label: string, y: number, axis: string, dataIndex = 0) => ({ dataset: { label, yAxisID: axis }, parsed: { y, x: day('2026-12-09') }, dataIndex }) as never;

beforeEach(() => {
  jest.spyOn(console, 'error').mockImplementation(() => undefined);
  jest.spyOn(Chart.prototype, 'update').mockImplementation(() => undefined);
  upsert = jest.spyOn(chartUtils, 'upsertChart');
  store.clear();
  localStorageMock.getItem.mockImplementation((k: string) => store.get(k) ?? null);
  localStorageMock.setItem.mockImplementation((k: string, v: string) => { store.set(k, v); });
  document.body.innerHTML = '<div id="legend"></div><div><canvas id="c"></canvas></div>';
  canvas = document.getElementById('c') as HTMLCanvasElement;
  host = document.getElementById('legend')!;
});
afterEach(() => { handles.forEach(h => h.destroy()); handles = []; jest.restoreAllMocks(); });

describe('ok response', () => {
  test('four series with values per step on the right axes', () => {
    expect(render(canvas, host, ok(), 80).moneyAvailable).toBe(true);
    expect(labels()).toEqual(ALL);
    // The last value repeats at the axis end so the final step draws as a run.
    expect(ys(SERIES_ACHIEVED)).toEqual([20, 40, 60, 80, 80]);
    expect(ys(SERIES_RAMP)).toEqual([20, 40, 60, 80, 80]);
    expect(ys(SERIES_SAVINGS)).toEqual([600, 1200, 1800, 2400, 2400]);
    expect(ys(SERIES_ON_DEMAND)).toEqual([8000, 6000, 4000, 2000, 2000]);
    expect(ALL.map(l => ds(l).yAxisID)).toEqual(['y1', 'y1', 'y', 'y']);
    expect(ds(SERIES_ACHIEVED).stepped).toBe('before');
  });

  test('the nominal ramp is the dashed reference, drawn over achieved, scaled by the target', () => {
    render(canvas, host, ok(), 100);
    expect(ds(SERIES_RAMP).borderDash).toEqual([6, 4]);
    expect(ds(SERIES_RAMP).order).toBeLessThan(0);
    expect(ds(SERIES_ACHIEVED).borderDash).toBeUndefined();
    expect(ys(SERIES_RAMP).slice(0, 4)).toEqual([25, 50, 75, 100]);
    expect(ys(SERIES_ACHIEVED).slice(0, 4)).toEqual([20, 40, 60, 80]);
  });

  test('x axis spans the step dates with ticks on them; a single step still has a run', () => {
    const x = cfg(ok()).options!.scales!.x as { min: number; max: number; afterBuildTicks: (a: { ticks: unknown[] }) => void };
    expect(x.min).toBeLessThan(day('2026-12-09'));
    expect(x.min).toBeGreaterThan(day('2026-12-07'));
    expect((x as unknown as { ticks: { callback: (v: number) => string } }).ticks.callback(day('2026-12-09'))).toBe('Dec 9');
    expect(x.max).toBeGreaterThan(day('2026-12-30'));
    const axis = { ticks: [] as unknown[] };
    x.afterBuildTicks(axis);
    expect(axis.ticks).toEqual(okResponse.steps.map(s => ({ value: day(s.date) })));
    const one = ok({ steps: [okResponse.steps[0]!] });
    const ox = cfg(one).options!.scales!.x as { min: number; max: number };
    expect(ox.max).toBeGreaterThan(ox.min);
    render(canvas, host, one, 80);
    expect(ds(SERIES_SAVINGS).data).toHaveLength(2);
  });

  test('axis titles and sides', () => {
    const sc = cfg(ok()).options!.scales as Record<string, { title: { text: string }; position: string }>;
    expect(sc.x!.title.text).toBe('Step date');
    expect(sc.y1!.title.text).toBe('Coverage of recommended usage');
    expect([sc.y!.position, sc.y1!.position]).toEqual(['left', 'right']);
  });

  test('no-purchase steps get hollow points and delayed steps a different marker', () => {
    const r = ok({ steps: [okResponse.steps[0]!, { ...okResponse.steps[1]!, delayed: true, hidden_until: '2026-12-12' },
      { ...okResponse.steps[2]!, no_purchase_reason: 'grace_deadline' }, { ...okResponse.steps[3]!, no_purchase_reason: 'target_met' }] });
    render(canvas, host, r);
    const d = ds(SERIES_ACHIEVED);
    expect(d.pointStyle.slice(0, 4)).toEqual(['circle', 'triangle', 'circle', 'circle']);
    expect(d.pointBackgroundColor[0]).toBe(d.borderColor);
    expect(d.pointBackgroundColor[1]).toBe(d.borderColor);
    expect(d.pointBackgroundColor[2]).not.toBe(d.borderColor);
    expect(d.pointBackgroundColor[3]).not.toBe(d.borderColor);
  });

  test('tooltip: step title, currency of the response, notes, and the axis-end point is skipped', () => {
    const r = { ...withStep(0, { delayed: true, hidden_until: '2026-12-09' }), currency: 'EUR' };
    const c = cb(r);
    expect(c.label!.call({} as never, item(SERIES_SAVINGS, 1234.5, 'y'))).toBe('Monthly savings: €1,234.50');
    expect(c.label!.call({} as never, item(SERIES_ACHIEVED, 20, 'y1'))).toBe('Coverage after step: 20%');
    expect(c.title!.call({} as never, [item('x', 0, 'y')])).toBe('Step 1: Dec 9, 2026');
    expect(c.afterBody!.call({} as never, [item('x', 0, 'y')])).toEqual(['Held until Dec 9, 2026 by the Savings Plans grace period; buys on Dec 9, 2026.']);
    const filter = cfg(r).options!.plugins!.tooltip!.filter!;
    expect(filter(item('x', 0, 'y', 3), 0, [], {} as never)).toBe(true);
    expect(filter(item('x', 0, 'y', 4), 0, [], {} as never)).toBe(false);
  });

  test('a malformed currency code falls back to the raw code', () => {
    expect(cb(ok({ currency: 'US$' })).label!.call({} as never, item(SERIES_SAVINGS, 5, 'y'))).toBe('Monthly savings: US$ 5.00');
  });

  test('step notes say may stall and give reasons in words', () => {
    const s = okResponse.steps[0]!;
    expect(planPreviewStepNotes({ ...s, no_purchase_reason: 'grace_deadline', hidden_until: '2026-12-20' })[0]).toBe('May stall: the Savings Plans hold lasts until Dec 20, 2026, about when the scheduler stops retrying this step.');
    expect(planPreviewStepNotes({ ...s, no_purchase_reason: 'target_met' })).toEqual(['No purchase: the scheduler finds nothing new to buy at this step.']);
    expect(planPreviewStepNotes({ ...s, held_sp_skipped: true, hidden_until: '2026-12-20' })).toEqual(['Savings Plans part held until Dec 20, 2026, skipped this step.']);
  });

  test('text alternative: label summary and table cells', () => {
    render(canvas, host, ok(), 80);
    expect(canvas.getAttribute('aria-label')).toMatch(/4 steps from Dec 9, 2026 to Dec 30, 2026.*\$2,400 per month at 80%/);
    const rows = (): Element[] => Array.from(document.querySelectorAll(`#${PLAN_PREVIEW_TABLE_ID} tbody tr`));
    expect(rows()).toHaveLength(4);
    expect(document.querySelector(`#${PLAN_PREVIEW_TABLE_ID} thead`)!.textContent).toContain(SERIES_ON_DEMAND);
    // date, achieved, ramp (25% of a target of 80), savings, still on-demand, commitment, recurring, upfront, expires, note
    expect(Array.from(rows()[0]!.children).map(c => c.textContent)).toEqual(
      ['Dec 9, 2026', '20%', '20%', '$600.00', '$8,000.00', '$1,400.00', '$0.00', '$16,800.00', 'Dec 9, 2027', '']);
    render(canvas, host, ok(), 100);
    expect(rows()[0]!.children[2]!.textContent).toBe('25%');
  });

  test('hidden series leave the table at render time', () => {
    store.set(PLAN_PREVIEW_LEGEND_KEY, JSON.stringify([SERIES_SAVINGS]));
    render(canvas, host, ok());
    const head = document.querySelector(`#${PLAN_PREVIEW_TABLE_ID} thead`)!.textContent!;
    expect(head).not.toContain(SERIES_SAVINGS);
    expect(head).toContain(SERIES_ON_DEMAND);
  });

  test('the table follows legend toggles live and the extra columns stay', () => {
    render(canvas, host, ok());
    const head = (): string[] => Array.from(document.querySelectorAll(`#${PLAN_PREVIEW_TABLE_ID} thead th`)).map(t => t.textContent!);
    expect(head()).toEqual(['Date', ...ALL, 'Commitment/mo', 'Recurring/mo', 'Upfront to date', 'Expires', 'Note']);
    chips()[2]!.click();
    expect(head()).not.toContain(SERIES_SAVINGS);
    expect(head()).toContain('Recurring/mo');
    chips()[2]!.click();
    expect(head()).toContain(SERIES_SAVINGS);
  });

  test('Upfront is the running total and Expires is per step', () => {
    render(canvas, host, withStep(1, { first_expiry: '2028-01-08' }));
    const cells = (i: number): string[] => Array.from(document.querySelectorAll(`#${PLAN_PREVIEW_TABLE_ID} tbody tr`)[i]!.children).map(c => c.textContent!);
    expect(cells(1).slice(-3, -1)).toEqual(['$33,600.00', 'Jan 8, 2028']);
    expect(cells(0).slice(-3, -1)).toEqual(['$16,800.00', 'Dec 9, 2027']);
  });

  test('the scroller is a focusable named region', () => {
    render(canvas, host, ok());
    const scroller = document.querySelector<HTMLElement>(`#${PLAN_PREVIEW_TABLE_ID} .chart-table-scroll`)!;
    expect(scroller.tabIndex).toBe(0);
    expect(scroller.getAttribute('role')).toBe('region');
    expect(scroller.getAttribute('aria-label')).toBe('Ladder preview by step');
  });

  test('toggling after a re-render uses the current response', () => {
    render(canvas, host, ok());
    render(canvas, host, ok({ steps: okResponse.steps.slice(0, 2) }));
    chips()[0]!.click();
    expect(document.querySelectorAll(`#${PLAN_PREVIEW_TABLE_ID} tbody tr`)).toHaveLength(2);
    expect(document.querySelector(`#${PLAN_PREVIEW_TABLE_ID} thead`)!.textContent).not.toContain(SERIES_ACHIEVED);
  });

  describe('committed $/h column', () => {
    const rate = (): HTMLButtonElement => document.querySelector<HTMLButtonElement>('.plan-preview-table-chip')!;
    const head = (): string => document.querySelector(`#${PLAN_PREVIEW_TABLE_ID} thead`)!.textContent!;
    const col = (): string[] => {
      const i = Array.from(document.querySelectorAll(`#${PLAN_PREVIEW_TABLE_ID} thead th`)).findIndex(t => t.textContent === COL_RATE);
      return Array.from(document.querySelectorAll(`#${PLAN_PREVIEW_TABLE_ID} tbody tr`)).map(r => r.children[i]!.textContent!);
    };

    test('is off by default, with its own chip and the full label', () => {
      render(canvas, host, ok());
      expect(head()).not.toContain('$/h');
      expect(rate().textContent).toBe(COL_RATE);
      expect(rate().getAttribute('aria-pressed')).toBe('false');
      expect(host.querySelectorAll('button')).toHaveLength(4);
      expect(live().data.datasets).toHaveLength(4);
    });

    test('the chip adds the column as commitment / 730 and persists', () => {
      render(canvas, host, ok());
      rate().click();
      expect(rate().getAttribute('aria-pressed')).toBe('true');
      expect(col()).toEqual(['$1.92', '$3.84', '$5.75', '$7.67']);
      expect(store.get(PLAN_PREVIEW_TABLE_KEY)).toBe(JSON.stringify([RATE_COLUMN_ID]));
      render(canvas, host, ok());
      expect(head()).toContain(COL_RATE);
      rate().click();
      expect(head()).not.toContain('$/h');
    });

    test('uses its own storage key, leaving hidden series alone', () => {
      expect(PLAN_PREVIEW_TABLE_KEY).not.toBe(PLAN_PREVIEW_LEGEND_KEY);
      store.set(PLAN_PREVIEW_LEGEND_KEY, JSON.stringify([SERIES_SAVINGS]));
      render(canvas, host, ok());
      rate().click();
      expect(store.get(PLAN_PREVIEW_LEGEND_KEY)).toBe(JSON.stringify([SERIES_SAVINGS]));
      expect(chips().map(b => b.getAttribute('aria-pressed'))).toEqual(['true', 'true', 'false', 'true']);
    });

    test('the header uses the response currency symbol', () => {
      render(canvas, host, ok({ currency: 'EUR' }));
      rate().click();
      expect(head()).toContain(rateColumnLabel('\u20ac'));
    });

    test('works with blocked storage, and legend state survives a theme repaint', async () => {
      localStorageMock.getItem.mockImplementation(() => { throw new Error('blocked'); });
      localStorageMock.setItem.mockImplementation(() => { throw new Error('blocked'); });
      render(canvas, host, ok());
      rate().click();
      expect(rate().getAttribute('aria-pressed')).toBe('true');
      expect(head()).toContain(COL_RATE);
      chips()[2]!.click();
      document.documentElement.setAttribute('data-theme', 'dark');
      await new Promise(r => setTimeout(r, 0));
      document.documentElement.removeAttribute('data-theme');
      expect(head()).not.toContain(SERIES_SAVINGS);
      expect(head()).toContain(COL_RATE);
      rate().click();
      expect(head()).not.toContain(COL_RATE);
    });

    test('a stored choice is restored on mount', () => {
      store.set(PLAN_PREVIEW_TABLE_KEY, JSON.stringify([RATE_COLUMN_ID]));
      render(canvas, host, ok());
      expect(head()).toContain(COL_RATE);
      expect(rate().getAttribute('aria-pressed')).toBe('true');
    });
  });

  test('tick labels carry the year only across years; the tail is 10% of a long span; the end point has no marker', () => {
    const cross = ok({ steps: [okResponse.steps[0]!, { ...okResponse.steps[1]!, date: '2027-12-09' }] });
    const t = (r: PlanPreviewResponse) => (cfg(r).options!.scales!.x as unknown as { ticks: { callback: (v: number) => string } }).ticks.callback(day('2026-12-09'));
    expect(t(cross)).toBe('Dec 9, 2026');
    expect(t(ok())).toBe('Dec 9');
    const x = cfg(cross).options!.scales!.x as { max: number };
    expect(x.max).toBe(day('2027-12-09') + (day('2027-12-09') - day('2026-12-09')) * 0.1);
    render(canvas, host, ok());
    const d = ds(SERIES_SAVINGS);
    expect(d.pointRadius[4]).toBe(0);
    expect(d.pointHoverRadius[4]).toBe(0);
    expect(d.pointRadius[0]).toBe(5);
  });

  test('reduced motion turns animation off', () => {
    const mm = jest.fn().mockReturnValue({ matches: true, addEventListener: jest.fn(), removeEventListener: jest.fn() });
    Object.defineProperty(window, 'matchMedia', { value: mm, configurable: true });
    expect(cfg(ok()).options!.animation).toBe(false);
    mm.mockReturnValue({ matches: false, addEventListener: jest.fn(), removeEventListener: jest.fn() });
    expect(cfg(ok()).options!.animation).toBeUndefined();
  });
});

describe('money unavailable draws no chart', () => {
  test.each(['nothing_to_buy', 'unsupported', 'no_recommendations'] as const)('%s', status => {
    const h = render(canvas, host, nothing(status), 80);
    expect(h.moneyAvailable).toBe(false);
    expect(upsert).not.toHaveBeenCalled();
    expect(host.children).toHaveLength(0);
    expect(document.getElementById(PLAN_PREVIEW_TABLE_ID)).toBeNull();
  });

  test('a non-ok status with money fields still present, or an ok status with a null money field', () => {
    expect(planPreviewChartConfig(ok({ amount_status: 'incomplete_pricing' }), 80)).toBeNull();
    expect(planPreviewChartConfig(withStep(2, { monthly_savings: null }), 80)).toBeNull();
  });

  test('ok then non-ok destroys the earlier chart and empties the legend', () => {
    render(canvas, host, ok());
    const destroy = jest.spyOn(live(), 'destroy');
    expect(render(canvas, host, nothing()).moneyAvailable).toBe(false);
    expect(destroy).toHaveBeenCalled();
    expect(host.children).toHaveLength(0);
    expect(document.getElementById(PLAN_PREVIEW_TABLE_ID)).toBeNull();
  });
});

describe('render sequences', () => {
  const seqA = (): void => { render(canvas, host, ok()); };
  test('non-ok then ok re-mounts the chart', () => {
    seqA();
    render(canvas, host, nothing());
    render(canvas, host, ok());
    expect(chips()).toHaveLength(4);
    expect(document.getElementById(PLAN_PREVIEW_TABLE_ID)).not.toBeNull();
  });

  test('a stale non-ok handle destroyed after a later ok render leaves it intact, with one theme listener', async () => {
    seqA();
    const b = render(canvas, host, nothing());
    render(canvas, host, ok());
    const destroy = jest.spyOn(live(), 'destroy');
    b.destroy();
    expect(destroy).not.toHaveBeenCalled();
    expect(chips()).toHaveLength(4);
    expect(document.getElementById(PLAN_PREVIEW_TABLE_ID)).not.toBeNull();
    const before = upsert.mock.calls.length;
    document.documentElement.setAttribute('data-theme', 'dark');
    await new Promise(r => setTimeout(r, 0));
    document.documentElement.removeAttribute('data-theme');
    expect(upsert.mock.calls.length).toBe(before + 1);
    render(canvas, host, ok());
    expect(upsert.mock.results[upsert.mock.results.length - 1]!.value).toBe(live());
  });
});

describe('legend and lifecycle', () => {
  test('toggling hides a series and survives a re-render with a new response', () => {
    render(canvas, host, ok());
    chips()[2]!.click();
    expect(live().isDatasetVisible(2)).toBe(false);
    expect(store.get(PLAN_PREVIEW_LEGEND_KEY)).toBe(JSON.stringify([SERIES_SAVINGS]));
    render(canvas, host, ok({ steps: okResponse.steps.slice(0, 2) }));
    expect(live().isDatasetVisible(2)).toBe(false);
    expect(chips().map(b => b.getAttribute('aria-pressed'))).toEqual(['true', 'true', 'false', 'true']);
  });

  test('stored hidden state is restored on mount and the legend has its label', () => {
    store.set(PLAN_PREVIEW_LEGEND_KEY, JSON.stringify([SERIES_ON_DEMAND]));
    render(canvas, host, ok());
    expect(live().isDatasetVisible(3)).toBe(false);
    expect(host.getAttribute('aria-label')).toBe('Ladder preview series');
  });

  test('theme change repaints', async () => {
    render(canvas, host, ok());
    const before = upsert.mock.calls.length;
    document.documentElement.setAttribute('data-theme', 'dark');
    await new Promise(r => setTimeout(r, 0));
    document.documentElement.removeAttribute('data-theme');
    expect(upsert.mock.calls.length).toBe(before + 1);
  });

  test('destroy destroys the chart, removes legend and table, and stops the theme watch', async () => {
    const h = render(canvas, host, ok());
    const destroy = jest.spyOn(live(), 'destroy');
    h.destroy();
    expect(destroy).toHaveBeenCalled();
    expect(host.children).toHaveLength(0);
    expect(document.getElementById(PLAN_PREVIEW_TABLE_ID)).toBeNull();
    const calls = upsert.mock.calls.length;
    document.documentElement.setAttribute('data-theme', 'dark');
    await new Promise(r => setTimeout(r, 0));
    document.documentElement.removeAttribute('data-theme');
    expect(upsert.mock.calls.length).toBe(calls);
  });

  test('destroying a stale handle leaves the current chart alone', () => {
    const stale = render(canvas, host, ok());
    render(canvas, host, ok({ steps: okResponse.steps.slice(0, 2) }));
    const destroy = jest.spyOn(live(), 'destroy');
    stale.destroy();
    expect(destroy).not.toHaveBeenCalled();
    expect(chips()).toHaveLength(4);
  });
});

import { Chart } from 'chart.js';
import type { PlanPreviewResponse, PlanPreviewStep } from '../api/types-plans-history';
import { PLAN_PREVIEW_CASH_CAPTION, PLAN_PREVIEW_TABLE_ID, PLAN_PREVIEW_TABLE_NOTE, renderPlanPreviewChart } from '../plan-preview-chart';
import { BREAK_EVEN_NONE, planPreviewTiles, renderPlanPreviewTiles } from '../plan-preview-tiles';
import { okResponse } from './mocks/planPreviewFixture';

const ok = (patch: Partial<PlanPreviewResponse> = {}): PlanPreviewResponse => ({ ...okResponse, ...patch });
const value = (r: PlanPreviewResponse, kpi: string): string => planPreviewTiles(r).find(t => t.kpi === kpi)!.value;
const nulled = (s: PlanPreviewStep): PlanPreviewStep => ({ ...s, achieved_percent: null, monthly_savings: null, on_demand_monthly: null, commitment_monthly: null, upfront: null });
const noMoney = (status: PlanPreviewResponse['amount_status']): PlanPreviewResponse =>
  ok({ amount_status: status, baseline_on_demand_monthly: null, break_even_date: null, first_expiry: null, steps: okResponse.steps.map(nulled) });

describe('planPreviewTiles', () => {
  test('all-upfront fixture: break-even month, first expiry and last-step savings rate', () => {
    const tiles = planPreviewTiles(ok());
    expect(tiles.map(t => [t.label, t.value])).toEqual([
      ['Steps', '4'],
      ['First purchase', 'Dec 9, 2026'],
      ['Last purchase', 'Dec 30, 2026'],
      ['Effective savings rate', '30.0%'],
      ['Upfront', '$67,200'],
      ['Projected break-even', 'Oct 2027'],
      ['First expiry', 'Dec 9, 2027'],
    ]);
    expect(tiles.find(t => t.kpi === 'break-even')!.title).toMatch(/first purchase date/);
  });

  test('the upfront tile is the running total after the last step, and absent without upfront', () => {
    expect(value(ok(), 'upfront')).toBe('$67,200');
    const steps = okResponse.steps.map(s => ({ ...s, upfront: 0 }));
    expect(planPreviewTiles(ok({ steps })).some(t => t.kpi === 'upfront')).toBe(false);
  });

  test('steps that buy nothing are not counted as purchases', () => {
    const steps = okResponse.steps.map((s, i) => (i === 3 ? { ...s, no_purchase_reason: 'target_met' as const } : s));
    const r = ok({ steps });
    expect(value(r, 'steps')).toBe('3 of 4');
    expect(value(r, 'last-purchase')).toBe('Dec 23, 2026');
  });

  test('when no step buys, the tile says 0 of N and shows no purchase dates', () => {
    const steps = okResponse.steps.map(s => ({ ...s, no_purchase_reason: 'stalled_after_failure' as const }));
    const r = ok({ steps });
    expect(value(r, 'steps')).toBe('0 of 4');
    expect(value(r, 'first-purchase')).toBe('-');
    expect(value(r, 'last-purchase')).toBe('-');
  });

  test('the steps tile is a plain count when every step buys, so it never reads as "4 of 4"', () => {
    expect(value(ok(), 'steps')).toBe('4');
  });

  test('the upfront tile uses the response currency symbol', () => {
    expect(value(ok({ currency: 'EUR' }), 'upfront')).toBe('\u20AC67,200');
  });

  test('no upfront and positive: the break-even is the first purchase date', () => {
    expect(value(ok({ break_even_date: okResponse.steps[0]!.date }), 'break-even')).toBe('Dec 2026');
  });

  test('a null break-even date (no-upfront non-positive, or never) reads as not within the term', () => {
    expect(value(ok({ break_even_date: null }), 'break-even')).toBe(BREAK_EVEN_NONE);
  });

  test('the break-even month is the UTC month, so a day-1 date does not slip back', () => {
    expect(value(ok({ break_even_date: '2027-10-01' }), 'break-even')).toBe('Oct 2027');
  });

  test('the savings rate comes from the last step', () => {
    const steps = okResponse.steps.map((s, i) => (i === 0 ? { ...s, monthly_savings: 1000 } : s));
    expect(value(ok({ steps }), 'effective-rate')).toBe('30.0%');
  });

  test('a null first expiry and a zero covered cost show a dash', () => {
    const steps = okResponse.steps.map(s => ({ ...s, on_demand_monthly: 0 }));
    const r = ok({ first_expiry: null, steps });
    expect(value(r, 'first-expiry')).toBe('-');
    expect(value(r, 'effective-rate')).toBe('-');
  });

  test.each(['nothing_to_buy', 'unsupported', 'incomplete_pricing', 'mixed_currency', 'unknown_currency'] as const)('%s: no money tiles', status => {
    expect(planPreviewTiles(noMoney(status))).toEqual([]);
  });
  test('a null money field on an ok response: no tiles', () => {
    expect(planPreviewTiles(ok({ steps: [nulled(okResponse.steps[0]!)] }))).toEqual([]);
  });
});

describe('renderPlanPreviewTiles', () => {
  test('renders one tile per figure with the rule as a tooltip, replacing earlier content', () => {
    const host = document.createElement('div');
    host.textContent = 'stale';
    renderPlanPreviewTiles(host, ok());
    expect(host.querySelectorAll('.kpi-tile')).toHaveLength(7);
    expect(host.textContent).not.toContain('stale');
    expect((host.querySelector('[data-kpi="break-even"]') as HTMLElement).title).toMatch(/cash basis/i);
    renderPlanPreviewTiles(host, noMoney('nothing_to_buy'));
    expect(host.children).toHaveLength(0);
  });

  test('server strings are rendered as text, never markup', () => {
    const host = document.createElement('div');
    const evil = '<img src=x onerror=alert(1)>';
    renderPlanPreviewTiles(host, ok({ break_even_date: evil, first_expiry: evil, currency: evil, note: evil }));
    expect(host.querySelector('img')).toBeNull();
  });
});

describe('cash-basis caption under the table', () => {
  // jsdom has no 2D context: chart creation logs and the legend still mounts on the instance.
  beforeEach(() => {
    jest.spyOn(console, 'error').mockImplementation(() => undefined);
    jest.spyOn(Chart.prototype, 'update').mockImplementation(() => undefined);
  });
  afterEach(() => jest.restoreAllMocks());
  test('is present and survives a legend toggle', () => {
    document.body.innerHTML = '<div id="legend"></div><div><canvas id="c"></canvas></div>';
    const canvas = document.getElementById('c') as HTMLCanvasElement;
    const handle = renderPlanPreviewChart(canvas, document.getElementById('legend')!, ok(), 100);
    const note = (): string | undefined => document.querySelector(`#${PLAN_PREVIEW_TABLE_ID} .chart-table-note`)?.textContent ?? undefined;
    expect(note()).toBe(PLAN_PREVIEW_TABLE_NOTE);
    expect(note()).toMatch(/Commitment\/mo covers all commitments, upfront amortized\.$/);
    expect(document.querySelector(`#${PLAN_PREVIEW_TABLE_ID} caption`)!.textContent).toBe('Ladder preview by step');
    expect(PLAN_PREVIEW_CASH_CAPTION).toBe('Recurring, upfront and break-even are cash basis and ignore the amortize-upfront setting by design.');
    document.querySelector<HTMLButtonElement>('#legend button')!.click();
    expect(document.querySelectorAll(`#${PLAN_PREVIEW_TABLE_ID} .chart-table-note`)).toHaveLength(1);
    expect(document.querySelector(`#${PLAN_PREVIEW_TABLE_ID}`)!.lastElementChild!.className).toBe('chart-table-note');
    handle.destroy();
  });
});

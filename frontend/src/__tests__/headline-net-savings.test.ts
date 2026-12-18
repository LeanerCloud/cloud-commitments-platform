/**
 * H5 (T4a): headline tiles show savings net of RI overlap where the backend
 * derived net_savings; everything else keeps gross. Uses the real range and
 * grouping modules (no harness mocks). The net formula is an estimate,
 * unverified against live Cost Explorer.
 */
import { headlineRecs, headlineSavings } from '../recsflow/headline';
import { renderDashboardSummary } from '../dashboardflow/summary';
import { computeServiceStatsFromRecs } from '../dashboardflow/serviceStats';
import type { DashboardSummary, LocalRecommendation } from '../types';
import type { NetSavingsReason } from '../api/types-dashboard-recs';

jest.mock('chart.js', () => {
  const MockChart = jest.fn().mockImplementation(() => ({ destroy: jest.fn() }));
  (MockChart as unknown as { register: jest.Mock }).register = jest.fn();
  return { Chart: MockChart, registerables: [] };
});
import * as serviceStats from '../dashboardflow/serviceStats';
import { renderSavingsByService } from '../dashboardflow/byService';

function rec(over: Partial<LocalRecommendation> & { id: string }): LocalRecommendation {
  return {
    provider: 'aws', service: 'savingsplans', region: 'us-east-1', resource_type: 'Compute', term: 1,
    savings: 1000, upfront_cost: 0, count: 1, selected: false, purchased: false,
    ...over,
  } as LocalRecommendation;
}

const SUMMARY = {
  potential_monthly_savings: 0, total_recommendations: 1, active_commitments: 0,
  committed_monthly: 0, current_coverage: 0, target_coverage: 80, ytd_savings: 0, by_service: {},
} as unknown as DashboardSummary;

function renderHome(recs: LocalRecommendation[]): HTMLElement {
  document.body.innerHTML = '<div id="summary"></div>';
  renderDashboardSummary(SUMMARY, recs, recs.length);
  return document.querySelector<HTMLElement>('[data-kpi="savings"]')!;
}

const MULTI_VARIANT = (): LocalRecommendation[] => [
  rec({ id: 'sp1', term: 1, savings: 100, net_savings: 60 }),
  rec({ id: 'sp3', term: 3, savings: 200, net_savings: 120 }),
  rec({ id: 'ri', service: 'ec2', resource_type: 'm5.large', savings: 50 }),
];

describe('headlineRecs', () => {
  test('substitutes net_savings for savings and keeps gross on the input', () => {
    const input = [rec({ id: 'a', net_savings: 600 }), rec({ id: 'b', service: 'ec2' })];
    const out = headlineRecs(input);
    expect(out.map((r) => r.savings)).toEqual([600, 1000]);
    expect(input[0]!.savings).toBe(1000);
  });

  test('a net of 0 is a real figure, not a missing one', () => {
    expect(headlineRecs([rec({ id: 'a', net_savings: 0 })])[0]!.savings).toBe(0);
  });

  test('any reason keeps every rec gross (no net/gross mix)', () => {
    const input = [rec({ id: 'a', net_savings: 600 }), rec({ id: 'b', net_savings: null, net_savings_reason: 'zero_covered' })];
    expect(headlineRecs(input).map((r) => r.savings)).toEqual([1000, 1000]);
  });
});

describe('Home potential savings tile', () => {
  test('is net of RI overlap, with gross and the unverified caveat in the tooltip', () => {
    const tile = renderHome([rec({ id: 'a', net_savings: 600 })]);
    expect(tile.querySelector('h3')!.textContent).toBe('Potential Monthly Savings (net of RI overlap)');
    expect(tile.querySelector('.kpi-tile-value')!.textContent).toBe('$600');
    expect(tile.title).toContain('Gross: $1,000');
    expect(tile.title).toContain('Estimate; unverified against live Cost Explorer.');
  });

  test('without any net figure it is the plain gross sum with the original label', () => {
    const tile = renderHome([rec({ id: 'a', service: 'ec2' })]);
    expect(tile.querySelector('h3')!.textContent).toBe('Potential Monthly Savings');
    expect(tile.querySelector('.kpi-tile-value')!.textContent).toBe('$1,000');
  });

  test.each([
    ['no_covered_figure', 'collected before'],
    ['zero_covered', 'no covered on-demand usage'],
    ['filtered_scope', 'clear those filters'],
  ] as const)('reason %s shows the gross sum with its own wording', (reason, wording) => {
    const tile = renderHome([rec({ id: 'a', net_savings: null, net_savings_reason: reason })]);
    expect(tile.querySelector('h3')!.textContent).toBe('Potential Monthly Savings (not netted for RI overlap)');
    expect(tile.querySelector('.kpi-tile-value')!.textContent).toBe('$1,000');
    expect(tile.title).toContain(wording);
  });

  test('headlineSavings is empty-noted when nothing is netted', () => {
    expect(headlineSavings([rec({ id: 'a' })])).toMatchObject({ labelSuffix: '', note: '' });
  });
});

describe('by-service stats stay gross unless fed headlineRecs', () => {
  test('computeServiceStatsFromRecs reads gross; the chart feeds it headlineRecs', () => {
    const recs = [rec({ id: 'a', net_savings: 600 })];
    expect(computeServiceStatsFromRecs(recs).get('savingsplans')!.max).toBe(1000);
    expect(computeServiceStatsFromRecs(headlineRecs(recs)).get('savingsplans')!.max).toBe(600);
  });
});

describe('headline edge cases', () => {
  test('mixed reasons resolve by priority: filtered_scope, then zero_covered, then no_covered_figure', () => {
    const r = (reason: NetSavingsReason): LocalRecommendation =>
      rec({ id: reason, net_savings: null, net_savings_reason: reason });
    const note = (reasons: NetSavingsReason[]): string => headlineSavings(reasons.map(r)).note;
    expect(note(['no_covered_figure', 'zero_covered', 'filtered_scope'])).toContain('clear those filters');
    expect(note(['no_covered_figure', 'zero_covered'])).toContain('no covered on-demand usage');
    expect(note(['zero_covered', 'no_covered_figure'])).toContain('no covered on-demand usage');
    expect(note(['no_covered_figure'])).toContain('collected before');
  });

  test.each([NaN, Infinity, -Infinity])('a non-finite net_savings (%p) stays gross', (bad) => {
    const input = [rec({ id: 'a', net_savings: bad })];
    expect(headlineRecs(input)[0]!.savings).toBe(1000);
    expect(headlineSavings(input)).toMatchObject({ labelSuffix: '', note: '' });
  });

  test('a multi-variant SP cell plus an RI renders net $110 - $170 with gross $150 - $250 in the tooltip', () => {
    const t = renderHome(MULTI_VARIANT());
    const value = t.querySelector('.kpi-tile-value')!.textContent!;
    expect(value).toBe('$110 – $170');
    expect(t.title).toContain('Gross: $150 – $250');
  });
});

describe('by-service chart', () => {
  test('feeds the net-substituted recs to the service stats', () => {
    document.body.innerHTML = '<section id="savings-by-service-section"><h3></h3><canvas id="savings-by-service-chart"></canvas><p id="savings-by-service-empty"></p></section>';
    const spy = jest.spyOn(serviceStats, 'computeServiceStatsFromRecs');
    renderSavingsByService([rec({ id: 'a', net_savings: 600 })], {}, '');
    expect(spy).toHaveBeenCalledTimes(1);
    expect(spy.mock.calls[0]![0]!.map((r) => r.savings)).toEqual([600]);
    spy.mockRestore();
  });
});

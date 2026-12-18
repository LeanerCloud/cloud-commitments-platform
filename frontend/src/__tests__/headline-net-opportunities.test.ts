/**
 * H5 (T4b): the Opportunities savings tile nets RI overlap only when it shows
 * the whole loaded set with no selection; Home and Opportunities then agree
 * text for text. Real range/grouping modules. The formula is an estimate,
 * unverified against live Cost Explorer.
 */
import * as state from '../state';
import { renderRecommendationsSummary } from '../recsflow/summary';
import { mountBottomActionBox, updateBottomActionBox } from '../recsflow/bottomBox';
import { renderDashboardSummary } from '../dashboardflow/summary';
import type { DashboardSummary, LocalRecommendation } from '../types';

function rec(over: Partial<LocalRecommendation> & { id: string }): LocalRecommendation {
  return {
    provider: 'aws', service: 'savingsplans', region: 'us-east-1', resource_type: 'Compute', term: 1,
    savings: 1000, upfront_cost: 0, count: 1, selected: false, purchased: false,
    ...over,
  } as LocalRecommendation;
}

const NETTED = [
  rec({ id: 'sp', net_savings: 600 }),
  rec({ id: 'ec2', service: 'ec2', resource_type: 'm5.large', savings: 200 }),
];
const HOME = {
  potential_monthly_savings: 0, total_recommendations: 2, active_commitments: 0,
  committed_monthly: 0, current_coverage: 0, target_coverage: 80, ytd_savings: 0, by_service: {},
} as unknown as DashboardSummary;

const tile = (host: string): HTMLElement => document.querySelector<HTMLElement>(`#${host} [data-kpi="savings"]`)!;
const text = (t: HTMLElement): string => `${t.querySelector('h3')!.textContent}|${t.querySelector('.kpi-tile-value')!.textContent}`;

beforeEach(() => {
  document.body.innerHTML = '<div id="summary"></div><div id="recommendations-summary"></div>';
  state.clearSelectedRecommendations();
});

function renderOpp(visible: LocalRecommendation[], loadedCount: number): HTMLElement {
  renderRecommendationsSummary(null, visible, loadedCount);
  return tile('recommendations-summary');
}

test('whole loaded set, no selection: net label, value and tooltip', () => {
  const t = renderOpp(NETTED, NETTED.length);
  expect(t.querySelector('h3')!.textContent).toBe('Potential Monthly Savings (net of RI overlap)');
  expect(t.querySelector('.kpi-tile-value')!.textContent).toBe('$800');
  expect(t.title).toContain('Gross: $1,200');
  expect(t.title).toContain('Estimate; unverified against live Cost Explorer.');
  expect(t.title).toMatch(/Unscaled by the coverage cap/);
});

test('rows hidden client-side: gross, plain label, only the unscaled note', () => {
  const t = renderOpp([NETTED[0]!], NETTED.length);
  expect(text(t)).toBe('Potential Monthly Savings|$1,000');
  expect(t.title).toBe("Unscaled by the coverage cap: sums each cell's known-savings variants.");
});

test('a selection switches the card to the gross selected figure', () => {
  state.addSelectedRecommendation('sp');
  const t = renderOpp(NETTED, NETTED.length);
  expect(text(t)).toBe('Selected Monthly Savings|$1,000');
});

test.each([
  ['no_covered_figure', 'collected before'],
  ['zero_covered', 'no covered on-demand usage'],
  ['filtered_scope', 'clear those filters'],
] as const)('reason %s: gross with wording', (reason, wording) => {
  const t = renderOpp([rec({ id: 'sp', net_savings: null, net_savings_reason: reason })], 1);
  expect(text(t)).toBe('Potential Monthly Savings (not netted for RI overlap)|$1,000');
  expect(t.title).toContain(wording);
});

test('Home and Opportunities show identical tile text for the same data', () => {
  renderDashboardSummary(HOME, NETTED, NETTED.length);
  renderOpp(NETTED, NETTED.length);
  expect(text(tile('summary'))).toBe(text(tile('recommendations-summary')));
  expect(text(tile('summary'))).toBe('Potential Monthly Savings (net of RI overlap)|$800');
});

test('the bottom action box stays gross for a selection', () => {
  document.body.insertAdjacentHTML('beforeend', '<div id="opportunities-tab"></div>');
  mountBottomActionBox();
  state.setVisibleRecommendations(NETTED as never);
  state.addSelectedRecommendation('sp');
  updateBottomActionBox(NETTED.length, NETTED.length);
  expect(document.getElementById('recommendations-action-summary')?.textContent).toContain('$1,000/mo');
});

test('a multi-variant SP cell plus an RI renders net $110 - $170 with gross $150 - $250 in the tooltip', () => {
  const recs = [
    rec({ id: 'sp1', term: 1, savings: 100, net_savings: 60 }),
    rec({ id: 'sp3', term: 3, savings: 200, net_savings: 120 }),
    rec({ id: 'ri', service: 'ec2', resource_type: 'm5.large', savings: 50 }),
  ];
  const t = renderOpp(recs, recs.length);
  expect(t.querySelector('.kpi-tile-value')!.textContent).toBe('$110 – $170');
  expect(t.title).toContain('Gross: $150 – $250');
});

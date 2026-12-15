import { grossMonthlySavings, isPaybackUnverified, PAYBACK_UNVERIFIED_DETAIL, PAYBACK_UNVERIFIED_LABEL_SUFFIX, PAYBACK_UNVERIFIED_NOTE } from '../lib/payback';
import { pageLevelRange, formatPaybackRange } from '../recsflow/ranges';
import { renderRecommendationsSummary } from '../recsflow/summary';
import { groupRecsByCell } from '../recommendations';
import * as state from '../state';
import { mkRec } from './recommendations-harness';

// Invented: 1 yr, upfront 1200, net savings 100 -> gross 100 + 1200/12 = 200 -> 6.0 months.
describe('grossMonthlySavings', () => {
  const rec = { provider: 'aws', service: 'ec2', term: 1, savings: 100, upfront_cost: 1200 } as const;

  test('adds the amortised upfront back for AWS reservations (term in years) and Azure', () => {
    expect(grossMonthlySavings(rec)).toBe(200);
    expect(grossMonthlySavings({ ...rec, term: 3, upfront_cost: 3600 })).toBe(200);
    expect(grossMonthlySavings({ ...rec, provider: 'azure', service: 'compute' })).toBe(200);
  });

  test('leaves AWS Savings Plans and GCP as reported', () => {
    expect(grossMonthlySavings({ ...rec, service: 'savings-plans-compute' })).toBe(100);
    expect(grossMonthlySavings({ ...rec, provider: 'gcp', service: 'computeengine' })).toBe(100);
  });

  test('no upfront or a credit adds nothing', () => {
    expect(grossMonthlySavings({ ...rec, upfront_cost: 0 })).toBe(100);
    expect(grossMonthlySavings({ ...rec, upfront_cost: -12 })).toBe(100);
  });

  test('prefers provider-reported break_even_months when present', () => {
    expect(grossMonthlySavings({ ...rec, break_even_months: 8 })).toBeCloseTo(150, 9);
    expect(grossMonthlySavings({ ...rec, service: 'savings-plans-compute', break_even_months: 6 })).toBeCloseTo(200, 9);
  });
});

describe('isPaybackUnverified', () => {
  const sp = { provider: 'aws', service: 'savings-plans-compute', upfront_cost: 1200 } as const;

  test('flags AWS Savings Plans with upfront cost and no break_even_months', () => {
    expect(isPaybackUnverified(sp)).toBe(true);
    expect(isPaybackUnverified({ ...sp, service: 'savingsplans' })).toBe(true);
  });

  test('does not flag when break_even_months is present, upfront is zero, or rec is RI/Azure', () => {
    expect(isPaybackUnverified({ ...sp, break_even_months: 6 })).toBe(false);
    expect(isPaybackUnverified({ ...sp, upfront_cost: 0 })).toBe(false);
    expect(isPaybackUnverified({ provider: 'aws', service: 'ec2', upfront_cost: 1200 })).toBe(false);
    expect(isPaybackUnverified({ provider: 'azure', service: 'savingsplans', upfront_cost: 0 })).toBe(false);
  });
});

describe('pageLevelRange payback', () => {
  const ec2 = { provider: 'aws', service: 'ec2', resource_type: 'm5.large', term: 1 } as const;

  test('all three payment options of one cell', () => {
    const groups = groupRecsByCell([
      mkRec({ ...ec2, id: 'no', payment: 'no-upfront', savings: 60, upfront_cost: 0 }),
      mkRec({ ...ec2, id: 'part', payment: 'partial-upfront', savings: 80, upfront_cost: 600 }),
      mkRec({ ...ec2, id: 'all', payment: 'all-upfront', savings: 100, upfront_cost: 1200 }),
    ]);
    const plr = pageLevelRange(groups);
    expect(plr.paybackMonthsMin).toBe(0);
    // partial: 600 / (80 + 50) = 4.615; all: 1200 / 200 = 6, the worst.
    expect(plr.paybackMonthsMax).toBeCloseTo(6, 9);
    expect(formatPaybackRange(plr.paybackMonthsMin, plr.paybackMonthsMax)).toBe('Up to 6.0 months');
  });

  test('both ends use gross savings when every variant has an upfront', () => {
    const groups = groupRecsByCell([
      mkRec({ ...ec2, id: 'part', payment: 'partial-upfront', savings: 80, upfront_cost: 600 }),
      mkRec({ ...ec2, id: 'all', payment: 'all-upfront', savings: 100, upfront_cost: 1200 }),
    ]);
    const plr = pageLevelRange(groups);
    expect(plr.paybackMonthsMin).toBeCloseTo(600 / 130, 9);
    expect(formatPaybackRange(plr.paybackMonthsMin, plr.paybackMonthsMax)).toBe('4.6 – 6.0 months');
  });

  test('zero or negative savings never produce Infinity or NaN', () => {
    const plr = pageLevelRange(groupRecsByCell([mkRec({ ...ec2, savings: 0, upfront_cost: 0 })]));
    expect(plr.paybackMonthsMax).toBe(0);
    const neg = pageLevelRange(groupRecsByCell([mkRec({ ...ec2, savings: -500, upfront_cost: 1200 })]));
    expect(Number.isFinite(neg.paybackMonthsMax)).toBe(true);
  });

  test('deliberately, small negative savings give a payback longer than the term', () => {
    // gross = -50 + 1200/12 = 50, so 1200 / 50 = 24 months on a 12-month term.
    const plr = pageLevelRange(groupRecsByCell([mkRec({ ...ec2, savings: -50, upfront_cost: 1200 })]));
    expect(plr.paybackMonthsMax).toBeCloseTo(24, 9);
  });

  test('mixed variants sum gross savings across cells and terms', () => {
    const groups = groupRecsByCell([
      mkRec({ ...ec2, id: 'a', savings: 100, upfront_cost: 1200 }),
      mkRec({ ...ec2, id: 'b', resource_type: 'c5.large', term: 3, savings: 100, upfront_cost: 3600 }),
    ]);
    // Both cells have gross 200 and upfront as given: (1200 + 3600) / 400 = 12.
    expect(pageLevelRange(groups).paybackMonthsMax).toBeCloseTo(12, 9);
  });

  test('a gross-savings provider keeps upfront / savings and marks payback unverified', () => {
    const sp = mkRec({ provider: 'aws', service: 'savings-plans-compute', resource_type: '', term: 1, savings: 100, upfront_cost: 1200 });
    const plr = pageLevelRange(groupRecsByCell([sp]));
    expect(plr.paybackMonthsMax).toBeCloseTo(12, 9);
    expect(plr.paybackUnverified).toBe(true);
  });

  test('summary KPI tile labels Savings Plan upfront payback as approximate and unverified', () => {
    document.body.innerHTML = '<div id="recommendations-summary"></div>';
    state.clearSelectedRecommendations();
    const sp = mkRec({ provider: 'aws', service: 'savings-plans-compute', resource_type: '', term: 1, savings: 100, upfront_cost: 1200 });
    renderRecommendationsSummary(null, [sp], 1);
    const tile = document.querySelector<HTMLElement>('#recommendations-summary [data-kpi="payback"]')!;
    expect(tile.querySelector('h3')!.textContent).toBe(`Payback Period${PAYBACK_UNVERIFIED_LABEL_SUFFIX}`);
    expect(tile.querySelector('.kpi-tile-detail')!.textContent).toBe(PAYBACK_UNVERIFIED_DETAIL);
    expect(tile.title).toBe(PAYBACK_UNVERIFIED_NOTE);
  });
});

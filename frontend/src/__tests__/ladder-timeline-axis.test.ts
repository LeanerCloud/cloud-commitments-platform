// The timeline's x axis is padded around the data only: no lookback, "now" or fixed years leak in.
import { ladderChartConfig, ladderChartModel } from '../ladder-timeline-chart';
import type { LadderEvent } from '../api/ladder';

jest.mock('../lib/chart-theme', () => ({ requireToken: () => '#123456' }));

const DAY = 86_400_000;
const at = (iso: string): number => Date.parse(iso);
const midnight = (stamp: number): number => Math.floor(stamp / DAY) * DAY;
const event = (id: string, scheduled: string, status = 'scheduled'): LadderEvent => ({
  id, config_id: 'c', run_id: 'r', layer_type: 'compute-sp', term: '1yr', payment_option: 'no-upfront', status, run_status: 'planned',
  revision: 0, amount_usd_hr: '1.000000', scheduled_date: scheduled, created_at: '2026-01-01T00:00:00Z',
} as LadderEvent);

interface Axis { min: number; max: number; step: number }
function xScale(...events: LadderEvent[]): Axis {
  const model = ladderChartModel(events, undefined);
  const x = ladderChartConfig(model!, undefined, { legendClick: jest.fn(), pointClick: jest.fn() }).options!.scales!['x'] as { min: number; max: number; ticks: { stepSize: number } };
  return { min: x.min, max: x.max, step: x.ticks.stepSize };
}

// Every tick is a UTC midnight: the range is a whole number of whole-day steps (else Chart.js re-spaces it), at most nine.
function expectDayAligned({ min, max, step }: Axis): void {
  expect(min % DAY).toBe(0);
  expect(step % DAY).toBe(0);
  expect(step).toBeGreaterThanOrEqual(DAY);
  expect((max - min) % step).toBe(0);
  expect((max - min) / step).toBeLessThanOrEqual(9);
}

test('no counted point has no chart model, so there is no axis to compute', () => {
  expect(ladderChartModel([], undefined)).toBeUndefined();
});

test('one point gets about a week either side, not years, and sits right of its own day tick', () => {
  const t = at('2027-01-15T03:34:00Z');
  const axis = xScale(event('a', '2027-01-15T03:34:00Z'));
  expectDayAligned(axis);
  expect(axis.min).toBe(midnight(t - 7 * DAY));
  expect(axis.max).toBeGreaterThanOrEqual(t + 7 * DAY);
  expect(axis.max - axis.min).toBeLessThan(20 * DAY);
  const dayTick = axis.min + Math.floor((t - axis.min) / axis.step) * axis.step;
  expect(dayTick).toBeLessThanOrEqual(t);
  expect(new Date(dayTick).getUTCHours()).toBe(0);
});

test('two close points are padded by a week at least', () => {
  const a = at('2027-01-15T00:00:00Z');
  const b = at('2027-01-16T00:00:00Z');
  const axis = xScale(event('a', '2027-01-15T00:00:00Z'), event('b', '2027-01-16T00:00:00Z'));
  expectDayAligned(axis);
  expect(axis.min).toBeLessThanOrEqual(a - 7 * DAY);
  expect(axis.max).toBeGreaterThanOrEqual(b + 7 * DAY);
});

test('many points are padded by five percent of their span and stay close to the data', () => {
  const a = at('2027-01-01T00:00:00Z');
  const b = at('2027-11-01T00:00:00Z');
  const events = ['2027-01-01', '2027-03-01', '2027-06-01', '2027-11-01'].map((d, i) => event(`e${i}`, `${d}T00:00:00Z`));
  const axis = xScale(...events);
  expectDayAligned(axis);
  expect(axis.min).toBeLessThanOrEqual(a - (b - a) * 0.05);
  expect(axis.max).toBeGreaterThanOrEqual(b + (b - a) * 0.05);
  expect(a - axis.min).toBeLessThan((b - a) * 0.08);
});

test('a fired and a scheduled point years apart keep a proportional margin', () => {
  const a = at('2024-01-01T00:00:00Z');
  const b = at('2029-01-01T00:00:00Z');
  const axis = xScale(event('a', '2024-01-01T00:00:00Z', 'fired'), event('b', '2029-01-01T00:00:00Z'));
  expectDayAligned(axis);
  expect(axis.min).toBeLessThanOrEqual(a - (b - a) * 0.05);
  expect(axis.max).toBeGreaterThanOrEqual(b + (b - a) * 0.05);
  expect(axis.max - axis.min).toBeLessThan((b - a) * 1.2);
});

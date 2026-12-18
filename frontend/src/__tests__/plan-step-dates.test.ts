import { firstStepDates, stepDayOffsets, stepsAreCompressed, type RampTiming } from '../lib/plan-step-dates';

const NOW = new Date('2026-12-03T10:30:00Z');
const DAY = 86_400_000;
const IMMEDIATE: RampTiming = { immediate: true, intervalDays: 0, steps: 1 };
const WEEKLY: RampTiming = { immediate: false, intervalDays: 7, steps: 4 };
const MONTHLY: RampTiming = { immediate: false, intervalDays: 30, steps: 10 };
const custom = (intervalDays: number, steps = 5): RampTiming => ({ immediate: false, intervalDays, steps });

// A literal port of config.PlannedStepDates (plan_step_dates.go) on timestamps, as the oracle.
function scheduler(ramp: RampTiming, notice: number, now: Date): string[] {
  const dates: string[] = [];
  let completed = now.getTime();
  for (let i = 0; i < Math.min(ramp.steps, 2); i++) {
    const next = now.getTime() + (i === 0 && ramp.immediate ? 1 : (i + 1) * ramp.intervalDays) * DAY;
    const date = Math.max(next, completed + notice * DAY);
    dates.push(new Date(date).toISOString().slice(0, 10));
    completed = date;
  }
  return dates;
}

describe('firstStepDates', () => {
  it.each([
    ['immediate, notify 3', IMMEDIATE, 3, '2026-12-06', null, null],
    ['immediate, notify 1', IMMEDIATE, 1, '2026-12-04', null, null],
    ['immediate, notify 0 still waits the day to the next run', IMMEDIATE, 0, '2026-12-04', null, null],
    ['weekly, notify 3', WEEKLY, 3, '2026-12-10', '2026-12-17', 7],
    ['weekly, notify 7', WEEKLY, 7, '2026-12-10', '2026-12-17', 7],
    ['weekly, notify 10 (notice longer than the interval)', WEEKLY, 10, '2026-12-13', '2026-12-23', 10],
    ['monthly, notify 3', MONTHLY, 3, '2027-01-02', '2027-02-01', 30],
    ['custom 2 days, notify 3', custom(2), 3, '2026-12-06', '2026-12-09', 3],
    ['custom 7 days, notify 3', custom(7), 3, '2026-12-10', '2026-12-17', 7],
    ['a one-step custom ramp has no second step', custom(7, 1), 3, '2026-12-10', null, null],
  ])('%s', (_name, ramp, notice, first, second, gap) => {
    expect(firstStepDates(ramp, notice, NOW)).toEqual({ first, second, gapDays: gap });
  });

  it('matches a literal port of the scheduler for notice 0..14 across every ramp shape', () => {
    for (const ramp of [IMMEDIATE, WEEKLY, MONTHLY, custom(1), custom(2), custom(3), custom(7), custom(14), custom(30), custom(7, 1)]) {
      for (let notice = 0; notice <= 14; notice++) {
        const dates = firstStepDates(ramp, notice, NOW);
        const expected = scheduler(ramp, notice, NOW);
        expect([dates.first, dates.second].filter((d) => d !== null)).toEqual(expected);
      }
    }
  });

  it('uses the UTC calendar day, not the local one', () => {
    expect(firstStepDates(WEEKLY, 3, new Date('2026-12-03T23:59:00Z')).first).toBe('2026-12-10');
    expect(firstStepDates(WEEKLY, 3, new Date('2026-12-04T00:01:00Z')).first).toBe('2026-12-11');
  });

  it('refuses a negative, fractional or zero-interval input', () => {
    expect(() => firstStepDates(WEEKLY, -1, NOW)).toThrow(RangeError);
    expect(() => firstStepDates(WEEKLY, 2.5, NOW)).toThrow(RangeError);
    expect(() => firstStepDates(custom(0), 3, NOW)).toThrow(RangeError);
  });
});

describe('stepsAreCompressed', () => {
  it.each([
    ['weekly notify 3', WEEKLY, 3, false],
    ['weekly notify 7 (gap equals the interval)', WEEKLY, 7, false],
    ['weekly notify 10', WEEKLY, 10, false],
    ['monthly notify 3', MONTHLY, 3, false],
    ['custom 2 days, notify 3', custom(2), 3, false],
    ['custom 3 days, notify 3', custom(3), 3, false],
    ['custom 7 days, notify 3', custom(7), 3, false],
    ['immediate', IMMEDIATE, 3, false],
    ['one-step custom', custom(7, 1), 3, false],
  ])('%s: %s', (_name, ramp, notice, compressed) => {
    expect(stepsAreCompressed(ramp, firstStepDates(ramp, notice, NOW))).toBe(compressed);
  });

  it('flags when a previewed hold makes step 1 to step 2 shorter than the interval', () => {
    expect(stepsAreCompressed(WEEKLY, { first: '2026-12-12', second: '2026-12-17', gapDays: 5 })).toBe(true);
  });
});

describe('stepDayOffsets', () => {
  it.each([
    ['weekly, notify 3: full interval per step', WEEKLY, 3, [7, 14, 21, 28]],
    ['monthly, notify 3', { ...MONTHLY, steps: 4 }, 3, [30, 60, 90, 120]],
    ['weekly, notify 10: every step waits the notice', WEEKLY, 10, [10, 20, 30, 40]],
    ['immediate has one step whatever the count', { ...IMMEDIATE, steps: 4 }, 3, [3]],
  ])('%s', (_name, ramp, notice, expected) => {
    expect(stepDayOffsets(ramp, notice, ramp.steps)).toEqual(expected);
  });
});

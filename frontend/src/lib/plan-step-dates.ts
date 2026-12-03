export interface RampTiming {
  immediate: boolean;
  intervalDays: number;
  steps: number;
}

export interface FirstStepDates {
  first: string;
  second: string | null;
  gapDays: number | null;
}

function utcDay(now: Date, offsetDays: number): string {
  return new Date(Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + offsetDays)).toISOString().slice(0, 10);
}

/**
 * Day offsets from `now` of the first `steps` purchases, mirroring the scheduler
 * (internal/config/plan_step_dates.go): step 1 = max(first execution, notice), where the first
 * execution is tomorrow for Immediate and one interval otherwise; step k >= 2 = max((k-1) x interval,
 * step k-1 + notice). That second rule is why steps 1 and 2 can be only `notice` days apart.
 */
export function stepDayOffsets(ramp: RampTiming, noticeDays: number, steps: number): number[] {
  if (!Number.isInteger(noticeDays) || noticeDays < 0) throw new RangeError(`notice days must be a whole number of days, got ${noticeDays}`);
  if (!ramp.immediate && (!Number.isInteger(ramp.intervalDays) || ramp.intervalDays < 1)) throw new RangeError(`ramp interval must be at least one day, got ${ramp.intervalDays}`);
  const offsets = [Math.max(ramp.immediate ? 1 : ramp.intervalDays, noticeDays)];
  const count = ramp.immediate ? 1 : steps;
  for (let k = 2; k <= count; k++) offsets.push(Math.max(ramp.intervalDays * (k - 1), offsets[k - 2]! + noticeDays));
  return offsets;
}

/** The first two purchase dates of a plan created at `now`, in whole UTC days (see stepDayOffsets). */
export function firstStepDates(ramp: RampTiming, noticeDays: number, now: Date = new Date()): FirstStepDates {
  const [first, second] = stepDayOffsets(ramp, noticeDays, Math.min(ramp.steps, 2)) as [number, number | undefined];
  if (second === undefined) return { first: utcDay(now, first), second: null, gapDays: null };
  return { first: utcDay(now, first), second: utcDay(now, second), gapDays: second - first };
}

export const utcDayFrom = utcDay;

/** True when step 2 lands closer to step 1 than the ramp interval (the scheduling issue, O8). */
export function stepsAreCompressed(ramp: RampTiming, dates: FirstStepDates): boolean {
  return dates.gapDays !== null && dates.gapDays < ramp.intervalDays;
}

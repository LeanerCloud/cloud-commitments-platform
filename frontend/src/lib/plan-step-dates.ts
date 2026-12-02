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
 * The first two purchase dates of a plan created at `now`, in whole UTC days. Mirrors the scheduler
 * (internal/config/plan_step_dates.go): step 1 = max(first execution, now + notice), where the first
 * execution is tomorrow for Immediate and now + interval otherwise; step 2 = max(now + interval,
 * step 1 + notice). That second rule is why steps 1 and 2 can be only `notice` days apart.
 */
export function firstStepDates(ramp: RampTiming, noticeDays: number, now: Date = new Date()): FirstStepDates {
  if (!Number.isInteger(noticeDays) || noticeDays < 0) throw new RangeError(`notice days must be a whole number of days, got ${noticeDays}`);
  if (!ramp.immediate && (!Number.isInteger(ramp.intervalDays) || ramp.intervalDays < 1)) throw new RangeError(`ramp interval must be at least one day, got ${ramp.intervalDays}`);
  const first = Math.max(ramp.immediate ? 1 : ramp.intervalDays, noticeDays);
  if (ramp.immediate || ramp.steps < 2) return { first: utcDay(now, first), second: null, gapDays: null };
  const second = Math.max(ramp.intervalDays, first + noticeDays);
  return { first: utcDay(now, first), second: utcDay(now, second), gapDays: second - first };
}

/** True when step 2 lands closer to step 1 than the ramp interval (the scheduling issue, O8). */
export function stepsAreCompressed(ramp: RampTiming, dates: FirstStepDates): boolean {
  return dates.gapDays !== null && dates.gapDays < ramp.intervalDays;
}

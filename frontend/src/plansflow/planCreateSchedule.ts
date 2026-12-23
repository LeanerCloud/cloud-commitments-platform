import * as api from '../api';
import { suggestedPurchaseStartDate } from '../lib/calendar-date';
import { canAccess } from '../permissions';
import { plansState } from './plansState';
import { currentRampShape } from './planRanges';
import { AUTO_PURCHASE_OFF_REFUSAL, MAX_PURCHASES, isAutoPurchaseDisabledError } from './addPurchases';

const OPTION_ID = 'plan-schedule-purchases-option';
const CHECKBOX_ID = 'plan-schedule-purchases';

/** Add Purchases needs update:purchases; a ladder author without it must not get the option. */
const canSchedule = (): boolean => canAccess('update', 'purchases');

export type ScheduleOutcome =
  | { ok: true; summary: string }
  | { ok: false; message: string };

export interface ScheduleRequest { steps: number; count: number; startDate: string }

/** Shows the opt-out checkbox for a ladder opened from the Opportunities selection, ticked. */
export function showScheduleOption(visible: boolean): void {
  document.getElementById(OPTION_ID)?.classList.toggle('hidden', !(visible && canSchedule()));
  const box = document.getElementById(CHECKBOX_ID) as HTMLInputElement | null;
  if (box) box.checked = true;
}

/**
 * The schedule to request for a create from the Opportunities selection, or null when none applies.
 * Read from the form before the create request is sent, so edits made while it is in flight cannot change it.
 */
export function planScheduleRequest(planId: string, enabled: boolean, notificationDays: number): ScheduleRequest | null {
  // The backend refuses to schedule steps for a disabled ladder.
  if (planId !== '' || !enabled || plansState.pendingPlanRecommendations.length === 0 || !canSchedule()) return null;
  if (!(document.getElementById(CHECKBOX_ID) as HTMLInputElement | null)?.checked) return null;
  const steps = currentRampShape()?.steps ?? 1;
  return { steps, count: Math.min(MAX_PURCHASES, Math.max(1, steps)), startDate: suggestedPurchaseStartDate(notificationDays, new Date()) };
}

/**
 * Schedules the new ladder's ramp steps, as Add Purchases would. The plan already exists, so a
 * failure is returned for the caller to report, never thrown into the "Failed to save" path.
 */
export async function scheduleCreatedPlan(planId: string, request: ScheduleRequest): Promise<ScheduleOutcome> {
  const { steps, count, startDate } = request;
  let created = count;
  try {
    created = (await api.createPlannedPurchases(planId, count, startDate)).created ?? count;
  } catch (error) {
    const err = error as Error & { status?: number; details?: Record<string, unknown> };
    const reason = isAutoPurchaseDisabledError(err) ? AUTO_PURCHASE_OFF_REFUSAL : err.message;
    return { ok: false, message: `Ladder created, but its purchases were not scheduled: ${reason}. Use Add Purchases on the ladder card.` };
  }
  const capped = steps > MAX_PURCHASES ? ` (the ramp has ${steps} steps; only the first ${MAX_PURCHASES} can be scheduled at once)` : '';
  return { ok: true, summary: `${created} purchase${created === 1 ? '' : 's'} scheduled${capped}` };
}

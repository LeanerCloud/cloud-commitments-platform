import type { SavePlanData } from '../types';
import type { PlanPreviewRequest } from '../api/types-plans-history';
import { groupSelection } from '../lib/plan-groups';
import { plansState } from './plansState';
import { parsePlanStepCap, wholeNumberInput } from './planRanges';

export type PlanRequestResult =
  | { ok: true; plan: SavePlanData }
  | { ok: false; message: string; focusId?: string };

const fail = (message: string, focusId?: string): PlanRequestResult => ({ ok: false, message, focusId });
const value = (id: string): string => (document.getElementById(id) as HTMLInputElement | HTMLSelectElement | null)?.value ?? '';
const checked = (id: string): boolean => (document.getElementById(id) as HTMLInputElement | null)?.checked ?? false;

/**
 * The create/update request body, read from the plan form. Save and the live preview both build it here,
 * so they parse every field the same way. The preview (`preview: true`) leaves out what the endpoint
 * ignores: Auto-Purchase, Enabled and the limit, so a half-typed limit never blocks the estimate.
 * Target accounts are returned as read (possibly empty); Save refuses an empty list itself.
 */
/** A bound ladder's edit: its service fields are read-only and the server holds them. */
function isBoundEdit(): boolean {
  return value('plan-id') !== '' && plansState.editingBoundPlan;
}

export function buildPlanRequest(options: { preview?: boolean } = {}): PlanRequestResult {
  const preview = options.preview ?? false;
  const rampSchedule = document.querySelector<HTMLInputElement>('input[name="ramp-schedule"]:checked')?.value || 'immediate';

  // A bound plan's service fields are read-only and the backend refuses them on
  // edit (#1746), so they are neither validated nor sent.
  const bound = isBoundEdit();
  // The selection defines a from-selection plan's service, term and payment,
  // so only a plan with flat service fields validates the (editable) selects.
  const flatFields = !bound && plansState.pendingPlanRecommendations.length === 0;
  const service = value('plan-service');
  if (flatFields && !service) return fail('Service is required: choose a supported service before saving the ladder');

  // Number() not parseInt: fractions like "2.5" must fail Number.isInteger() rather than truncate to 2.
  const rawTerm = Number(value('plan-term'));
  const coverageText = value('plan-coverage').trim();
  // Number('') is 0, so an emptied field must not reach the range check as 0.
  const rawCoverage = coverageText === '' ? NaN : Number(coverageText);
  if (flatFields && (!Number.isFinite(rawTerm) || !Number.isInteger(rawTerm) || rawTerm < 1)) return fail('Term must be a valid whole number of years');
  if (!bound && (!Number.isFinite(rawCoverage) || !Number.isInteger(rawCoverage) || rawCoverage < 0 || rawCoverage > 100)) {
    return fail('Target Coverage must be a whole number between 0 and 100');
  }
  const rawNotifyDays = wholeNumberInput('plan-notify-days', 1, 30);
  if (rawNotifyDays === null) return fail('Notification Days must be a whole number between 1 and 30');

  const autoPurchase = !preview && checked('plan-auto-purchase');
  let maxStepCommitment: number | null = null;
  if (!preview) {
    try {
      maxStepCommitment = parsePlanStepCap(value('plan-max-step-commitment').trim(), autoPurchase);
    } catch (error) {
      return fail((error as Error).message, 'plan-max-step-commitment');
    }
  }

  const plan: SavePlanData = {
    name: value('plan-name'),
    ramp_schedule: rampSchedule,
    auto_purchase: autoPurchase,
    max_step_commitment: maxStepCommitment,
    notification_days_before: rawNotifyDays,
    enabled: !preview && checked('plan-enabled'),
  };

  if (rampSchedule === 'custom') {
    const stepPercent = wholeNumberInput('ramp-step-percent', 1, 100);
    const intervalDays = wholeNumberInput('ramp-interval-days', 1, 365);
    if (stepPercent === null) return fail('Ramp Step Percent must be a whole number between 1 and 100');
    if (intervalDays === null) return fail('Ramp Interval Days must be a whole number between 1 and 365');
    plan.custom_step_percent = stepPercent;
    plan.custom_interval_days = intervalDays;
  }

  // Use the snapshot stamped at Plan-button click time (#273): re-deriving the target here would race
  // Refresh, filter changes and deselections. openNewPlanModal() clears it for a plan from scratch.
  if (!bound && !flatFields) {
    plan.groups = groupSelection(plansState.pendingPlanRecommendations, rawCoverage);
  } else if (flatFields) {
    plan.provider = value('plan-provider');
    plan.service = service;
    plan.term = rawTerm;
    plan.payment = value('plan-payment');
    plan.target_coverage = rawCoverage;
  }

  plan.target_accounts = value('plan-account-ids').split(',').filter(Boolean);
  return { ok: true, plan };
}

/** The preview request for the current form, or null while the form cannot produce one. The name is not sent. */
export function buildPlanPreviewRequest(): PlanPreviewRequest | null {
  const built = buildPlanRequest({ preview: true });
  if (!built.ok) return null;
  const { name: _name, ...body } = built.plan;
  // A bound edit body cannot describe its services, so the server prices the stored ladder.
  return isBoundEdit() ? { ...body, plan_id: value('plan-id') } : body;
}

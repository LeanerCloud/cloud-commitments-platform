import * as api from '../api';
import { showToast } from '../toast';
import type { ApiError } from '../api/types';
import { plansState } from './plansState';
import { loadPlans } from './planCards';
import { planAutomationBlocks, SAVINGS_PLANS_RAMP_MESSAGE, syncPlanAutomation } from './planRanges';
import { buildPlanRequest } from './planRequest';
import { schedulePlanDraftSave } from './planDraft';
import { clearSaveRefusal, showCapRefused, showSaveRefusal } from './planSaveRefusal';
import { editPlan } from './planEdit';
import { closePlanModal } from './planModal';
import { planScheduleRequest, scheduleCreatedPlan, type ScheduleOutcome } from './planCreateSchedule';

// savingPlan is true while a save request is in flight. refreshPlanSaveButtonState
// reads it so the account gate stays the single owner of the Save button.
let savingPlan = false;

// duplicatePlanId returns the id of the plan that blocked a create, from the
// backend's plan_name_taken 409, or null for any other error.
function duplicatePlanId(error: unknown): string | null {
  const apiError = error as ApiError;
  if (apiError.status !== 409 || apiError.details?.['code'] !== 'plan_name_taken') return null;
  const id = apiError.details?.['existing_plan_id'];
  return typeof id === 'string' && id !== '' ? id : null;
}

const AUTO_PURCHASE_REQUIRES_CAP = 'auto_purchase_requires_cap';

/**
 * Save plan (create or update)
 */
export async function savePlan(e: Event): Promise<void> {
  e.preventDefault();
  await submitPlan(false);
}

/** Re-submit a create the server refused to arm, with Auto-Purchase off and everything else as the form now holds it. */
export async function savePlanAsManual(): Promise<void> {
  // On edit a retry with Auto-Purchase off could silently disarm a live plan, so only a create may do it.
  if ((document.getElementById('plan-id') as HTMLInputElement).value !== '') return;
  await submitPlan(true);
}

async function submitPlan(asManual: boolean): Promise<void> {
  // A double click or Enter+click must not send a second create (issue #1734).
  if (savingPlan) return;
  if (!asManual) clearSaveRefusal();
  if (asManual) {
    const box = document.getElementById('plan-auto-purchase') as HTMLInputElement | null;
    if (box) box.checked = false;
    syncPlanAutomation();
    schedulePlanDraftSave();
  }

  const planId = (document.getElementById('plan-id') as HTMLInputElement).value;
  // A blocked Automation card refuses Save before any field message, as the inline gate already says.
  if (planAutomationBlocks().includes(SAVINGS_PLANS_RAMP_MESSAGE)) {
    showToast({ message: SAVINGS_PLANS_RAMP_MESSAGE, kind: 'error' });
    return;
  }
  // One builder for Save and the live preview, so both read the form with the same parsers.
  const built = buildPlanRequest();
  if (!built.ok) {
    if (built.focusId) document.getElementById(built.focusId)?.focus();
    showToast({ message: built.message, kind: 'error' });
    return;
  }
  const plan = built.plan;
  const accountIds = plan.target_accounts ?? [];
  // Save is also disabled without accounts (refreshPlanSaveButtonState); the toast keeps a scripted submit loud.
  if (accountIds.length === 0) {
    showToast({
      message: 'Target accounts is required: pick at least one account before saving the ladder.',
      kind: 'error',
    });
    return;
  }

  const scheduleRequest = planScheduleRequest(planId, plan.enabled, plan.notification_days_before);
  let scheduled: ScheduleOutcome | undefined;
  savingPlan = true;
  refreshPlanSaveButtonState();
  try {
    if (planId) {
      await api.updatePlan(planId, plan as unknown as api.CreatePlanRequest);
      // Update flow: push the selected account list via the dedicated endpoint.
      // The two writes are separate requests (the owner kept the legacy Save in
      // #1057), so a failure here means the plan row is already saved.
      try {
        await api.setPlanAccounts(planId, accountIds);
      } catch (accountsError) {
        console.error('Plan saved but account update failed:', accountsError);
        showToast({
          message: `The ladder settings were saved, but the account change failed: ${(accountsError as Error).message}. Review the target accounts and save again.`,
          kind: 'error',
        });
        await loadPlans();
        return;
      }
    } else {
      const created = await api.createPlan(plan as unknown as api.CreatePlanRequest);
      if (scheduleRequest) scheduled = await scheduleCreatedPlan(created.id, scheduleRequest);
      // Create flow: backend inserted plan_accounts atomically from
      // target_accounts in the POST body (see internal/api/handler_plans.go
      // createPlan). No follow-up account-write needed.
    }

    closePlanModal();
    await loadPlans();
    if (scheduled) {
      const message = !scheduled.ok ? scheduled.message
        : asManual ? `Ladder created as a manual ladder: Auto-Purchase is off. ${scheduled.summary}` : `Ladder created and ${scheduled.summary}`;
      showToast({ message, kind: scheduled.ok ? 'success' : 'error', timeout: scheduled.ok ? 5_000 : undefined });
      return;
    }
    showToast({ message: planId ? 'Ladder updated successfully' : asManual ? 'Ladder created as a manual ladder: Auto-Purchase is off' : 'Ladder created successfully', kind: 'success', timeout: 5_000 });
  } catch (error) {
    console.error('Failed to save plan:', error);
    const err = error as ApiError;
    // The arm refusal has no error code, so it is recognised by what was asked: a 403 on an armed request, or on the retry.
    const armed = plan.enabled && plan.auto_purchase && plan.max_step_commitment !== null;
    if (err.status === 403 && (armed || asManual)) {
      showSaveRefusal(err.message, !asManual && planId === '');
      return;
    }
    if (err.status === 400 && err.details?.['code'] === AUTO_PURCHASE_REQUIRES_CAP) {
      showCapRefused();
      return;
    }
    // The old refusal and its button describe a request that is no longer the latest.
    if (asManual) clearSaveRefusal();
    const existingId = duplicatePlanId(error);
    showToast({
      message: `Failed to save ladder: ${err.message}`,
      kind: 'error',
      actions: existingId === null ? undefined : [{
        label: 'Open existing ladder',
        // Close first: it clears the Plan-from-selection snapshot, so the
        // existing plan's editor does not inherit this form's target.
        onClick: () => { closePlanModal(); void editPlan(existingId); },
      }],
    });
  } finally {
    savingPlan = false;
    refreshPlanSaveButtonState();
  }
}

// refreshPlanSaveButtonState toggles the Save button's disabled state based
// on whether at least one Target Account is selected. Universal plans (rows
// in purchase_plans with no plan_accounts row) are no longer allowed by the
// API; surfacing the failure in the disabled state is friendlier than
// letting the user fill in every other field and get rejected at submit.
export function refreshPlanSaveButtonState(): void {
  const form = document.getElementById('plan-form') as HTMLFormElement | null;
  if (!form) return;
  const submitBtn = Array.from(form.elements).find((element): element is HTMLButtonElement => element instanceof HTMLButtonElement && element.type === 'submit');
  if (!submitBtn) return;
  const hasAccounts = plansState.planSelectedAccounts.length > 0;
  const [automationBlock] = planAutomationBlocks();
  submitBtn.disabled = !hasAccounts || savingPlan || automationBlock !== undefined;
  const manualBtn = document.getElementById('plan-save-manual') as HTMLButtonElement | null;
  if (manualBtn) manualBtn.disabled = savingPlan;
  submitBtn.title = savingPlan ? 'Saving…' : !hasAccounts ? 'Select at least one Target Account to save the ladder' : automationBlock ?? '';
}

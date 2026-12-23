import * as api from '../api';
import { escapeHtml, escapeHtmlAttr } from '../utils';
import { showToast } from '../toast';
import { openModal, closeModal, modalCloseButtonHtml } from '../modal';
import { suggestedPurchaseStartDate } from '../lib/calendar-date';
import { loadPlannedPurchases } from './plannedLoad';
import { wireRangeInput } from './planRanges';
import { canAccess } from '../permissions';
import { withGlobalAutoPurchaseLink } from '../lib/global-auto-purchase-link';

export const MAX_PURCHASES = 52;
export const AUTO_PURCHASE_DISABLED_NOTICE = 'Global Auto-Purchase is off, so scheduling purchases for this ladder will be refused until it is turned on.';
// Matches details.code on the 409 from POST /api/plans/{id}/purchases (internal/api/handler_plans_purchases.go).
const AUTO_PURCHASE_DISABLED_CODE = 'auto_purchase_disabled_globally';
/** True for the 409 that POST /api/plans/{id}/purchases returns while Global Auto-Purchase is off. */
export function isAutoPurchaseDisabledError(err: { status?: number; details?: Record<string, unknown> }): boolean {
  return err.status === 409 && err.details?.['code'] === AUTO_PURCHASE_DISABLED_CODE;
}
export const AUTO_PURCHASE_OFF_REFUSAL = 'Automatic buying is off for this deployment. Global Auto-Purchase must be on before steps can be scheduled for an Auto-Purchase ladder.';

export interface AddPurchasesPlanInfo {
  autoPurchase: boolean;
  /** total_steps - current_step; unknown (NaN) leaves the cap at 52, 0 or less means nothing is left. */
  stepsLeft: number;
}

/**
 * Close purchase modal
 */
export function closePurchaseModal(): void {
  const purchaseModal = document.getElementById('purchase-modal');
  if (purchaseModal) closeModal(purchaseModal);
}

/**
 * Open modal to add planned purchases for a plan
 */
export async function openAddPurchasesModal(planId: string, planName: string, notificationDays: number, info?: AddPurchasesPlanInfo): Promise<void> {
  const noStepsLeft = !!info && Number.isInteger(info.stepsLeft) && info.stepsLeft <= 0;
  const maxCount = info && Number.isInteger(info.stepsLeft) && info.stepsLeft >= 1 ? Math.min(MAX_PURCHASES, info.stepsLeft) : MAX_PURCHASES;
  // Remove existing modal if present
  document.getElementById('add-purchases-modal')?.remove();

  const modal = document.createElement('div');
  modal.id = 'add-purchases-modal';
  modal.setAttribute('role', 'dialog');
  modal.setAttribute('aria-modal', 'true');
  modal.setAttribute('aria-labelledby', 'add-purchases-modal-title');
  modal.innerHTML = `
    <div class="modal-overlay">
      <div class="modal-content">
        <div class="modal-header">
          <h2 id="add-purchases-modal-title">Add Planned Purchases</h2>
          ${modalCloseButtonHtml('add-purchases-cancel')}
        </div>
        <p class="help-text">Schedule additional purchases for <strong>${escapeHtml(planName)}</strong></p>

        <form id="add-purchases-form">
          <input type="hidden" id="add-purchases-plan-id" value="${escapeHtmlAttr(planId)}">

          <label>Number of Purchases:
            <input type="number" id="add-purchases-count" min="1" max="${maxCount}" value="1" required>
          </label>
          <p class="help-text">How many purchase steps to schedule, at most ${maxCount}${maxCount < MAX_PURCHASES ? ' (the steps this ladder has left)' : ''} (based on the ladder's ramp schedule settings)</p>

          <label>Start Date:
            <input type="date" id="add-purchases-start-date" aria-describedby="add-purchases-date-help add-purchases-date-warning" required>
          </label>
          <p id="add-purchases-date-help" class="help-text"></p>
          <p id="add-purchases-date-warning" class="help-text" role="status"></p>

          <p id="add-purchases-auto-notice" class="help-text" role="status"></p>
          <div id="add-purchases-error" class="error-message hidden"></div>

          <div class="modal-buttons">
            <button type="button" id="add-purchases-cancel">Cancel</button>
            <button type="submit" class="primary">Add Purchases</button>
          </div>
        </form>
      </div>
    </div>
  `;
  document.body.appendChild(modal);

  const startDateInput = document.getElementById('add-purchases-start-date') as HTMLInputElement;
  const now = new Date();
  const validNotice = Number.isInteger(notificationDays) && notificationDays >= 0 && notificationDays <= 30;
  startDateInput.min = earliestStartDate(now);
  if (validNotice) {
    // The API parses date-only values at UTC midnight. The extra calendar
    // day avoids opening just before the notification/veto overlap ends.
    const suggested = suggestedPurchaseStartDate(notificationDays, now);
    startDateInput.value = suggested;
    document.getElementById('add-purchases-date-help')!.textContent = `This ladder has a ${notificationDays}-day notification window. Dates use midnight UTC; subsequent purchases follow the ladder's interval.`;
    const updateDateWarning = (): void => {
      const selected = Date.parse(`${startDateInput.value}T00:00:00Z`);
      // Mirrors the server's start_date_inside_notice_margin rule (D5 of #631):
      // a date before now + (N+1) days is refused.
      document.getElementById('add-purchases-date-warning')!.textContent = selected < Date.now() + (notificationDays + 1) * 24 * 60 * 60 * 1000
        ? `This date leaves too little notice for recommendations to attach and will be refused. Suggested start date: ${suggested}.`
        : '';
    };
    startDateInput.addEventListener('input', updateDateWarning);
    updateDateWarning();
  } else {
    const error = document.getElementById('add-purchases-error')!;
    error.textContent = 'The ladder notification window is missing or invalid. Reload the ladder before scheduling purchases.';
    error.classList.remove('hidden');
  }

  // Add event listeners
  const ctl: SubmitState = { inFlight: false, sync: () => undefined };
  document.getElementById('add-purchases-cancel')?.addEventListener('click', () => closeAddPurchasesModal(modal));
  document.getElementById('add-purchases-form')?.addEventListener('submit', (e) => {
    if (validNotice && !noStepsLeft) void handleAddPurchases(e, modal, ctl);
    else e.preventDefault();
  });
  if (noStepsLeft) {
    const error = document.getElementById('add-purchases-error')!;
    error.textContent = 'This ladder has no steps left to schedule.';
    error.classList.remove('hidden');
  }

  // Inline range validation on the count field: surfaces a
  // "Must be a whole number between 1 and 52" message under the input
  // as the user types, instead of waiting for the API call to reject
  // the value (mirrors the wireRangeInput pattern from #702/#714,
  // closes #771). The modal is built fresh on every open so no
  // data-range-wired guard is needed here.
  wireRangeInput('add-purchases-count', 1, maxCount);

  // Keep the submit button disabled while the count field is invalid.
  // Checked after every input/blur so the button reflects the live
  // validation state set by wireRangeInput above.
  const countInput = document.getElementById('add-purchases-count') as HTMLInputElement | null;
  const submitBtn = modal.querySelector<HTMLButtonElement>('button[type="submit"]');
  if (countInput && submitBtn) {
    const syncSubmitBtn = (): void => {
      submitBtn.disabled = !validNotice || noStepsLeft || countInput.getAttribute('aria-invalid') === 'true';
    };
    ctl.sync = syncSubmitBtn;
    countInput.addEventListener('input', syncSubmitBtn);
    countInput.addEventListener('blur', syncSubmitBtn);
    syncSubmitBtn();
  }

  // Engage focus trap + Escape handler. The modal element itself is
  // removed from the DOM on close (see closeAddPurchasesModal) instead
  // of just toggling .hidden, so the closeModal call there is what
  // actually triggers focus restoration to the trigger.
  openModal(modal, { onClose: () => modal.remove() });

  if (info?.autoPurchase && canAccess('view', 'config')) void showAutoPurchaseNotice(modal);
}

async function showAutoPurchaseNotice(modal: HTMLElement): Promise<void> {
  let enabled: boolean | undefined;
  try {
    enabled = (await api.getConfig()).global?.auto_purchase_enabled;
  } catch {
    return; // advisory only: the server still refuses with the same reason
  }
  if (enabled !== false || !modal.isConnected) return;
  const notice = modal.querySelector<HTMLElement>('#add-purchases-auto-notice');
  if (!notice) return;
  notice.replaceChildren(...withGlobalAutoPurchaseLink(AUTO_PURCHASE_DISABLED_NOTICE));
}

/** closeModal's onClose removes the dynamically-injected element, on every close path. */
function closeAddPurchasesModal(modal: HTMLElement): void {
  if (modal.isConnected) closeModal(modal);
}

/**
 * First accepted start date. The server parses start_date as midnight UTC and
 * requires it after now, so tomorrow (UTC) is the earliest (handler_plans.go, #50).
 */
function earliestStartDate(now: Date): string {
  return new Date(now.getTime() + 24 * 60 * 60 * 1000).toISOString().slice(0, 10);
}

/**
 * Handle form submission for adding planned purchases
 */
interface SubmitState { inFlight: boolean; sync: () => void }

async function handleAddPurchases(e: Event, modal: HTMLElement, ctl: SubmitState): Promise<void> {
  e.preventDefault();
  if (ctl.inFlight) return;
  ctl.inFlight = true;
  const errorDiv = modal.querySelector<HTMLElement>('#add-purchases-error');
  errorDiv?.classList.add('hidden');
  const submitBtn = modal.querySelector<HTMLButtonElement>('button[type="submit"]');
  if (submitBtn) submitBtn.disabled = true;

  try {
    const planId = (modal.querySelector('#add-purchases-plan-id') as HTMLInputElement).value;
    // Use Number() (not parseInt) so fractional input like "2.5" fails
    // Number.isInteger() instead of silently truncating to 2. Mirrors
    // the strict parse pattern from #471/#702 (feedback_strict_int_parse).
    const countInput = modal.querySelector('#add-purchases-count') as HTMLInputElement;
    const maxCount = Number(countInput.max);
    const rawCount = Number(countInput.value);
    if (!Number.isFinite(rawCount) || !Number.isInteger(rawCount) || rawCount < 1 || rawCount > maxCount) {
      if (errorDiv) {
        errorDiv.textContent = `Number of Purchases must be a whole number between 1 and ${maxCount}`;
        errorDiv.classList.remove('hidden');
      }
      return;
    }
    const count = rawCount;
    const startDate = (modal.querySelector('#add-purchases-start-date') as HTMLInputElement).value;
    if (startDate < earliestStartDate(new Date())) {
      if (errorDiv) {
        errorDiv.textContent = 'Start date must be in the future (after today UTC)';
        errorDiv.classList.remove('hidden');
      }
      return;
    }

    await api.createPlannedPurchases(planId, count, startDate);

    closeAddPurchasesModal(modal);
    await loadPlannedPurchases();
    showToast({ message: `Successfully scheduled ${count} purchase${count > 1 ? 's' : ''}`, kind: 'success', timeout: 5_000 });
  } catch (error) {
    const err = error as Error & { status?: number; details?: Record<string, unknown> };
    if (errorDiv) {
      if (isAutoPurchaseDisabledError(err)) {
        // The link needs view:config; without it the setting page would only show a read-only denial.
        if (canAccess('view', 'config')) errorDiv.replaceChildren(...withGlobalAutoPurchaseLink(AUTO_PURCHASE_OFF_REFUSAL));
        else errorDiv.textContent = AUTO_PURCHASE_OFF_REFUSAL;
      } else {
        errorDiv.textContent = err.message;
      }
      errorDiv.classList.remove('hidden');
    }
  } finally {
    ctl.inFlight = false;
    if (modal.isConnected) ctl.sync();
  }
}

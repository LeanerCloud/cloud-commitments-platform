import { serviceLabel } from '../lib/service-labels';
import { isSavingsPlanService } from '../lib/purchase-compatibility';
import { plansState } from './plansState';
import { refreshPlanSaveButtonState } from './planSave';
import { PRESET_RAMPS } from './planModel';
import { refreshPlanAutomationState, renderAutomationInfo } from './planAutomationInfo';
import { clearSaveRefusal } from './planSaveRefusal';

// A selection spanning several services leaves the service select on its default, so the
// name comes from the selected recommendations themselves.
function selectedServiceName(): string {
  const services = [...new Set(plansState.pendingPlanRecommendations.map((r) => r.service).filter((s): s is string => !!s))];
  if (services.length > 2) return `Mixed (${services.length} services)`;
  if (services.length > 0) return services.map((s) => serviceLabel(s)).sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' })).join(' + ');
  return serviceLabel((document.getElementById('plan-service') as HTMLSelectElement)?.value || 'EC2');
}

/**
 * Generate a plan name based on the selected ramp schedule
 */
function generatePlanName(rampSchedule: string, customStepPercent?: number, customIntervalDays?: number): string {
  const serviceName = selectedServiceName();

  switch (rampSchedule) {
    case 'immediate':
      return `${serviceName} Full Coverage Purchase`;
    case 'weekly-25pct':
      return `${serviceName} Weekly 25% Ramp-up (4 weeks)`;
    case 'monthly-10pct':
      return `${serviceName} Monthly 10% Ramp-up (10 months)`;
    case 'custom':
      if (customStepPercent && customIntervalDays) {
        // Same count as the backend (buildCustomRampSchedule) and the schedule
        // preview: whole steps only, at least one. 30% is 3 steps, not 4 (#1185).
        const totalSteps = Math.max(1, Math.floor(100 / customStepPercent));
        const intervalLabel = customIntervalDays === 7 ? 'weekly' :
                              customIntervalDays === 30 ? 'monthly' :
                              `every ${customIntervalDays} days`;
        return `${serviceName} Custom ${customStepPercent}% ${intervalLabel} (${totalSteps} step${totalSteps === 1 ? '' : 's'})`;
      }
      return `${serviceName} Custom Ramp-up Ladder`;
    default:
      return `${serviceName} Ladder`;
  }
}

// The name the form last wrote itself. The field only follows the ramp and service while it is
// empty or still shows that text, so a typed or restored name is never overwritten.
let autoPlanName = '';

/**
 * Update plan name field based on current ramp schedule selection
 */
export function updatePlanNameFromSchedule(): void {
  const planNameInput = document.getElementById('plan-name') as HTMLInputElement;
  const planIdInput = document.getElementById('plan-id') as HTMLInputElement;

  // Only auto-generate name for new plans (not editing existing ones)
  if (planIdInput?.value) return;

  const rampScheduleRadio = document.querySelector<HTMLInputElement>('input[name="ramp-schedule"]:checked');
  const rampSchedule = rampScheduleRadio?.value || 'immediate';

  let customStepPercent: number | undefined;
  let customIntervalDays: number | undefined;

  if (rampSchedule === 'custom') {
    customStepPercent = parseInt((document.getElementById('ramp-step-percent') as HTMLInputElement)?.value || '20', 10);
    customIntervalDays = parseInt((document.getElementById('ramp-interval-days') as HTMLInputElement)?.value || '7', 10);
  }

  if (planNameInput && (planNameInput.value === '' || planNameInput.value === autoPlanName)) {
    autoPlanName = generatePlanName(rampSchedule, customStepPercent, customIntervalDays);
    planNameInput.value = autoPlanName;
  }
}

/**
 * Wire live range + integer-only validation on a plan numeric input.
 *
 * Registers an `input` handler that:
 *   - reject non-integer values via the regex `^\d+$` (blocks scientific
 *     notation such as `1e+30` and decimal fractions)
 *   - show a sibling `.field-error` span when the value is out of [min, max]
 *     or non-integer, and hide it when the value is valid or the field is empty
 *   - set / clear `aria-invalid` for screen-reader accessibility
 *
 * It never rewrites the value: Save blurs the field first, so a clamp would
 * save a number the user did not type (#1534). The Save handlers refuse instead.
 *
 * Idempotent: the `data-range-wired` attribute guards against re-registering
 * duplicate listeners when the modal is closed and reopened. The error span
 * is created once on the first call and reused thereafter. Explicit `min` /
 * `max` parameters are used instead of reading HTML attributes so callers are
 * the source of truth and the helper stays self-contained.
 */
export function wireRangeInput(inputId: string, min: number, max: number): void {
  const input = document.getElementById(inputId) as HTMLInputElement | null;
  if (!input) return;

  // Idempotency guard: skip registration if already wired during a prior
  // modal open. The error span, aria-describedby, and listeners persist
  // across opens because the modal node stays in the DOM.
  if (input.dataset['rangeWired']) {
    // Re-trigger validation so stale error UI is reconciled on modal reopen.
    input.dispatchEvent(new Event('input'));
    return;
  }
  input.dataset['rangeWired'] = '1';

  const errorId = `${inputId}-range-error`;
  let errorEl = document.getElementById(errorId);
  if (!errorEl) {
    errorEl = document.createElement('small');
    errorEl.id = errorId;
    errorEl.className = 'field-error hidden';
    errorEl.setAttribute('role', 'status');
    errorEl.setAttribute('aria-live', 'polite');
    input.insertAdjacentElement('afterend', errorEl);
    const existing = input.getAttribute('aria-describedby');
    input.setAttribute(
      'aria-describedby',
      existing ? `${existing} ${errorId}` : errorId,
    );
  }
  const error = errorEl;
  const message = `Must be a whole number between ${min} and ${max}`;
  const integerPattern = /^\d+$/;

  const check = (): void => {
    const raw = input.value.trim();
    if (raw === '') {
      input.removeAttribute('aria-invalid');
      error.classList.add('hidden');
      return;
    }
    if (!integerPattern.test(raw)) {
      input.setAttribute('aria-invalid', 'true');
      error.textContent = message;
      error.classList.remove('hidden');
      return;
    }
    const parsed = parseInt(raw, 10);
    if (parsed < min || parsed > max) {
      input.setAttribute('aria-invalid', 'true');
      error.textContent = message;
      error.classList.remove('hidden');
    } else {
      input.removeAttribute('aria-invalid');
      error.classList.add('hidden');
    }
  };

  input.addEventListener('input', check);
}

/**
 * Wire live range validation on all five plan-creation number inputs.
 * Called every time the plan modal opens so validation is active for both
 * the create and edit flows.
 */
// An edit to any control the refusal was about makes it stale.
function onAutomationEdit(): void {
  clearSaveRefusal();
  syncPlanAutomation();
}

export function wirePlanRangeInputs(): void {
  wireRangeInput('plan-coverage', 0, 100);
  wireRangeInput('ramp-step-percent', 1, 100);
  wireRangeInput('ramp-interval-days', 1, 365);
  wireRangeInput('plan-notify-days', 1, 30);
  const controls: Array<HTMLElement | null> = [
    ...['plan-auto-purchase', 'plan-max-step-commitment', 'plan-enabled', 'plan-provider', 'plan-service', 'ramp-step-percent', 'ramp-interval-days', 'plan-notify-days']
      .map((id) => document.getElementById(id)),
    ...document.querySelectorAll<HTMLElement>('input[name="ramp-schedule"]'),
  ];
  for (const control of controls) {
    if (!control || control.dataset['automationWired']) continue;
    control.dataset['automationWired'] = '1';
    control.addEventListener('input', onAutomationEdit);
    control.addEventListener('change', onAutomationEdit);
  }
  syncPlanAutomation();
  void refreshPlanAutomationState();
}

export const CAP_REQUIRED_MESSAGE = 'Enter an automatic buying limit, or untick Auto-Purchase to create a manual ladder.';
export const SAVINGS_PLANS_RAMP_MESSAGE = 'Savings Plans need the Immediate ramp while Auto-Purchase is on. Choose Immediate, or untick Auto-Purchase.';

export interface RampShape { immediate: boolean; steps: number; intervalDays: number | null }

/** A whole number in [min, max] typed into an input, or null (empty, fractional, exponent, out of range). */
export function wholeNumberInput(id: string, min: number, max: number): number | null {
  const raw = (document.getElementById(id) as HTMLInputElement | null)?.value.trim() ?? '';
  if (!/^\d+$/.test(raw)) return null;
  const value = Number(raw);
  return value >= min && value <= max ? value : null;
}

/** The chosen ramp's step count (floor(100/step), as the API counts) and interval; null while a custom step percent is invalid. */
export function currentRampShape(): RampShape | null {
  const ramp = document.querySelector<HTMLInputElement>('input[name="ramp-schedule"]:checked')?.value ?? 'immediate';
  if (ramp === 'immediate') return { immediate: true, steps: 1, intervalDays: null };
  const preset = PRESET_RAMPS.find((p) => p.value === ramp);
  if (preset) return { immediate: false, steps: Math.floor(100 / preset.percent), intervalDays: preset.intervalDays };
  const percent = wholeNumberInput('ramp-step-percent', 1, 100);
  if (percent === null) return null;
  return { immediate: false, steps: Math.floor(100 / percent), intervalDays: wholeNumberInput('ramp-interval-days', 1, 365) };
}

// Mirrors the backend's CheckNoMultiStepSavingsPlans: an armed plan with more than one ramp step.
// An unreadable custom percent counts as several steps (fail closed); savePlan refuses it with the same parser.
function rampHasSeveralSteps(): boolean {
  const shape = currentRampShape();
  return shape === null || shape.steps > 1;
}

function planHasSavingsPlansService(): boolean {
  const selected = plansState.pendingPlanRecommendations.map((r) => r.service);
  if (selected.length === 0) {
    // A plan with several services leaves the select blank, so its own services decide.
    const chosen = (document.getElementById('plan-service') as HTMLSelectElement | null)?.value ?? '';
    selected.push(...(chosen === '' ? plansState.editingServices : [chosen]));
  }
  return selected.some(isSavingsPlanService);
}

/** The reasons Save is blocked by the Automation card, in display order. */
export function planAutomationBlocks(): string[] {
  const auto = document.getElementById('plan-auto-purchase') as HTMLInputElement | null;
  if (!auto?.checked) return [];
  const blocks: string[] = [];
  if ((document.getElementById('plan-max-step-commitment') as HTMLInputElement | null)?.value.trim() === '') blocks.push(CAP_REQUIRED_MESSAGE);
  const enabled = (document.getElementById('plan-enabled') as HTMLInputElement | null)?.checked ?? false;
  if (enabled && planHasSavingsPlansService() && rampHasSeveralSteps()) blocks.push(SAVINGS_PLANS_RAMP_MESSAGE);
  return blocks;
}

/** Re-derive everything that depends on the Auto-Purchase box: cap.required, the inline gates and Save. */
export function syncPlanAutomation(): void {
  const auto = document.getElementById('plan-auto-purchase') as HTMLInputElement | null;
  const cap = document.getElementById('plan-max-step-commitment') as HTMLInputElement | null;
  if (cap && auto) cap.required = auto.checked;
  const blocks = planAutomationBlocks();
  for (const [id, message] of [['plan-cap-gate', CAP_REQUIRED_MESSAGE], ['plan-sp-gate', SAVINGS_PLANS_RAMP_MESSAGE]] as const) {
    const el = document.getElementById(id);
    if (!el) continue;
    const blocked = blocks.includes(message);
    el.textContent = blocked ? message : '';
    el.classList.toggle('hidden', !blocked);
  }
  renderAutomationInfo();
  refreshPlanSaveButtonState();
}

export function parsePlanStepCap(raw: string, automatic: boolean): number | null {
  if (raw === '') {
    if (automatic) throw new Error(CAP_REQUIRED_MESSAGE);
    return null;
  }
  const value = Number(raw);
  const [whole = '', fraction = ''] = raw.split('.');
  const normalized = `${whole.replace(/^0+(?=\d)/, '')}.${fraction.padEnd(2, '0')}`;
  const [wireWhole = '', wireFraction = ''] = String(value).split('.');
  const wireAmount = `${wireWhole}.${wireFraction.padEnd(2, '0')}`;
  // Match the backend's decimal-text validation without multiplying binary floats by 100.
  if (!/^\d+(?:\.\d{1,2})?$/.test(raw) || !Number.isFinite(value) || value < 0.01 || value > 1e15 || wireAmount !== normalized) {
    throw new Error('Maximum commitment per step must be an exact amount from 0.01 to 1000000000000000 with at most two decimal places');
  }
  return value;
}

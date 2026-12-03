import * as api from '../api';
import { canAccess } from '../permissions';
import { firstStepDates, stepsAreCompressed, type RampTiming } from '../lib/plan-step-dates';
import { formatCurrency, formatDate } from '../utils';
import { plansState } from './plansState';
import { currentRampShape, parsePlanStepCap, planAutomationBlocks, wholeNumberInput } from './planRanges';

type GlobalState =
  | { kind: 'loading' }
  | { kind: 'no-access' }
  | { kind: 'error' }
  | { kind: 'known'; on: boolean; fourEyes: boolean; delayHours: number };

let globalState: GlobalState = { kind: 'loading' };

const el = (id: string): HTMLElement | null => document.getElementById(id);

function setLine(id: string, text: string): void {
  const line = el(id);
  if (!line) return;
  // A live region announces a rewrite even when the text is the same, so write only on change.
  if (line.textContent !== text) line.textContent = text;
  line.classList.toggle('hidden', text === '');
}

function globalText(): string {
  switch (globalState.kind) {
    case 'loading': return '';
    case 'no-access': return 'Global Auto-Purchase state is unavailable to you; the plan saves either way.';
    case 'error': return 'Global Auto-Purchase state could not be loaded; the plan saves either way.';
    case 'known': return globalState.on
      ? 'Global Auto-Purchase is on.'
      : 'Global Auto-Purchase is off. The plan will save, but no step runs automatically until an admin turns it on in Settings.';
  }
}

function fourEyesText(): string {
  if (globalState.kind !== 'known' || !globalState.fourEyes) return '';
  const delay = globalState.delayHours > 0 ? `, plus the purchase delay after approval (${globalState.delayHours} hours)` : '';
  return `Each step still waits for a second approver (4-eyes approval is on)${delay}.`;
}

function capUsd(): number | null {
  try {
    return parsePlanStepCap((el('plan-max-step-commitment') as HTMLInputElement | null)?.value.trim() ?? '', true);
  } catch {
    return null;
  }
}

function dayLabel(days: number): string {
  return `${days} day${days === 1 ? '' : 's'}`;
}

interface SummaryTexts { summary: string; warning: string; showsDates: boolean }

function summaryTexts(cap: number): SummaryTexts {
  const limit = formatCurrency(cap, '$', Number.isInteger(cap) ? 0 : 2);
  const off = globalState.kind === 'known' && !globalState.on;
  const unknown = globalState.kind === 'no-access' || globalState.kind === 'error';
  if (off) return { summary: `Nothing buys automatically while the global switch is off. Once it is on, this plan buys up to ${limit} per step.`, warning: '', showsDates: false };
  const lead = `Will buy automatically up to ${limit} per step${unknown ? ' if the global switch is on' : ''}.`;
  const notice = wholeNumberInput('plan-notify-days', 1, 30);
  const shape = currentRampShape();
  const editing = (el('plan-id') as HTMLInputElement | null)?.value !== '';
  // An edit keeps the saved schedule unless the ramp changed, which only the server knows.
  if (editing || notice === null || shape === null || (!shape.immediate && shape.intervalDays === null)) return { summary: lead, warning: '', showsDates: false };
  const timing: RampTiming = { immediate: shape.immediate, intervalDays: shape.intervalDays ?? 0, steps: shape.steps };
  const dates = firstStepDates(timing, notice);
  const summary = `${lead} First purchase on or after ${formatDate(dates.first)} (UTC), after a ${notice}-day notice.`;
  if (dates.second === null || dates.gapDays === null || !stepsAreCompressed(timing, dates)) return { summary, warning: '', showsDates: true };
  return {
    summary,
    warning: `Steps 1 and 2 buy only ${dayLabel(dates.gapDays)} apart (${formatDate(dates.first)}, ${formatDate(dates.second)}) because of a known scheduling issue; untick Auto-Purchase or use the Immediate ramp to avoid it.`,
    showsDates: true,
  };
}

/** Re-render the informational lines and the armed summary from the form and the loaded global config. */
export function renderAutomationInfo(): void {
  const ticked = (el('plan-auto-purchase') as HTMLInputElement | null)?.checked ?? false;
  setLine('plan-auto-purchase-state', globalText());
  el('plan-auto-purchase-state')?.classList.toggle('plan-info-warn', globalState.kind === 'known' && !globalState.on);
  setLine('plan-four-eyes-state', ticked ? fourEyesText() : '');
  const enabled = (el('plan-enabled') as HTMLInputElement | null)?.checked ?? false;
  const cap = ticked && enabled && planAutomationBlocks().length === 0 ? capUsd() : null;
  const { summary, warning, showsDates } = cap === null ? { summary: '', warning: '', showsDates: false } : summaryTexts(cap);
  // Until the preview panel shows the scheduler's dates (F8b), its own dates would contradict these: hide them.
  el('plan-modal')?.classList.toggle('plan-footer-has-dates', showsDates);
  setLine('plan-armed-summary-text', summary);
  setLine('plan-armed-warning', warning);
  el('plan-armed-summary')?.classList.toggle('hidden', summary === '');
}

export async function refreshPlanAutomationState(): Promise<void> {
  const request = ++plansState.planAutomationRead;
  globalState = { kind: 'loading' };
  renderAutomationInfo();
  if (!canAccess('view', 'config')) {
    globalState = { kind: 'no-access' };
    renderAutomationInfo();
    return;
  }
  try {
    const config = await api.getConfig();
    if (request !== plansState.planAutomationRead) return;
    const global = config.global;
    globalState = typeof global?.auto_purchase_enabled === 'boolean'
      ? { kind: 'known', on: global.auto_purchase_enabled, fourEyes: global.require_different_approver === true, delayHours: global.purchase_delay_hours ?? 0 }
      : { kind: 'error' };
  } catch {
    if (request !== plansState.planAutomationRead) return;
    globalState = { kind: 'error' };
  }
  renderAutomationInfo();
}

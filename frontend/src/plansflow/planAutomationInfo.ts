import * as api from '../api';
import { canAccess } from '../permissions';
import { firstStepDates, stepsAreCompressed, type RampTiming } from '../lib/plan-step-dates';
import { formatCurrency, formatDate } from '../utils';
import type { PlanPreviewResponse } from '../api/types-plans-history';
import type { PlanPreviewState } from '../plan-preview-data';
import { planPreviewBuyingSteps, planPreviewMoneyAvailable } from '../plan-preview-chart';
import { withGlobalAutoPurchaseLink } from '../lib/global-auto-purchase-link';
import { plansState } from './plansState';
import { currentRampShape, parsePlanStepCap, planAutomationBlocks, wholeNumberInput } from './planRanges';

type GlobalState =
  | { kind: 'loading' }
  | { kind: 'no-access' }
  | { kind: 'error' }
  | { kind: 'known'; on: boolean; fourEyes: boolean; delayHours: number };

let globalState: GlobalState = { kind: 'loading' };
// The last priced preview (status ok), or null: its dates and amounts feed the summary and two info lines.
let previewed: PlanPreviewResponse | null = null;

const el = (id: string): HTMLElement | null => document.getElementById(id);

function setLine(id: string, text: string, link = false): void {
  const line = el(id);
  if (!line) return;
  // A live region announces a rewrite even when the text is the same, so write only on change.
  if (line.textContent !== text || (line.querySelector('a') !== null) !== link) {
    line.replaceChildren(...(link ? withGlobalAutoPurchaseLink(text) : [text]));
  }
  line.classList.toggle('hidden', text === '');
}

function globalText(): string {
  switch (globalState.kind) {
    case 'loading': return '';
    case 'no-access': return 'Global Auto-Purchase state is unavailable to you; the ladder saves either way.';
    case 'error': return 'Global Auto-Purchase state could not be loaded; the ladder saves either way.';
    case 'known': return globalState.on
      ? 'Global Auto-Purchase is on.'
      : 'Global Auto-Purchase is off. The ladder will save, but no step runs automatically until an admin turns it on.';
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

/** Called by the preview panel on every state; only a priced preview is kept, and a pending one drops it (its dates may be stale). */
export function setPlanPreviewState(state: PlanPreviewState | null): void {
  previewed = state?.kind === 'ok' && planPreviewMoneyAvailable(state.response) ? state.response : null;
  renderAutomationInfo();
}

const DAY_MS = 86_400_000;
const daysBetween = (from: string, to: string): number => Math.round((Date.parse(`${to}T00:00:00Z`) - Date.parse(`${from}T00:00:00Z`)) / DAY_MS);

function dayLabel(days: number): string {
  return `${days} day${days === 1 ? '' : 's'}`;
}

interface SummaryTexts { summary: string; warning: string }

function summaryTexts(cap: number): SummaryTexts {
  const limit = formatCurrency(cap, '$', Number.isInteger(cap) ? 0 : 2);
  const off = globalState.kind === 'known' && !globalState.on;
  const unknown = globalState.kind === 'no-access' || globalState.kind === 'error';
  if (off) return { summary: `Nothing buys automatically while Global Auto-Purchase is off. Once it is on, this ladder buys up to ${limit} per step.`, warning: '' };
  const lead = `Will buy automatically up to ${limit} per step${unknown ? ' if Global Auto-Purchase is on' : ''}.`;
  const notice = wholeNumberInput('plan-notify-days', 1, 30);
  const shape = currentRampShape();
  const editing = (el('plan-id') as HTMLInputElement | null)?.value !== '';
  // An edit keeps the saved schedule unless the ramp changed, which only the server knows.
  if (editing || notice === null || shape === null || (!shape.immediate && shape.intervalDays === null)) return { summary: lead, warning: '' };
  const timing: RampTiming = { immediate: shape.immediate, intervalDays: shape.intervalDays ?? 0, steps: shape.steps };
  // The preview's dates are the ones the panel charts, so the footer quotes them; without one, the same rule runs here.
  const first = previewed?.steps[0]?.date;
  const second = previewed?.steps[1]?.date ?? null;
  const dates = first === undefined ? firstStepDates(timing, notice)
    : { first, second, gapDays: second === null ? null : daysBetween(first, second) };
  // The first step can buy nothing, so quote the first step that does; with none, there is no purchase date to quote.
  const buying = previewed === null ? null : planPreviewBuyingSteps(previewed);
  if (buying !== null && buying.length === 0) return { summary: `${lead} No step in this preview buys anything.`, warning: '' };
  const firstBuy = buying?.[0]?.date;
  const summary = `${lead} First purchase on or after ${formatDate(firstBuy ?? dates.first)} (UTC), after a ${notice}-day notice.`;
  // A delayed step 1 or 2 that buys nothing makes the gap between them irrelevant.
  const idle = previewed?.steps.slice(0, 2).some(step => step.no_purchase_reason) ?? false;
  if (idle || dates.second === null || dates.gapDays === null || !stepsAreCompressed(timing, dates)) return { summary, warning: '' };
  return {
    summary,
    warning: `Steps 1 and 2 buy only ${dayLabel(dates.gapDays)} apart (${formatDate(dates.first)}, ${formatDate(dates.second)}) because step 1 is delayed.`,
  };
}

const usdAmount = (value: number): string => formatCurrency(value, '$', Number.isInteger(value) ? 0 : 2);

/** The informational lines the priced preview adds: a step above the limit, and a currency the USD limit cannot judge. */
function previewGateTexts(ticked: boolean): [string, string] {
  if (!ticked || previewed === null) return ['', ''];
  if (previewed.currency !== 'USD') {
    return ['', `These recommendations are priced in ${previewed.currency}; the USD limit cannot be checked, so no step will be bought automatically.`];
  }
  const cap = capUsd();
  const over = cap === null ? undefined : previewed.steps.find(step => step.step_commitment_total !== null && step.step_commitment_total > cap);
  return [over?.step_commitment_total == null ? '' : `Step ${over.step} commits ${usdAmount(over.step_commitment_total)}, above the limit, so it will not be bought automatically.`, ''];
}

/** Re-render the informational lines and the armed summary from the form and the loaded global config. */
export function renderAutomationInfo(): void {
  const ticked = (el('plan-auto-purchase') as HTMLInputElement | null)?.checked ?? false;
  const off = globalState.kind === 'known' && !globalState.on;
  setLine('plan-auto-purchase-state', globalText(), off);
  el('plan-auto-purchase-state')?.classList.toggle('plan-info-warn', off);
  setLine('plan-four-eyes-state', ticked ? fourEyesText() : '');
  const enabled = (el('plan-enabled') as HTMLInputElement | null)?.checked ?? false;
  const cap = ticked && enabled && planAutomationBlocks().length === 0 ? capUsd() : null;
  const { summary, warning } = cap === null ? { summary: '', warning: '' } : summaryTexts(cap);
  const [overCap, currency] = previewGateTexts(ticked);
  setLine('plan-preview-cap-state', overCap);
  setLine('plan-preview-currency-state', currency);
  setLine('plan-armed-summary-text', summary, off);
  setLine('plan-armed-warning', warning);
  el('plan-armed-summary')?.classList.toggle('hidden', summary === '');
}

/** keepCurrent leaves the shown state in place until the read lands, so live regions announce only a real change. */
export async function refreshPlanAutomationState(opts: { keepCurrent?: boolean } = {}): Promise<void> {
  const request = ++plansState.planAutomationRead;
  if (!opts.keepCurrent) {
    globalState = { kind: 'loading' };
    renderAutomationInfo();
  }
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

/** The switch is flipped in another tab, so re-read it when the user comes back to an open ladder modal. */
export function refreshAutomationStateOnReturn(): void {
  if (document.visibilityState !== 'visible') return;
  const modal = el('plan-modal');
  if (!modal || modal.classList.contains('hidden')) return;
  void refreshPlanAutomationState({ keepCurrent: true });
}

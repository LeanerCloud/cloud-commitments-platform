/**
 * Renders a plan preview state into the editor panel's preview area: tiles, legend, chart and table when
 * the amounts are priced, otherwise one reason sentence. No fetching and no form access.
 */
import type { PlanPreviewResponse } from './api/types-plans-history';
import type { PlanPreviewState } from './plan-preview-data';
import { renderPlanPreviewChart, type PlanPreviewChartHandle } from './plan-preview-chart';
import { renderPlanPreviewTiles } from './plan-preview-tiles';

export const ESTIMATE_NOTE = 'Estimated from current recommendations; each step is sized when it runs. Dates assume each step completes on its date.';
const PREFIX = 'Amount unavailable: ';

const STATUS_REASONS: Record<Exclude<PlanPreviewResponse['amount_status'], 'ok'>, string> = {
  no_recommendations: `${PREFIX}no current recommendations match this provider, service, term, payment and these accounts.`,
  nothing_to_buy: 'Nothing to buy: at this coverage target every recommendation rounds to zero units.',
  incomplete_pricing: `${PREFIX}some matching recommendations have no on-demand price.`,
  mixed_currency: `${PREFIX}the matching recommendations are priced in more than one currency.`,
  unknown_currency: `${PREFIX}some matching recommendations have no known currency.`,
  unsupported: `${PREFIX}this ladder's settings cannot be priced from recommendations.`,
};

const IDLE_REASONS = {
  no_permission: `${PREFIX}you need permission to view recommendations.`,
  no_accounts: 'Select an account to see amounts.',
  in_progress: 'Amounts are not shown for a ladder already in progress.',
  // The form's own message already says what is missing.
  incomplete: '',
} as const;

const LOADING = 'Loading amounts...';
const UNAVAILABLE = 'Amount unavailable right now.';

/** The sentence shown instead of the chart, or null while the chart shows (or a request is pending). */
export function planPreviewReason(state: PlanPreviewState): string | null {
  switch (state.kind) {
    case 'loading': return null;
    case 'idle': return IDLE_REASONS[state.reason];
    case 'fallback':
      if (state.reason === 'rate_limited') return 'Too many preview requests; amounts will return in a minute.';
      if (state.reason === 'unsupported') return STATUS_REASONS.unsupported;
      return UNAVAILABLE;
    // An unknown status from a newer or broken server is unavailable, never a blank panel.
    case 'ok': return state.response.amount_status === 'ok' ? null : (STATUS_REASONS[state.response.amount_status] ?? UNAVAILABLE);
  }
}

export interface PlanPreviewViewParts { tiles: HTMLElement; legend: HTMLElement; canvas: HTMLCanvasElement; reason: HTMLElement; note: HTMLElement }

export interface PlanPreviewView {
  /** Returns true when the priced chart is showing, so the caller hides the coverage-only staircase. */
  render(state: PlanPreviewState, targetCoverage: number): boolean;
  destroy(): void;
}

export function createPlanPreviewView(parts: PlanPreviewViewParts): PlanPreviewView {
  let handle: PlanPreviewChartHandle | null = null;
  let showing = false;
  const clear = (): void => {
    handle?.destroy();
    handle = null;
    parts.tiles.textContent = '';
    parts.legend.textContent = '';
    parts.note.textContent = '';
  };
  return {
    render(state, targetCoverage) {
      // A pending request keeps a chart already on screen; with no chart it
      // says so, instead of leaving a stale "Select an account" prompt up.
      if (state.kind === 'loading') {
        if (!showing) {
          parts.reason.textContent = LOADING;
          parts.reason.hidden = false;
        }
        return showing;
      }
      const reason = planPreviewReason(state);
      parts.reason.textContent = reason ?? '';
      parts.reason.hidden = !reason;
      if (state.kind === 'ok' && reason === null) {
        handle = renderPlanPreviewChart(parts.canvas, parts.legend, state.response, targetCoverage);
        if (handle.moneyAvailable) {
          renderPlanPreviewTiles(parts.tiles, state.response);
          parts.note.textContent = `${ESTIMATE_NOTE} ${state.response.note}`.trim();
          showing = true;
          return true;
        }
        // An ok status with a missing money field is a server fault: say so rather than draw zeros.
        parts.reason.textContent = UNAVAILABLE;
        parts.reason.hidden = false;
      }
      clear();
      showing = false;
      return false;
    },
    destroy() {
      clear();
      showing = false;
    },
  };
}

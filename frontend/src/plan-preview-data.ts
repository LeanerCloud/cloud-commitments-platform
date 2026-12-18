/**
 * Fetches the server-side plan preview for the live plan form. No DOM: the
 * panel owns rendering and falls back to the coverage-only staircase whenever
 * the state is not `ok`.
 *
 * Usage: create one controller per open plan modal, call `trigger()` on every
 * relevant form change and `destroy()` when the modal closes.
 */
import { previewPlan } from './api/plans';
import type { PlanPreviewRequest, PlanPreviewResponse } from './api/types-plans-history';

// Long enough to collapse typing in the coverage and step inputs into one
// request, short enough that the chart still feels live; the endpoint is
// rate limited at 60/min per user.
export const PREVIEW_DEBOUNCE_MS = 300;
// Used when a 429 carries no usable Retry-After.
export const PREVIEW_DEFAULT_RETRY_SECONDS = 60;
// Dispatched on `document` when the selected accounts change, so a preview reprices without a field event.
export const PLAN_ACCOUNTS_CHANGED = 'plan-accounts-changed';

export type PlanPreviewIdleReason = 'no_permission' | 'no_accounts' | 'in_progress' | 'incomplete';

// A reply for the previous form can still show as ok until the debounce fires (at most PREVIEW_DEBOUNCE_MS).
export type PlanPreviewState =
  | { kind: 'idle'; reason: PlanPreviewIdleReason }
  | { kind: 'loading' }
  | { kind: 'ok'; response: PlanPreviewResponse }
  | { kind: 'fallback'; reason: 'unavailable' }
  | { kind: 'fallback'; reason: 'rate_limited'; retryAfterSeconds: number }
  | { kind: 'fallback'; reason: 'unsupported'; response: PlanPreviewResponse };

export interface PlanPreviewControllerOptions {
  /** Request body from the current form, or null when the form cannot produce one. */
  buildBody: () => PlanPreviewRequest | null;
  /** True when the user may view recommendations (the endpoint's permission). */
  canPreview: () => boolean;
  /** True for an edit of a plan with CurrentStep > 0: no request. */
  isInProgress: () => boolean;
  /** Called on every state change. Exceptions thrown here are contained. */
  onState: (state: PlanPreviewState) => void;
}

export interface PlanPreviewController {
  trigger(): void;
  destroy(): void;
}

const WARN_MESSAGE = 'plan preview: unexpected error, using the coverage-only view';

function isComplete(body: PlanPreviewRequest): boolean {
  if (!body.ramp_schedule) return false;
  if (body.groups?.length) {
    // A plan from selected recommendations carries its service fields per group.
    if (!body.groups.every(g => g.provider && g.service && (g.coverage ?? 0) > 0)) return false;
  } else if (!body.plan_id) {
    // plan_id: the server owns the services of the stored ladder.
    if (!body.provider || !body.service) return false;
    if (!(body.term && body.term > 0)) return false;
    if (!(body.target_coverage && body.target_coverage > 0)) return false;
  }
  if (body.ramp_schedule === 'custom') {
    const step = body.custom_step_percent ?? 0;
    const days = body.custom_interval_days ?? 0;
    return step >= 1 && step <= 100 && days >= 1 && days <= 365;
  }
  return true;
}

export function createPlanPreviewController(opts: PlanPreviewControllerOptions): PlanPreviewController {
  let debounceTimer: ReturnType<typeof setTimeout> | undefined;
  let resumeTimer: ReturnType<typeof setTimeout> | undefined;
  let inflight: AbortController | undefined;
  let token = 0;
  let destroyed = false;
  let paused: PlanPreviewState | undefined;
  let warned = false;

  const warnOnce = (): void => {
    if (warned) return;
    warned = true;
    console.warn(WARN_MESSAGE);
  };

  const emit = (state: PlanPreviewState): void => {
    try {
      opts.onState(state);
    } catch {
      warnOnce();
    }
  };

  const cancelRequest = (): void => {
    token++;
    inflight?.abort();
    inflight = undefined;
  };

  // Returns the body to send, or emits idle and returns null.
  const gate = (): PlanPreviewRequest | null => {
    const idle = (reason: PlanPreviewIdleReason): null => {
      cancelRequest();
      emit({ kind: 'idle', reason });
      return null;
    };
    if (!opts.canPreview()) return idle('no_permission');
    if (opts.isInProgress()) return idle('in_progress');
    const body = opts.buildBody();
    if (!body) return idle('incomplete');
    if (!body.target_accounts?.length) return idle('no_accounts');
    if (!isComplete(body)) return idle('incomplete');
    return body;
  };

  const fetchPreview = (body: PlanPreviewRequest): void => {
    cancelRequest();
    const mine = token;
    const ctl = new AbortController();
    inflight = ctl;
    emit({ kind: 'loading' });
    previewPlan(body, ctl.signal).then(
      response => {
        if (mine !== token) return;
        inflight = undefined;
        try {
          if (!response || typeof response !== 'object') throw new Error('empty preview body');
          emit(response.amount_status === 'unsupported'
            ? { kind: 'fallback', reason: 'unsupported', response }
            : { kind: 'ok', response });
        } catch {
          warnOnce();
          emit({ kind: 'fallback', reason: 'unavailable' });
        }
      },
      (err: unknown) => {
        if (mine !== token) return;
        inflight = undefined;
        const e = err as { status?: unknown; retryAfterSeconds?: unknown } | null;
        const status = e && typeof e.status === 'number' ? e.status : undefined;
        if (status === 429) {
          const secs = typeof e?.retryAfterSeconds === 'number' && e.retryAfterSeconds > 0
            ? e.retryAfterSeconds : PREVIEW_DEFAULT_RETRY_SECONDS;
          pause({ kind: 'fallback', reason: 'rate_limited', retryAfterSeconds: secs }, secs);
          return;
        }
        // 403 also covers grant constraints that canPreview cannot see.
        if (status === 403) {
          emit({ kind: 'idle', reason: 'no_permission' });
          return;
        }
        // 400/409 mean the client body and the server disagree; 401, 404, 0 and 5xx are expected.
        if (status === undefined || status === 400 || status === 409) warnOnce();
        emit({ kind: 'fallback', reason: 'unavailable' });
      }
    );
  };

  const run = (): void => {
    if (paused) return;
    const body = gate();
    if (body) fetchPreview(body);
  };

  // No request can start while paused, so at most one resume timer exists; it sends one request with the latest form.
  const pause = (state: PlanPreviewState, seconds: number): void => {
    clearTimeout(debounceTimer);
    debounceTimer = undefined;
    clearTimeout(resumeTimer);
    paused = state;
    emit(state);
    resumeTimer = setTimeout(() => {
      resumeTimer = undefined;
      paused = undefined;
      run();
    }, seconds * 1000);
  };

  return {
    trigger(): void {
      if (destroyed) return;
      clearTimeout(debounceTimer);
      debounceTimer = undefined;
      if (!gate()) return;
      if (paused) {
        emit(paused);
        return;
      }
      debounceTimer = setTimeout(() => {
        debounceTimer = undefined;
        run();
      }, PREVIEW_DEBOUNCE_MS);
    },
    destroy(): void {
      destroyed = true;
      clearTimeout(debounceTimer);
      clearTimeout(resumeTimer);
      cancelRequest();
    }
  };
}

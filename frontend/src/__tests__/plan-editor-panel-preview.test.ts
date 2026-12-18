// The editor panel's live preview: states from the controller drive tiles, chart and reasons.
import { mountPlanEditorPanel } from '../plan-editor-panel';
import { PLAN_ACCOUNTS_CHANGED, PREVIEW_DEBOUNCE_MS } from '../plan-preview-data';
import { previewPlan } from '../api/plans';
import { renderPlanPreviewChart } from '../plan-preview-chart';
import type { PlanPreviewRequest, PlanPreviewResponse } from '../api/types-plans-history';
import { okResponse } from './mocks/planPreviewFixture';

jest.mock('../api/plans', () => ({ previewPlan: jest.fn() }));
jest.mock('../plan-preview-chart', () => ({ ...jest.requireActual('../plan-preview-chart'), renderPlanPreviewChart: jest.fn() }));

const BODY: PlanPreviewRequest = { provider: 'aws', service: 'ec2', term: 1, target_coverage: 80, ramp_schedule: 'weekly-25pct', notification_days_before: 3, target_accounts: ['a1'] };
const unpriced = (status: PlanPreviewResponse['amount_status']): PlanPreviewResponse => ({
  ...okResponse, amount_status: status, baseline_on_demand_monthly: null,
  steps: okResponse.steps.map(s => ({ ...s, achieved_percent: null, monthly_savings: null, on_demand_monthly: null, commitment_monthly: null, upfront: null })),
});

let host: HTMLElement, form: HTMLFormElement, dispose: () => void;
let allowed: boolean, inProgress: boolean, body: PlanPreviewRequest | null;
const onState = jest.fn();
const handle = { moneyAvailable: true, destroy: jest.fn() };
const q = <T extends HTMLElement>(key: string): T => host.querySelector<T>(`[data-editor="${key}"]`)!;
const settle = async (): Promise<void> => { jest.advanceTimersByTime(PREVIEW_DEBOUNCE_MS); await Promise.resolve(); await Promise.resolve(); };
const edit = (id: string, value: string): void => {
  const input = form.querySelector<HTMLInputElement>(`#${id}`)!;
  input.value = value; input.dispatchEvent(new Event('input', { bubbles: true })); input.dispatchEvent(new Event('change', { bubbles: true }));
};
const mount = async (): Promise<void> => {
  dispose = mountPlanEditorPanel(host, form, { preview: { buildBody: () => body, canPreview: () => allowed, isInProgress: () => inProgress, onState } });
  await settle();
};

beforeEach(() => {
  jest.useFakeTimers({ now: new Date('2026-12-03T10:30:00Z') });
  jest.clearAllMocks();
  (renderPlanPreviewChart as jest.Mock).mockReturnValue(handle);
  (previewPlan as jest.Mock).mockResolvedValue(okResponse);
  allowed = true; inProgress = false; body = BODY;
  document.body.innerHTML = `<div class="modal"><div class="plan-editor-layout"><section hidden></section><form>
    <input id="plan-name" value="Compute"><input name="ramp-schedule" type="radio" value="weekly-25pct" checked>
    <input id="plan-coverage" value="80"><input id="ramp-step-percent" value="25"><input id="ramp-interval-days" value="7">
    <input id="plan-notify-days" value="3"><input id="plan-term" value="1"><input id="plan-payment" value="monthly"></form></div></div>`;
  form = document.querySelector('form')!; host = document.querySelector('section')!;
});
afterEach(() => { dispose?.(); jest.useRealTimers(); });

describe('loading preview', () => {
  it('says amounts are loading in the reason and the live region, never the select-an-account prompt', async () => {
    (previewPlan as jest.Mock).mockReturnValue(new Promise(() => {}));
    await mount();
    expect(q('reason').hidden).toBe(false);
    expect(q('reason').textContent).toBe('Loading amounts...');
    expect(q('status').textContent).toBe('Loading amounts...');
    expect(q('preview').hidden).toBe(true);
  });

  it('replaces a showing chart with the loading text while the next request is pending', async () => {
    await mount();
    expect(q('preview').hidden).toBe(false);
    (previewPlan as jest.Mock).mockReturnValue(new Promise(() => {}));
    edit('plan-coverage', '70');
    document.dispatchEvent(new Event(PLAN_ACCOUNTS_CHANGED));
    expect(q('preview').hidden).toBe(true);
    expect(q('reason').textContent).toBe('Loading amounts...');
    expect(q('status').textContent).toBe('Loading amounts...');
  });
});

describe('priced preview', () => {
  it('shows tiles, legend host, chart and the estimate note, and hides the second date set', async () => {
    await mount();
    expect(renderPlanPreviewChart).toHaveBeenCalledWith(q('chart'), q('legend'), okResponse, 80);
    expect(q('preview').hidden).toBe(false);
    expect(q('tiles').querySelectorAll('[data-kpi]').length).toBeGreaterThan(0);
    expect(q('estimate').textContent).toContain('Estimated from current recommendations; each step is sized when it runs. Dates assume each step completes on its date.');
    expect(q('estimate').textContent).toContain(okResponse.note);
    expect(host.querySelector('.editor-draft-notice')!.textContent).toBe('UTC, estimate, not scheduled.');
    expect(q('reason').hidden).toBe(true);
    expect(host.querySelector<HTMLElement>('.schedule-preview-scroll')!.hidden).toBe(true);
    expect(q('summary').hidden).toBe(true);
    expect(q('status').textContent).toBe('Preview: 4 steps, first purchase Dec 9, 2026 (UTC).');
  });

  it('quotes the first step that buys in the live status, not the first step date', async () => {
    const steps = okResponse.steps.map((s, i) => (i < 2 ? { ...s, no_purchase_reason: 'target_met' as const } : s));
    (previewPlan as jest.Mock).mockResolvedValue({ ...okResponse, steps });
    await mount();
    expect(q('status').textContent).toBe(`Preview: 2 of 4 steps buy, first purchase Dec 23, 2026 (UTC).`);
  });

  it('says when no step buys anything', async () => {
    const steps = okResponse.steps.map(s => ({ ...s, no_purchase_reason: 'target_met' as const }));
    (previewPlan as jest.Mock).mockResolvedValue({ ...okResponse, steps });
    await mount();
    expect(q('status').textContent).toBe('Preview: 4 steps, none buys anything.');
  });

  it('reads naturally for a one-step preview that buys nothing', async () => {
    (previewPlan as jest.Mock).mockResolvedValue({ ...okResponse, steps: [{ ...okResponse.steps[0]!, no_purchase_reason: 'target_met' as const }] });
    await mount();
    expect(q('status').textContent).toBe('Preview: 1 step, it buys nothing.');
  });

  it('announces the reason when no amounts show', async () => {
    body = { ...BODY, target_accounts: [] };
    await mount();
    expect(q('status').textContent).toBe('Select an account to see amounts.');
  });

  it('swaps the priced block for the staircase at once on an edit, so only one first-purchase date is on screen', async () => {
    await mount();
    onState.mockClear();
    let answer: (r: PlanPreviewResponse) => void = () => undefined;
    (previewPlan as jest.Mock).mockReturnValue(new Promise<PlanPreviewResponse>(resolve => { answer = resolve; }));
    edit('plan-notify-days', '10');
    expect(onState).toHaveBeenCalledWith({ kind: 'loading' });
    expect(q('preview').hidden).toBe(true);
    expect(host.querySelector<HTMLElement>('.schedule-preview-scroll')!.hidden).toBe(false);
    expect(q('summary').textContent).toBe('Target 80% in 4 steps, 2026-12-13 to 2027-01-12 (UTC)');
    expect(q('tiles').closest('[hidden]')).not.toBeNull();
    jest.advanceTimersByTime(PREVIEW_DEBOUNCE_MS);
    expect(q('preview').hidden).toBe(true);
    answer({ ...okResponse, steps: okResponse.steps.map((s, i) => ({ ...s, date: `2026-12-${13 + i * 5}` })) });
    await Promise.resolve(); await Promise.resolve();
    expect(q('preview').hidden).toBe(false);
    expect(host.querySelector<HTMLElement>('.schedule-preview-scroll')!.hidden).toBe(true);
  });

  it.each([
    ['a failure', () => Promise.reject({ status: 503 }), 'Amount unavailable right now.'],
    ['a rate limit', () => Promise.reject({ status: 429, retryAfterSeconds: 30 }), 'Too many preview requests; amounts will return in a minute.'],
  ])('%s after an edit ends on the reason and the staircase, never the old chart', async (_name, reply, text) => {
    await mount();
    (previewPlan as jest.Mock).mockImplementation(reply);
    edit('plan-notify-days', '10');
    await settle();
    expect(q('preview').hidden).toBe(true);
    expect(q('reason').textContent).toBe(text);
    expect(host.querySelector<HTMLElement>('.schedule-preview-scroll')!.hidden).toBe(false);
  });

  it('keeps the priced block through edits to fields the preview ignores', async () => {
    form.insertAdjacentHTML('beforeend', '<input id="plan-max-step-commitment">');
    await mount();
    edit('plan-max-step-commitment', '5000');
    expect(q('preview').hidden).toBe(false);
    expect(q('status').textContent).toBe('Preview: 4 steps, first purchase Dec 9, 2026 (UTC).');
  });

  it.each([
    ['no_recommendations', 'Amount unavailable: no current recommendations match this provider, service, term, payment and these accounts.'],
    ['incomplete_pricing', 'Amount unavailable: some matching recommendations have no on-demand price.'],
    ['mixed_currency', 'Amount unavailable: the matching recommendations are priced in more than one currency.'],
    ['unknown_currency', 'Amount unavailable: some matching recommendations have no known currency.'],
    ['unsupported', "Amount unavailable: this ladder's settings cannot be priced from recommendations."],
    ['nothing_to_buy', 'Nothing to buy: at this coverage target every recommendation rounds to zero units.'],
  ] as const)('falls back to the staircase with the %s reason', async (status, text) => {
    (previewPlan as jest.Mock).mockResolvedValue(unpriced(status));
    await mount();
    expect(q('reason').textContent).toBe(text);
    expect(q('reason').hidden).toBe(false);
    expect(q('preview').hidden).toBe(true);
    expect(host.querySelector<HTMLElement>('.schedule-preview-scroll')!.hidden).toBe(false);
    expect(host.querySelectorAll('[data-preview-step]')).toHaveLength(4);
  });

  it('shows an unknown status as unavailable', async () => {
    (previewPlan as jest.Mock).mockResolvedValue({ ...okResponse, amount_status: 'from_the_future' });
    await mount();
    expect(q('reason').textContent).toBe('Amount unavailable right now.');
    expect(q('preview').hidden).toBe(true);
  });

  it('treats an ok status with a missing money field as unavailable, not zeros', async () => {
    (renderPlanPreviewChart as jest.Mock).mockReturnValue({ ...handle, moneyAvailable: false });
    await mount();
    expect(q('reason').textContent).toBe('Amount unavailable right now.');
    expect(q('preview').hidden).toBe(true);
  });

  it('brings the staircase back when the next answer is not priced', async () => {
    await mount();
    (previewPlan as jest.Mock).mockResolvedValue(unpriced('mixed_currency'));
    edit('plan-coverage', '70');
    await settle();
    expect(q('preview').hidden).toBe(true);
    expect(host.querySelector<HTMLElement>('.schedule-preview-scroll')!.hidden).toBe(false);
    expect(host.querySelector('.editor-draft-notice')!.textContent).toContain('Hypothetical dates');
    expect(handle.destroy).toHaveBeenCalled();
  });
});

describe('no request', () => {
  it.each([
    ['without view:recommendations', () => { allowed = false; }, 'Amount unavailable: you need permission to view recommendations.'],
    ['for a ladder in progress', () => { inProgress = true; }, 'Amounts are not shown for a ladder already in progress.'],
    ['without an account', () => { body = { ...BODY, target_accounts: [] }; }, 'Select an account to see amounts.'],
  ])('%s', async (_name, arrange, text) => {
    arrange();
    await mount();
    expect(previewPlan).not.toHaveBeenCalled();
    expect(q('reason').textContent).toBe(text);
    expect(host.querySelectorAll('[data-preview-step]')).toHaveLength(4);
  });

  it('says nothing extra while the form is incomplete: the form message already speaks', async () => {
    body = null;
    await mount();
    expect(previewPlan).not.toHaveBeenCalled();
    expect(q('reason').hidden).toBe(true);
  });

  it('shows the rate-limit and unavailable sentences', async () => {
    (previewPlan as jest.Mock).mockRejectedValue({ status: 429, retryAfterSeconds: 30 });
    await mount();
    expect(q('reason').textContent).toBe('Too many preview requests; amounts will return in a minute.');
    dispose();
    (previewPlan as jest.Mock).mockRejectedValue({ status: 503 });
    await mount();
    expect(q('reason').textContent).toBe('Amount unavailable right now.');
  });

  it('never previews without the option, as the draggable-dates mode', async () => {
    dispose = mountPlanEditorPanel(host, form, { editableDates: true });
    edit('plan-coverage', '70');
    await settle();
    expect(previewPlan).not.toHaveBeenCalled();
  });
});

describe('what retriggers the preview', () => {
  it('a setting does, and the ignored fields do not', async () => {
    await mount();
    expect(previewPlan).toHaveBeenCalledTimes(1);
    edit('plan-name', 'Another');
    await settle();
    expect(previewPlan).toHaveBeenCalledTimes(1);
    edit('plan-coverage', '70');
    await settle();
    expect(previewPlan).toHaveBeenCalledTimes(2);
  });

  it.each(['plan-max-step-commitment', 'plan-account-search', 'plan-auto-purchase', 'plan-enabled'])('editing %s does not', async id => {
    form.insertAdjacentHTML('beforeend', `<input id="${id}">`);
    await mount();
    onState.mockClear();
    edit(id, 'x');
    await settle();
    expect(previewPlan).toHaveBeenCalledTimes(1);
    expect(q('preview').hasAttribute('aria-busy')).toBe(false);
    expect(onState).not.toHaveBeenCalled();
  });

  it('an account change does', async () => {
    await mount();
    document.dispatchEvent(new Event(PLAN_ACCOUNTS_CHANGED));
    await settle();
    expect(previewPlan).toHaveBeenCalledTimes(2);
  });
});

describe('teardown', () => {
  it('reports null, destroys the chart and stops listening', async () => {
    await mount();
    dispose();
    expect(onState).toHaveBeenLastCalledWith(null);
    expect(handle.destroy).toHaveBeenCalled();
    edit('plan-coverage', '70');
    document.dispatchEvent(new Event(PLAN_ACCOUNTS_CHANGED));
    await settle();
    expect(previewPlan).toHaveBeenCalledTimes(1);
  });

  it('reports every state to the caller', async () => {
    await mount();
    expect(onState).toHaveBeenCalledWith(expect.objectContaining({ kind: 'ok' }));
  });
});

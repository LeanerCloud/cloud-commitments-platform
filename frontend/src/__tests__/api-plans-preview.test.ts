import { fetchMock } from './setup';
import { previewPlan, setCsrfToken } from '../api';
import type { SavePlanData } from '../types';
import type { PlanAmountStatus, PlanNoPurchaseReason, PlanPreviewRequest, PlanPreviewResponse, PlanPreviewStep } from '../api';
import type { ApiError } from '../api/types';

const ACCT = '11111111-1111-1111-1111-111111111111';
const body: PlanPreviewRequest = {
  provider: 'aws', service: 'rds', term: 1, payment: 'all-upfront', target_coverage: 80,
  ramp_schedule: 'weekly-25pct', notification_days_before: 3, target_accounts: [ACCT],
};

// Real JSON dumped from the Go handler for the 4-step weekly plan (dates shifted by the dump day).
const okResponse = {
  "amount_status": "ok",
  "currency": "USD",
  "note": "Savings and on-demand amounts are assumed to be in USD, the commitment currency.",
  "baseline_on_demand_monthly": 10000,
  "steps": [
    {
      "step": 1,
      "date": "2026-12-09",
      "cum_percent": 25,
      "achieved_percent": 20,
      "monthly_savings": 600,
      "on_demand_monthly": 2000,
      "commitment_monthly": 1400,
      "upfront": 16800,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    },
    {
      "step": 2,
      "date": "2026-12-12",
      "cum_percent": 50,
      "achieved_percent": 40,
      "monthly_savings": 1200,
      "on_demand_monthly": 4000,
      "commitment_monthly": 2800,
      "upfront": 33600,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    },
    {
      "step": 3,
      "date": "2026-12-16",
      "cum_percent": 75,
      "achieved_percent": 60,
      "monthly_savings": 1800,
      "on_demand_monthly": 6000,
      "commitment_monthly": 4200,
      "upfront": 50400,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    },
    {
      "step": 4,
      "date": "2026-12-23",
      "cum_percent": 100,
      "achieved_percent": 80,
      "monthly_savings": 2400,
      "on_demand_monthly": 8000,
      "commitment_monthly": 5600,
      "upfront": 67200,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    }
  ],
  "break_even_date": "2027-10-09",
  "first_expiry": "2027-12-09"
};

function reply(status: number, json: unknown, headers: Record<string, string> = {}) {
  fetchMock.mockResolvedValue({
    ok: status < 400, status, json: () => Promise.resolve(json),
    headers: { get: (k: string) => headers[k] ?? null },
  });
}

describe('previewPlan', () => {
  beforeEach(() => {
    fetchMock.mockReset();
    setCsrfToken('csrf-preview');
    reply(200, okResponse);
  });

  test('POSTs the body as given to /api/plans/preview with the CSRF header', async () => {
    await previewPlan(body);
    const [url, init] = fetchMock.mock.calls[0];
    expect(url).toBe('/api/plans/preview');
    expect(init.method).toBe('POST');
    expect(init.body).toBe(JSON.stringify(body));
    expect(init.headers['X-CSRF-Token']).toBe('csrf-preview');
    expect(init.credentials).toBe('same-origin');
  });

  test('parses the 4-step weekly response from the Go side', async () => {
    const out: PlanPreviewResponse = await previewPlan(body);
    expect(out.amount_status).toBe('ok');
    expect(out.steps.map(s => s.date)).toEqual(['2026-12-09', '2026-12-12', '2026-12-16', '2026-12-23']);
    expect(out.steps.map(s => s.monthly_savings)).toEqual([600, 1200, 1800, 2400]);
    expect(out.steps[3]?.achieved_percent).toBe(80);
    expect(out.break_even_date).toBe('2027-10-09');
    expect(out.first_expiry).toBe('2027-12-09');
  });

  test.each(['nothing_to_buy', 'unsupported'])('keeps null money fields for %s', async status => {
    const nulls = {
      achieved_percent: null, monthly_savings: null, on_demand_monthly: null, commitment_monthly: null,
      upfront: null, step_commitment_total: null, recurring_monthly: null, first_expiry: null,
    };
    reply(200, {
      amount_status: status, currency: '', note: 'n', baseline_on_demand_monthly: null, break_even_date: null,
      first_expiry: null, steps: status === 'unsupported' ? [] : [{ ...okResponse.steps[0], ...nulls, cum_percent: 100, no_purchase_reason: 'target_met' }],
    });
    const out = await previewPlan(body);
    expect(out.amount_status).toBe(status);
    expect(out.baseline_on_demand_monthly).toBeNull();
    expect(out.break_even_date).toBeNull();
    for (const s of out.steps) {
      expect(s.monthly_savings).toBeNull();
      expect(s.no_purchase_reason).toBe('target_met');
    }
  });

  test.each([
    [400, 'target_accounts: at most 50 accounts'],
    [403, 'forbidden'],
    [404, 'plan not found'],
    [409, 'conflict'],
  ])('surfaces the server message on %i', async (status, message) => {
    reply(status, { error: message });
    await expect(previewPlan(body)).rejects.toMatchObject({ status, message });
  });

  test('429 exposes Retry-After as retryAfterSeconds', async () => {
    reply(429, { error: 'rate limit exceeded' }, { 'Retry-After': '60' });
    const err = await previewPlan(body).catch(e => e as ApiError);
    expect(err).toMatchObject({ status: 429, message: 'rate limit exceeded', retryAfterSeconds: 60 });
  });

  test('429 without a usable Retry-After leaves retryAfterSeconds unset', async () => {
    reply(429, { error: 'slow down' }, { 'Retry-After': 'soon' });
    const err = await previewPlan(body).catch(e => e as ApiError);
    expect((err as ApiError).retryAfterSeconds).toBeUndefined();
  });

  test.each([[503, '30', 30], [429, '1.5', undefined], [429, '0', undefined], [429, '0x3C', undefined], [429, '1e2', undefined]])(
    '%i with Retry-After %s sets retryAfterSeconds to %s', async (status, header, want) => {
      reply(status, { error: 'x' }, { 'Retry-After': header });
      const err = await previewPlan(body).catch(e => e as ApiError);
      expect((err as ApiError).retryAfterSeconds).toBe(want);
    });

  test('a caller abort rejects with AbortError and never resolves', async () => {
    fetchMock.mockImplementation((_url: string, init: RequestInit) => new Promise((_res, rej) => {
      if (init.signal?.aborted) rej(new DOMException('aborted', 'AbortError'));
      init.signal?.addEventListener('abort', () => rej(new DOMException('aborted', 'AbortError')));
    }));
    const ctl = new AbortController();
    const p = previewPlan(body, ctl.signal);
    ctl.abort();
    await expect(p).rejects.toMatchObject({ name: 'AbortError' });
  });

  test('a network failure becomes a status 0 error', async () => {
    fetchMock.mockRejectedValue(new TypeError('Failed to fetch'));
    await expect(previewPlan(body)).rejects.toMatchObject({ status: 0 });
  });
});

describe('plan preview types', () => {
  test('the live form data (SavePlanData) is a valid preview body', () => {
    const live = (d: SavePlanData): PlanPreviewRequest => d;
    expect(live).toBeDefined();
  });

  test('cover every openapi enum value and nullable field', () => {
    const statuses: Record<PlanAmountStatus, true> = {
      ok: true, no_recommendations: true, nothing_to_buy: true, incomplete_pricing: true,
      mixed_currency: true, unknown_currency: true, unsupported: true,
    };
    const reasons: Record<PlanNoPurchaseReason, true> = { target_met: true, grace_deadline: true, stalled_after_failure: true };
    const nullStep: PlanPreviewStep = {
      step: 1, date: '2027-01-08', cum_percent: 25, achieved_percent: null, monthly_savings: null, on_demand_monthly: null,
      commitment_monthly: null, upfront: null, step_commitment_total: null, no_purchase_reason: null, hidden_until: null,
      delayed: false, held_sp_skipped: false, recurring_monthly: null, first_expiry: null,
    };
    expect(Object.keys(statuses)).toHaveLength(7);
    expect(Object.keys(reasons)).toHaveLength(3);
    expect(nullStep.monthly_savings).toBeNull();
  });
});

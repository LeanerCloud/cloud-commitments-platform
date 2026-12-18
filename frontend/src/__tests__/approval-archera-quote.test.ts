/**
 * Archera quote control in the approval confirmation opened from History
 * (issue #799). The APIs are mocked; fixtures are synthetic and prove the
 * render and isolation paths only.
 */
jest.mock('../state', () => ({ getAmortizeUpfront: jest.fn(() => false) }));
jest.mock('../api', () => ({ getPurchaseDetails: jest.fn(), getApprovalDetails: jest.fn(), listAccounts: jest.fn(), getDeploymentInfo: jest.fn() }));
jest.mock('../api/insurance', () => ({ getInsuranceStatus: jest.fn(), getInsuranceExecutionRecommendation: jest.fn(), getInsuranceRecommendation: jest.fn() }));

import * as api from '../api';
import { buildApprovalDetailsBody } from '../approval-details';
import { mountApprovalQuotes } from '../approval-archera-quote';
import { confirmDialog } from '../confirmDialog';
import { QUOTE_TIMEOUT_MS, MSG_UNAVAILABLE, MSG_MISMATCH } from '../recsflow/archeraPurchaseQuote';
import { resetArcheraRecommendation, NO_QUOTE } from '../archera-recommendation';
import { getInsuranceExecutionRecommendation, getInsuranceStatus } from '../api/insurance';
import type { ArcheraRecommendationComparison, ArcheraRecommendationOffer, PurchaseDetails, Recommendation } from '../api/types';

const status = getInsuranceStatus as jest.Mock;
const quote = getInsuranceExecutionRecommendation as jest.Mock;
const EXEC = 'exec-1';

function rec(over: Partial<Recommendation> = {}, details: Record<string, unknown> = {}): Recommendation {
  return {
    id: 'rec-a', provider: 'aws', service: 'savings-plans-ec2instance', resource_type: 'm5', region: 'us-east-1',
    count: 1, term: 1, payment: 'no-upfront', savings: 10, upfront_cost: 0, monthly_cost: 50, selected: true, purchased: false,
    details: { plan_type: 'EC2Instance', instance_family: 'm5', hourly_commitment: 0.1, ...details }, ...over,
  };
}

function offer(over: Partial<ArcheraRecommendationOffer> = {}): ArcheraRecommendationOffer {
  return {
    offer_id: 'o1', provider: 'aws', commitment_type: 'savings_plan', hourly_selected_commitment: '0.10',
    native_duration_seconds: '31536000', native_plan_type: 'EC2Instance', native_instance_family: 'm5',
    effective_contract_term: 'one_year_gris', payment_option: 'no_upfront', lease_attached: false,
    monthly: { monthly_730h_commitment_cost_total: '73.00', monthly_730h_cloud_provider_cost: null, monthly_730h_archera_premium: null, monthly_730h_gross_savings: null, monthly_730h_net_savings: null, monthly_730h_covered_on_demand_cost: null },
    upfront_one_time_cost: '0', ...over,
  };
}

function response(over: Partial<ArcheraRecommendationOffer> = {}, id = 'rec-a'): ArcheraRecommendationComparison {
  return {
    recommendation_id: id, status: 'resource_associated', reason: 'identity_unproven', amount_provenance: 'stored_decimal_only',
    economic_status: 'comparison_basis_unproven', fetched_at: '2026-11-23T10:00:00Z', currency: null, currency_note: 'Currency not stated.',
    comparable_delta: null, premium_included: true, current: offer(over), candidates: [],
    non_gating_disclosure: 'NG disclosure', sponsorship_disclosure: 'Sponsorship disclosure',
  };
}

const flush = async (): Promise<void> => { for (let i = 0; i < 8; i++) await Promise.resolve(); };
const httpError = (s: number): Error => Object.assign(new Error('x'), { status: s });

async function open(recs: Recommendation[], token?: string): Promise<{ body: HTMLElement; dispose: () => void }> {
  const details: PurchaseDetails = { execution_id: EXEC, status: 'pending', total_upfront_cost: 0, estimated_savings: 10, recommendations: recs };
  (api.getPurchaseDetails as jest.Mock).mockResolvedValue(details);
  (api.getApprovalDetails as jest.Mock).mockResolvedValue(details);
  const body = await buildApprovalDetailsBody(EXEC, token);
  document.body.replaceChildren(body);
  const dispose = mountApprovalQuotes(body);
  await flush();
  return { body, dispose };
}

const buttons = (): HTMLButtonElement[] => [...document.querySelectorAll<HTMLButtonElement>('.approval-archera-btn')];
const text = (): string => document.querySelector('.approval-archera')?.textContent ?? '';

beforeEach(() => {
  jest.resetAllMocks();
  resetArcheraRecommendation();
  status.mockResolvedValue({ configured: true, missing: [] });
  (api.listAccounts as jest.Mock).mockResolvedValue([]);
  (api.getDeploymentInfo as jest.Mock).mockResolvedValue({});
});

describe('gate and eligibility', () => {
  test('gate off: no control and no quote request', async () => {
    status.mockResolvedValue({ configured: false, missing: [] });
    await open([rec()]);
    expect(document.querySelector('.approval-archera')).toBeNull();
    expect(quote).not.toHaveBeenCalled();
  });

  test('status failure counts as off', async () => {
    status.mockRejectedValue(new Error('x'));
    await open([rec()]);
    expect(buttons()).toHaveLength(0);
  });

  test('one control per eligible selected row; ineligible, unselected and incomplete rows get none', async () => {
    await open([
      rec({ id: 'a' }), rec({ id: 'b', provider: 'azure' }), rec({ id: 'c', service: 'ec2' }),
      rec({ id: 'd', selected: false }), rec({ id: 'e' }, { hourly_commitment: undefined }), rec({ id: '' }), rec({ id: 'g', term: 5 }), rec({ id: 'h' }),
    ]);
    expect(buttons()).toHaveLength(2);
    expect(quote).not.toHaveBeenCalled();
  });

  test('building the body requests nothing from the insurance routes and nothing happens before a click', async () => {
    await open([rec()]);
    expect(quote).not.toHaveBeenCalled();
    expect(buttons()[0]!.getAttribute('aria-describedby')).toBeTruthy();
  });

  test('the emailed-link path (token) registers nothing: no control, no gate request, no quote', async () => {
    await open([rec()], 'tok');
    expect(document.querySelector('.approval-archera')).toBeNull();
    expect(status).not.toHaveBeenCalled();
    expect(quote).not.toHaveBeenCalled();
  });

  test('a body that was never registered gets no control', async () => {
    const body = document.createElement('div');
    mountApprovalQuotes(body);
    mountApprovalQuotes('not an element');
    mountApprovalQuotes(undefined);
    await flush();
    expect(status).not.toHaveBeenCalled();
  });
});

describe('result', () => {
  test('click requests execution and rec ids with the client timeout and shows figures and disclosures', async () => {
    quote.mockResolvedValue(response());
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(quote).toHaveBeenCalledTimes(1);
    expect(quote).toHaveBeenCalledWith(EXEC, 'rec-a', expect.any(AbortSignal), QUOTE_TIMEOUT_MS);
    expect(text()).toContain('73.00');
    expect(text()).toContain('NG disclosure');
    expect(text()).toContain('Sponsorship disclosure');
    expect(text()).toContain('not a guarantee');
    expect(text()).toContain('It is quoted at the amount approved');
    expect(document.querySelector('.approval-archera-status')!.textContent).toBe('Archera quote loaded. Quoted hourly commitment 0.10, the amount approved 0.1.');
    expect(document.querySelector('.approval-archera-status')!.getAttribute('aria-live')).toBe('polite');
    expect(document.activeElement).toBe(buttons()[0]);
  });

  test('the label names the account so rows of a two-account execution can be told apart', async () => {
    (api.listAccounts as jest.Mock).mockResolvedValue([{ id: 'acct-1', name: 'Prod', external_id: '111' }, { id: 'acct-2', name: 'Dev', external_id: '222' }]);
    await open([rec({ id: 'a', cloud_account_id: 'acct-1' }), rec({ id: 'b', cloud_account_id: 'acct-2' })]);
    const labels = [...document.querySelectorAll('.approval-archera-label')].map(l => l.textContent);
    expect(labels[0]).toContain('Prod (111): m5 in us-east-1');
    expect(labels[1]).toContain('Dev (222): m5 in us-east-1');
  });

  test("the approved row's hourly is shown beside the quoted one for a sized amount", async () => {
    quote.mockResolvedValue(response({ hourly_selected_commitment: '0.08' }));
    await open([rec({}, { hourly_commitment: 0.08 })]);
    buttons()[0]!.click();
    await flush();
    expect(document.querySelector('.approval-archera-label')!.textContent).toContain('Hourly commitment 0.08');
    expect(text()).toContain('73.00');
  });

  test('exact decimal: "0.10" equals 0.1 and "0.11" does not', async () => {
    quote.mockResolvedValue(response({ hourly_selected_commitment: '0.11' }));
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(text()).toContain(MSG_MISMATCH);
    expect(text()).not.toContain('73.00');
  });

  test('float collapse fails closed: a string that rounds to the same double is not equal', async () => {
    quote.mockResolvedValue(response({ hourly_selected_commitment: '0.50000000000000000001' }));
    await open([rec({}, { hourly_commitment: 0.5 })]);
    buttons()[0]!.click();
    await flush();
    expect(text()).toContain(MSG_MISMATCH);
  });

  test.each([
    ['duration', { native_duration_seconds: '94608000' }],
    ['plan type', { native_plan_type: 'Compute' }],
    ['family', { native_instance_family: 'c5' }],
    ['payment', { payment_option: 'all_upfront' }],
    ['unknown hourly', { hourly_selected_commitment: null }],
  ])('identity mismatch on %s hides the figures', async (_n, over) => {
    quote.mockResolvedValue(response(over as Partial<ArcheraRecommendationOffer>));
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(text()).toContain(MSG_MISMATCH);
    expect(text()).not.toContain('73.00');
    expect(text()).not.toContain('NG disclosure');
  });

  test("Archera's contract_term is not compared", async () => {
    quote.mockResolvedValue(response({ effective_contract_term: 'thirty_day_gris' }));
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(text()).toContain('73.00');
  });

  test('unavailable shows the existing no-quote wording and no figures', async () => {
    quote.mockResolvedValue({ ...response(), status: 'unavailable', current: null });
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(text()).toContain(NO_QUOTE);
    expect(text()).not.toContain('73.00');
    expect(text()).not.toContain('bindable quote');
  });

  test('hostile vendor text is inert', async () => {
    const bad = '<img src=x onerror="window.__pwned=1">';
    quote.mockResolvedValue({ ...response(), non_gating_disclosure: bad, currency_note: bad });
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(document.querySelector('.approval-archera img')).toBeNull();
    expect(text()).toContain(bad);
  });

  test('each answer lands only in the row that asked', async () => {
    const a: { resolve?: (v: unknown) => void } = {};
    quote.mockImplementation((_e: string, id: string) => id === 'rec-a'
      ? new Promise(r => { a.resolve = r; })
      : Promise.resolve(response({ hourly_selected_commitment: '0.20' }, 'rec-b')));
    await open([rec({ id: 'rec-a' }), rec({ id: 'rec-b' }, { hourly_commitment: 0.2 })]);
    buttons()[0]!.click();
    buttons()[1]!.click();
    await flush();
    const items = [...document.querySelectorAll('.approval-archera-item')];
    const st = (i: number): string => items[i]!.querySelector('.approval-archera-status')!.textContent ?? '';
    expect(st(1)).toContain('Quoted hourly commitment 0.20');
    expect(st(0)).toBe('Loading Archera quote');
    expect(items[1]!.textContent).toContain('73.00');
    expect(items[0]!.textContent).not.toContain('73.00');
    a.resolve!(response());
    await flush();
    expect(st(0)).toContain('Quoted hourly commitment 0.10');
    expect(st(1)).toContain('Quoted hourly commitment 0.20');
  });
});

describe('failures are quiet and never touch the approval', () => {
  test.each([[500], [429], [504], [0]])('HTTP %i shows the fixed unavailable text', async (code) => {
    quote.mockRejectedValue(httpError(code));
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(document.querySelector('.approval-archera-status')!.textContent).toBe(MSG_UNAVAILABLE);
    expect(document.body.textContent).not.toContain('bindable quote');
    expect(buttons()[0]!.disabled).toBe(false);
  });

  test('404 (unknown, unselected or out-of-scope rec) says "No Archera quote" and is not an error', async () => {
    quote.mockRejectedValue(httpError(404));
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    const s = document.querySelector('.approval-archera-status')!.textContent;
    expect(s).toBe(NO_QUOTE);
    expect(s).not.toContain('unavailable');
    expect(document.body.textContent).not.toContain('bindable quote');
  });

  test.each([[401], [403]])('HTTP %i removes the control and shows nothing', async (code) => {
    quote.mockRejectedValue(httpError(code));
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(document.querySelector('.approval-archera')).toBeNull();
  });

  test('a malformed answer that breaks rendering ends as unavailable, not a stuck spinner', async () => {
    quote.mockResolvedValue({ ...response(), candidates: undefined });
    await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(document.querySelector('.approval-archera-status')!.textContent).toBe(MSG_UNAVAILABLE);
    expect(buttons()[0]!.disabled).toBe(false);
  });
});

describe('the dialog and the approval are independent of the quote', () => {
  async function dialog(recs: Recommendation[], statusHangs = false): Promise<{ result: Promise<boolean>; dispose: () => void }> {
    if (statusHangs) status.mockReturnValue(new Promise(() => undefined));
    const details: PurchaseDetails = { execution_id: EXEC, status: 'pending', total_upfront_cost: 0, estimated_savings: 10, recommendations: recs };
    (api.getPurchaseDetails as jest.Mock).mockResolvedValue(details);
    const body = await buildApprovalDetailsBody(EXEC);
    const dispose = mountApprovalQuotes(body);
    const result = confirmDialog({ title: 'Approve?', body, confirmLabel: 'Approve purchase' });
    await flush();
    return { result, dispose };
  }
  const approve = (): HTMLButtonElement => [...document.querySelectorAll<HTMLButtonElement>('.modal-confirm-actions button')].find(b => b.textContent === 'Approve purchase')!;

  test('a hanging quote leaves Approve enabled and clickable', async () => {
    quote.mockReturnValue(new Promise(() => undefined));
    const { result } = await dialog([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(document.querySelector('.approval-archera-status')!.textContent).toBe('Loading Archera quote');
    expect(approve().disabled).toBe(false);
    approve().click();
    await expect(result).resolves.toBe(true);
  });

  test('adding the controls leaves focus on Approve, the dialog initial focus', async () => {
    await dialog([rec()]);
    expect(buttons()).toHaveLength(1);
    expect(document.activeElement).toBe(approve());
  });

  test('an answer that lands after the user moved to Cancel does not take focus back', async () => {
    let resolve!: (v: unknown) => void;
    quote.mockReturnValue(new Promise(r => { resolve = r; }));
    await dialog([rec()]);
    buttons()[0]!.click();
    await flush();
    const cancel = [...document.querySelectorAll<HTMLButtonElement>('.modal-confirm-actions button')].find(b => b.textContent === 'Cancel')!;
    cancel.focus();
    resolve(response());
    await flush();
    expect(text()).toContain('73.00');
    expect(document.activeElement).toBe(cancel);
  });

  test('a hanging gate status still offers Approve and the body resolves', async () => {
    const { result } = await dialog([rec()], true);
    expect(approve()).toBeTruthy();
    expect(document.querySelector('.approval-archera')).toBeNull();
    approve().click();
    await expect(result).resolves.toBe(true);
  });

  test('a failing quote leaves Approve and Cancel working', async () => {
    quote.mockRejectedValue(httpError(500));
    const { result } = await dialog([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(approve().disabled).toBe(false);
    [...document.querySelectorAll<HTMLButtonElement>('.modal-confirm-actions button')].find(b => b.textContent === 'Cancel')!.click();
    await expect(result).resolves.toBe(false);
  });

  test('dispose aborts the in-flight request and a late answer paints nothing', async () => {
    let signal!: AbortSignal;
    let resolve!: (v: unknown) => void;
    quote.mockImplementation((_e: string, _r: string, s: AbortSignal) => { signal = s; return new Promise(r => { resolve = r; }); });
    const { dispose } = await open([rec()]);
    buttons()[0]!.click();
    await flush();
    expect(signal.aborted).toBe(false);
    dispose();
    expect(signal.aborted).toBe(true);
    resolve(response());
    await flush();
    expect(text()).not.toContain('73.00');
  });

  test('closing before the gate answers adds no control', async () => {
    let gate!: (v: unknown) => void;
    status.mockReturnValue(new Promise(r => { gate = r; }));
    const { dispose } = await open([rec()]);
    dispose();
    gate({ configured: true, missing: [] });
    await flush();
    expect(document.querySelector('.approval-archera')).toBeNull();
  });
});

/**
 * Archera quote control inside the purchase modal (issue #799). The insurance
 * API is mocked; fixtures are synthetic and prove the render and isolation
 * paths only.
 */
import { renderPurchaseModalRow } from '../recsflow/purchaseRows';
import { syncPurchaseQuotes, resetPurchaseQuotes, QUOTE_TIMEOUT_MS, MSG_UNAVAILABLE, MSG_MISMATCH, MSG_CAPACITY } from '../recsflow/archeraPurchaseQuote';
import { recsState } from '../recsflow/recsState';
import { resetArcheraRecommendation, NO_QUOTE } from '../archera-recommendation';
import { getInsuranceRecommendation, getInsuranceStatus } from '../api/insurance';
import type { ArcheraRecommendationComparison, ArcheraRecommendationOffer } from '../api/types';
import type { LocalRecommendation } from '../types';

jest.mock('../api/insurance', () => ({ getInsuranceStatus: jest.fn(), getInsuranceRecommendation: jest.fn() }));
const status = getInsuranceStatus as jest.Mock;
const quote = getInsuranceRecommendation as jest.Mock;

function rec(over: Partial<LocalRecommendation> = {}, details: Record<string, unknown> = {}): LocalRecommendation {
  return {
    id: 'rec-a', provider: 'aws', service: 'savings-plans-ec2instance', resource_type: 'm5', region: 'us-east-1',
    count: 1, term: 1, payment: 'no-upfront', savings: 10, upfront_cost: 0, monthly_cost: 50,
    details: { plan_type: 'EC2Instance', instance_family: 'm5', hourly_commitment: 0.1, ...details }, ...over,
  } as LocalRecommendation;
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

function response(over: Partial<ArcheraRecommendationOffer> = {}): ArcheraRecommendationComparison {
  return {
    recommendation_id: 'rec-a', status: 'resource_associated', reason: 'identity_unproven', amount_provenance: 'stored_decimal_only',
    economic_status: 'comparison_basis_unproven', fetched_at: '2026-11-23T10:00:00Z', currency: null, currency_note: 'Currency not stated.',
    comparable_delta: null, premium_included: true, current: offer(over), candidates: [],
    non_gating_disclosure: 'NG disclosure', sponsorship_disclosure: 'Sponsorship disclosure',
  };
}

const flush = async (): Promise<void> => { for (let i = 0; i < 6; i++) await Promise.resolve(); };

function open(recs: LocalRecommendation[], capacity = 100): HTMLElement {
  recsState.currentPurchaseRecommendations = recs;
  recsState.currentPurchaseCapacityPercent = capacity;
  recsState.checkedPurchaseIndices = new Set(recs.map((_, i) => i));
  const tbody = document.createElement('tbody');
  recs.forEach((_, i) => tbody.appendChild(renderPurchaseModalRow(i, 'rec')));
  document.body.replaceChildren(document.createElement('table'));
  document.querySelector('table')!.appendChild(tbody);
  return tbody;
}

const button = (): HTMLButtonElement | null => document.querySelector<HTMLButtonElement>('.purchase-archera-btn');
const box = (): string => ['.purchase-archera-status', '.purchase-archera-result', '.purchase-archera > p']
  .map(q => document.querySelector(q)?.textContent ?? '').join('');

beforeEach(() => {
  jest.resetAllMocks();
  resetArcheraRecommendation();
  resetPurchaseQuotes();
  status.mockResolvedValue({ configured: true, missing: [] });
});

describe('Archera purchase quote gate and eligibility', () => {
  test('gate off shows no control and never requests a quote', async () => {
    status.mockResolvedValue({ configured: false, missing: [] });
    open([rec()]);
    await flush();
    expect(button()).toBeNull();
    expect(quote).not.toHaveBeenCalled();
  });

  test('status failure counts as off', async () => {
    status.mockRejectedValue(new Error('x'));
    open([rec()]);
    await flush();
    expect(button()).toBeNull();
  });

  test.each([
    ['azure row', { provider: 'azure' as const }],
    ['other service', { service: 'ec2' }],
    ['no id', { id: '' }],
  ])('ineligible %s has no control', async (_n, over) => {
    open([rec(over)]);
    await flush();
    expect(button()).toBeNull();
    expect(box()).toBe('');
  });

  test('details missing the hourly commitment have no control', async () => {
    open([rec({}, { hourly_commitment: undefined })]);
    await flush();
    expect(document.querySelector('.purchase-archera')).toBeNull();
  });

  test('capacity below 100 shows fixed text and makes no request', async () => {
    open([rec()], 80);
    await flush();
    expect(button()).toBeNull();
    expect(box()).toBe(MSG_CAPACITY);
    expect(quote).not.toHaveBeenCalled();
  });

  test('nothing is requested until the button is clicked', async () => {
    open([rec()]);
    await flush();
    expect(button()!.tagName).toBe('BUTTON');
    expect(quote).not.toHaveBeenCalled();
  });
});

describe('Archera purchase quote result', () => {
  test('click requests the current id with a client timeout and shows figures and disclosures', async () => {
    quote.mockResolvedValue(response());
    open([rec()]);
    await flush();
    button()!.click();
    await flush();
    expect(quote).toHaveBeenCalledWith('rec-a', expect.any(AbortSignal), QUOTE_TIMEOUT_MS);
    expect(box()).toContain('73.00');
    expect(box()).toContain('NG disclosure');
    expect(box()).toContain('Sponsorship disclosure');
    expect(box()).toContain('not a guarantee');
    expect(document.querySelector('.purchase-archera-status')!.getAttribute('aria-live')).toBe('polite');
    expect(document.querySelector('.purchase-archera-status')!.textContent).toContain('0.10');
    expect(document.activeElement).toBe(button());
  });

  test('unavailable shows the existing no-quote wording', async () => {
    quote.mockResolvedValue({ ...response(), status: 'unavailable', current: null });
    open([rec()]);
    await flush();
    button()!.click();
    await flush();
    expect(box()).toContain(NO_QUOTE);
    expect(box()).not.toContain('not a guarantee');
  });

  test.each([500, 422, 404, 409, 504])('HTTP %s shows unavailable without the figures caveat and leaves the button usable', async (code) => {
    quote.mockRejectedValue({ status: code });
    open([rec()]);
    await flush();
    button()!.click();
    await flush();
    expect(box()).toContain(MSG_UNAVAILABLE);
    expect(box()).not.toContain('not a guarantee');
    expect(button()!.disabled).toBe(false);
  });

  test('hostile quote text is inert', async () => {
    quote.mockResolvedValue({ ...response(), non_gating_disclosure: '<img src=x onerror=window.__xss=1>' });
    open([rec()]);
    await flush();
    button()!.click();
    await flush();
    expect(document.querySelector('.purchase-archera img')).toBeNull();
  });
});

describe('Archera purchase quote identity check', () => {
  const matchCases: Array<[string, Partial<ArcheraRecommendationOffer>, boolean]> = [
    ['0.10 equals row 0.1', { hourly_selected_commitment: '0.10' }, true],
    ['null contract term still matches', { effective_contract_term: null }, true],
    ['thirty_day_gris contract term still matches', { effective_contract_term: 'thirty_day_gris' }, true],
    ['exponent form equals row 0.1', { hourly_selected_commitment: '1e-1' }, true],
    ['0.11 differs from row 0.1', { hourly_selected_commitment: '0.11' }, false],
    ['a decimal that only a float would round to 0.1 differs', { hourly_selected_commitment: '0.10000000000000001' }, false],
    ['null hourly does not match', { hourly_selected_commitment: null }, false],
    ['other duration', { native_duration_seconds: '94608000' }, false],
    ['other plan type', { native_plan_type: 'Compute' }, false],
    ['other family', { native_instance_family: 'c5' }, false],
    ['other payment', { payment_option: 'all_upfront' }, false],
  ];
  test.each(matchCases)('%s', async (_n, over, ok) => {
    quote.mockResolvedValue(response(over));
    open([rec()]);
    await flush();
    button()!.click();
    await flush();
    if (ok) {
      expect(box()).toContain('73.00');
    } else {
      expect(box()).toContain(MSG_MISMATCH);
      expect(box()).not.toContain('73.00');
    }
  });

  test('the region of the quote is not compared', async () => {
    quote.mockResolvedValue(response());
    open([rec({ region: 'eu-west-1' })]);
    await flush();
    button()!.click();
    await flush();
    expect(box()).toContain('73.00');
  });
});

describe('Archera purchase quote row lifecycle', () => {
  test('a late answer does not steal focus from another control', async () => {
    let resolveQ!: (v: ArcheraRecommendationComparison) => void;
    quote.mockReturnValue(new Promise(r => { resolveQ = r; }));
    open([rec()]);
    await flush();
    button()!.click();
    const other = document.querySelector<HTMLInputElement>('.purchase-modal-row-include')!;
    other.focus();
    resolveQ(response());
    await flush();
    expect(document.activeElement).toBe(other);
  });

  test('select-all unticking clears shown figures and disables the button', async () => {
    quote.mockResolvedValue(response());
    open([rec()]);
    await flush();
    button()!.click();
    await flush();
    expect(box()).toContain('73.00');
    recsState.checkedPurchaseIndices = new Set();
    syncPurchaseQuotes();
    expect(box()).not.toContain('73.00');
    expect(button()!.disabled).toBe(true);
  });

  test('select-all unticking aborts a pending request so it never paints', async () => {
    let signal!: AbortSignal;
    let resolveQ!: (v: ArcheraRecommendationComparison) => void;
    quote.mockImplementation((_id: string, s: AbortSignal) => { signal = s; return new Promise(r => { resolveQ = r; }); });
    open([rec()]);
    await flush();
    button()!.click();
    recsState.checkedPurchaseIndices = new Set();
    syncPurchaseQuotes();
    expect(signal.aborted).toBe(true);
    resolveQ(response());
    await flush();
    expect(box()).not.toContain('73.00');
  });

  test('each variant id keeps its own result', async () => {
    const b = rec({ id: 'rec-b', term: 3 });
    quote.mockResolvedValueOnce(response()).mockResolvedValueOnce(
      response({ native_duration_seconds: '94608000', monthly: { ...offer().monthly, monthly_730h_commitment_cost_total: '99.00' } }));
    const a = rec();
    const tbody = open([a]);
    await flush();
    button()!.click();
    await flush();
    recsState.currentPurchaseRecommendations[0] = b;
    tbody.firstElementChild!.replaceWith(renderPurchaseModalRow(0, 'rec'));
    await flush();
    expect(box()).not.toContain('73.00');
    button()!.click();
    await flush();
    expect(box()).toContain('99.00');
    recsState.currentPurchaseRecommendations[0] = a;
    tbody.firstElementChild!.replaceWith(renderPurchaseModalRow(0, 'rec'));
    await flush();
    expect(box()).toContain('73.00');
    expect(box()).not.toContain('99.00');
  });

  test('the button is disabled on an unticked row and sends nothing', async () => {
    open([rec()]);
    await flush();
    const cb = document.querySelector<HTMLInputElement>('.purchase-modal-row-include')!;
    cb.checked = false;
    cb.dispatchEvent(new Event('change'));
    expect(button()!.disabled).toBe(true);
    button()!.click();
    expect(quote).not.toHaveBeenCalled();
    cb.checked = true;
    cb.dispatchEvent(new Event('change'));
    expect(button()!.disabled).toBe(false);
  });

  test('a result for the old variant is dropped while a swapped row is rebuilt', async () => {
    let resolveA!: (v: ArcheraRecommendationComparison) => void;
    quote.mockReturnValueOnce(new Promise(r => { resolveA = r; }));
    const tbody = open([rec()]);
    await flush();
    button()!.click();
    recsState.currentPurchaseRecommendations[0] = rec({ id: 'rec-b', term: 3 });
    tbody.firstElementChild!.replaceWith(renderPurchaseModalRow(0, 'rec'));
    resolveA(response());
    await flush();
    expect(box()).toBe('');
    expect(button()!.disabled).toBe(false);
  });

  test('an old request resolving does not end the loading of the swapped row', async () => {
    let resolveA!: (v: ArcheraRecommendationComparison) => void;
    quote.mockReturnValueOnce(new Promise(r => { resolveA = r; })).mockReturnValueOnce(new Promise(() => undefined));
    const tbody = open([rec()]);
    await flush();
    button()!.click();
    recsState.currentPurchaseRecommendations[0] = rec({ id: 'rec-b', term: 3 });
    tbody.firstElementChild!.replaceWith(renderPurchaseModalRow(0, 'rec'));
    await flush();
    button()!.click();
    expect(quote).toHaveBeenLastCalledWith('rec-b', expect.any(AbortSignal), QUOTE_TIMEOUT_MS);
    resolveA(response());
    await flush();
    expect(button()!.disabled).toBe(true);
    expect(document.querySelector('.purchase-archera-status')!.textContent).toBe('Loading Archera quote');
  });

  test('swapping back to a variant shows its stored result again', async () => {
    quote.mockResolvedValue(response());
    const a = rec();
    const tbody = open([a]);
    await flush();
    button()!.click();
    await flush();
    recsState.currentPurchaseRecommendations[0] = rec({ id: 'rec-b', term: 3 });
    tbody.firstElementChild!.replaceWith(renderPurchaseModalRow(0, 'rec'));
    await flush();
    expect(box()).not.toContain('73.00');
    recsState.currentPurchaseRecommendations[0] = a;
    tbody.firstElementChild!.replaceWith(renderPurchaseModalRow(0, 'rec'));
    await flush();
    expect(box()).toContain('73.00');
  });

  test('a result for another variant id requested earlier never shows on the new row', async () => {
    quote.mockResolvedValue(response());
    const tbody = open([rec()]);
    await flush();
    button()!.click();
    await flush();
    recsState.currentPurchaseRecommendations[0] = rec({ id: 'rec-b', term: 3 });
    tbody.firstElementChild!.replaceWith(renderPurchaseModalRow(0, 'rec'));
    await flush();
    expect(box()).not.toContain('73.00');
  });

  test('unticking the row clears its result and aborts the request', async () => {
    quote.mockResolvedValue(response());
    open([rec()]);
    await flush();
    button()!.click();
    await flush();
    const cb = document.querySelector<HTMLInputElement>('.purchase-modal-row-include')!;
    cb.checked = false;
    cb.dispatchEvent(new Event('change'));
    expect(box()).not.toContain('73.00');
    cb.checked = true;
    cb.dispatchEvent(new Event('change'));
    expect(box()).not.toContain('73.00');
  });

  test('closing the modal aborts a pending request and forgets results', async () => {
    let signal: AbortSignal | undefined;
    quote.mockImplementation((_id: string, s: AbortSignal) => { signal = s; return new Promise(() => undefined); });
    open([rec()]);
    await flush();
    button()!.click();
    expect(signal!.aborted).toBe(false);
    resetPurchaseQuotes();
    expect(signal!.aborted).toBe(true);
  });

  test('a hanging quote leaves the Include checkbox and other rows usable', async () => {
    quote.mockReturnValue(new Promise(() => undefined));
    open([rec(), rec({ id: 'rec-z', service: 'ec2' })]);
    await flush();
    button()!.click();
    expect(button()!.disabled).toBe(true);
    const cbs = document.querySelectorAll<HTMLInputElement>('.purchase-modal-row-include');
    expect([...cbs].every(c => !c.disabled)).toBe(true);
  });
});

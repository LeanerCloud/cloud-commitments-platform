/**
 * Archera quote inside the approval confirmation opened from History (issue
 * #799). Fixture-based: API responses are mocked with page.route, so this
 * proves the render and isolation paths only. No live Archera calls.
 */
import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

const ID = '11111111-1111-1111-1111-111111111111';
const REC = '22222222-2222-2222-2222-222222222222';
const DETAILS = {
  execution_id: ID, status: 'pending', total_upfront_cost: 0, estimated_savings: 10,
  recommendations: [{
    id: REC, provider: 'aws', service: 'savings-plans-ec2instance', region: 'us-east-1', resource_type: 'm5', cloud_account_id: 'acct-001',
    count: 1, term: 1, payment: 'no-upfront', upfront_cost: 0, monthly_cost: 73, savings: 10, selected: true, purchased: false,
    details: { plan_type: 'EC2Instance', instance_family: 'm5', hourly_commitment: 0.1, offering_id: 'o-1' },
  }],
};
const quote = (over: Record<string, unknown> = {}) => ({
  recommendation_id: REC, status: 'resource_associated', reason: 'identity_unproven', amount_provenance: 'stored_decimal_only',
  economic_status: 'comparison_basis_unproven', fetched_at: '2026-11-23T10:00:00Z', currency: null, currency_note: 'Currency is not stated.',
  comparable_delta: null, premium_included: true, candidates: [],
  non_gating_disclosure: 'Not a guarantee (fixture).', sponsorship_disclosure: 'Sponsorship (fixture).',
  current: {
    offer_id: 'o1', provider: 'aws', commitment_type: 'savings_plan', hourly_selected_commitment: '0.10',
    native_duration_seconds: '31536000', native_plan_type: 'EC2Instance', native_instance_family: 'm5',
    effective_contract_term: 'one_year_gris', payment_option: 'no_upfront', lease_attached: false, upfront_one_time_cost: '0',
    monthly: { monthly_730h_commitment_cost_total: '73.00', monthly_730h_cloud_provider_cost: null, monthly_730h_archera_premium: null,
      monthly_730h_gross_savings: null, monthly_730h_net_savings: null, monthly_730h_covered_on_demand_cost: null },
    ...over,
  },
});

type QuoteRoute = Parameters<Page['route']>[1];
interface Sent { url: string; method: string; body: string | null; headers: Record<string, string> }

async function fixture(page: Page, opts: { configured: boolean; quoteRoute?: QuoteRoute }) {
  const foreign: string[] = [];
  const quoteCalls: string[] = [];
  const statusCalls: string[] = [];
  const approves: Sent[] = [];
  const origin = new URL(test.info().project.use.baseURL ?? 'http://localhost:4173').origin;
  page.on('request', r => { if (!r.url().startsWith('data:') && new URL(r.url()).origin !== origin) foreign.push(r.url()); });
  await seedAuth(page);
  await mockApi(page);
  const row = {
    purchase_id: ID, timestamp: new Date().toISOString(), provider: 'aws', service: 'savings-plans-ec2instance', resource_type: 'm5', region: 'us-east-1',
    count: 1, term: 1, upfront_cost: 0, monthly_cost: 73, estimated_savings: 10, offering_class: 'standard', status: 'pending',
    account_id: 'acct-001', created_by_user_id: 'user-smoke',
  };
  await page.route('**/api/auth/me/permissions', route => route.fulfill({ json: { permissions:
    ['admin', 'approve-any', 'cancel-any'].map(verb => ({ action: verb, resource: verb === 'admin' ? '*' : 'purchases' })) } }));
  await page.route('**/api/info/deployment', route => route.fulfill({ json: {} }));
  await page.route('**/api/history**', route => route.fulfill({ json: { summary: {}, purchases: [row] } }));
  await page.route('**/api/insurance/status', r => { statusCalls.push(r.request().url()); return r.fulfill({ json: { configured: opts.configured, missing: [] } }); });
  await page.route('**/api/insurance/executions/**', async r => {
    quoteCalls.push(r.request().url());
    await (opts.quoteRoute ?? (route => route.fulfill({ json: quote() })))(r, r.request());
  });
  await page.route('**/api/purchases/**', async route => {
    const req = route.request();
    if (req.method() === 'POST') {
      approves.push({ url: req.url(), method: req.method(), body: req.postData(), headers: req.headers() });
      row.status = 'approved';
      await route.fulfill({ json: { status: 'approved' } });
    } else {
      await route.fulfill({ json: DETAILS });
    }
  });
  return { foreign, quoteCalls, statusCalls, approves };
}

async function openApproval(page: Page): Promise<void> {
  await page.goto('/purchases/history');
  await page.locator('#purchases-approval-queue .history-approve-btn').click();
  await expect(page.locator('.modal-confirm-body')).toContainText('m5');
}

async function approve(page: Page, approves: Sent[]): Promise<Sent> {
  await page.locator('.modal-confirm-actions button').last().click();
  await expect.poll(() => approves.length).toBe(1);
  return approves[0]!;
}

async function baselineApprove(page: Page): Promise<Sent> {
  const other = await page.context().newPage();
  const t = await fixture(other, { configured: false });
  await openApproval(other);
  const sent = await approve(other, t.approves);
  await other.close();
  return sent;
}

const checkBtn = (page: Page) => page.getByRole('button', { name: 'Check Archera quote' });

test('gate off: no control and no quote request', async ({ page }) => {
  const t = await fixture(page, { configured: false });
  await openApproval(page);
  await expect(page.locator('.approval-archera')).toHaveCount(0);
  expect(t.quoteCalls).toEqual([]);
});

test('eligible row: nothing before the click, then figures, the approved hourly and the disclosures', async ({ page }) => {
  const t = await fixture(page, { configured: true });
  await openApproval(page);
  await expect(checkBtn(page)).toBeVisible();
  expect(t.quoteCalls).toEqual([]);
  await checkBtn(page).click();
  const box = page.locator('.approval-archera');
  await expect(box.getByText('Not a guarantee (fixture).')).toBeVisible();
  await expect(box.getByText('Sponsorship (fixture).')).toBeVisible();
  await expect(box.getByText('73.00')).toBeVisible();
  await expect(box.locator('.approval-archera-label')).toContainText('AWS Prod');
  await expect(box.locator('.approval-archera-status')).toContainText('Quoted hourly commitment 0.10, the amount approved 0.1');
  await expect(checkBtn(page)).toBeFocused();
  expect(t.quoteCalls).toEqual([new URL(`/api/insurance/executions/${ID}/recommendations/${REC}`, page.url()).href]);
  expect(t.foreign).toEqual([]);
});

test('identity mismatch hides the figures', async ({ page }) => {
  await fixture(page, { configured: true, quoteRoute: r => r.fulfill({ json: quote({ hourly_selected_commitment: '0.11' }) }) });
  await openApproval(page);
  await checkBtn(page).click();
  await expect(page.locator('.approval-archera-status')).toContainText('does not match this purchase');
  await expect(page.locator('.approval-archera')).not.toContainText('73.00');
});

for (const [name, route] of [
  ['500', (r: Parameters<QuoteRoute>[0]) => r.fulfill({ status: 500, body: 'boom' })],
  ['429', (r: Parameters<QuoteRoute>[0]) => r.fulfill({ status: 429, headers: { 'Retry-After': '60' }, json: { error: 'too many requests' } })],
  ['hang', () => new Promise<void>(() => undefined)],
] as const) {
  test(`a ${name} quote leaves Approve usable and the approve request byte-identical`, async ({ page }) => {
    const baseline = await baselineApprove(page);
    const t = await fixture(page, { configured: true, quoteRoute: route as QuoteRoute });
    await openApproval(page);
    await checkBtn(page).click();
    if (name === 'hang') await expect(page.locator('.approval-archera-status')).toContainText('Loading Archera quote');
    else await expect(page.locator('.approval-archera-status')).toContainText('Archera quote unavailable. Your purchase is not affected.');
    await expect(page.locator('.modal-confirm-actions button').last()).toBeEnabled();
    const sent = await approve(page, t.approves);
    expect(sent).toEqual(baseline);
    expect(sent.body).toBeNull();
  });
}

test('a hanging gate status does not delay or block the approval', async ({ page }) => {
  const t = await fixture(page, { configured: true });
  await page.route('**/api/insurance/status', () => new Promise<void>(() => undefined));
  await openApproval(page);
  await expect(page.locator('.approval-archera')).toHaveCount(0);
  await approve(page, t.approves);
});

test('404 (unknown, unselected or out-of-scope rec) is quiet: no error alert and no unavailable text', async ({ page }) => {
  await fixture(page, { configured: true, quoteRoute: r => r.fulfill({ status: 404, json: { error: 'not found' } }) });
  await openApproval(page);
  await checkBtn(page).click();
  await expect(page.locator('.approval-archera-status')).toHaveText('No Archera quote');
  await expect(page.getByRole('alert')).toHaveCount(0);
});

test('403 removes the control and shows nothing', async ({ page }) => {
  await fixture(page, { configured: true, quoteRoute: r => r.fulfill({ status: 403, json: { error: 'forbidden' } }) });
  await openApproval(page);
  await checkBtn(page).click();
  await expect(page.locator('.approval-archera')).toHaveCount(0);
  await expect(page.getByRole('alert')).toHaveCount(0);
  await expect(page.locator('.modal-confirm-actions .btn-secondary')).toBeFocused();
});

test('closing the dialog aborts a hanging quote request', async ({ page }) => {
  const aborted: string[] = [];
  page.on('requestfailed', r => { if (r.url().includes('/api/insurance/executions/')) aborted.push(r.url()); });
  await fixture(page, { configured: true, quoteRoute: () => new Promise<void>(() => undefined) });
  await openApproval(page);
  await checkBtn(page).click();
  await expect(page.locator('.approval-archera-status')).toContainText('Loading Archera quote');
  await page.keyboard.press('Escape');
  await expect(page.locator('.modal-confirm-backdrop')).toHaveCount(0);
  await expect.poll(() => aborted.length).toBe(1);
});

test('an approval opened from the emailed link gets no control and no insurance request', async ({ page }) => {
  const t = await fixture(page, { configured: true });
  await page.route(`**/api/purchases/approve/${ID}/details`, route => route.fulfill({ json: DETAILS }));
  await page.goto(`/purchases/approve/${ID}?token=fixture-token`);
  await expect(page.locator('.modal-confirm-body')).toContainText('m5');
  await expect(page.locator('.approval-archera')).toHaveCount(0);
  await page.waitForTimeout(300);
  expect(t.quoteCalls).toEqual([]);
  expect(t.statusCalls).toEqual([]);
});

test('mobile width keeps the control inside the dialog', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await fixture(page, { configured: true });
  await openApproval(page);
  await checkBtn(page).click();
  await expect(page.locator('.approval-archera')).toContainText('73.00');
  const dialog = await page.locator('.modal-confirm').boundingBox();
  const btn = await checkBtn(page).boundingBox();
  expect(btn!.x).toBeGreaterThanOrEqual(dialog!.x);
  expect(btn!.x + btn!.width).toBeLessThanOrEqual(dialog!.x + dialog!.width);
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});

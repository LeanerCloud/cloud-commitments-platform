/**
 * Archera quote inside the single-recommendation purchase modal (issue #799).
 * Fixture-based: API responses are mocked with page.route, so this proves the
 * render and isolation paths only. No live Archera calls.
 */
import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

const ROW = {
  id: 'sp-1', provider: 'aws', cloud_account_id: 'acct-001', service: 'savings-plans-ec2instance', resource_type: 'm5',
  region: 'us-east-1', count: 1, term: 1, payment: 'no-upfront', savings: 100, upfront_cost: 0, monthly_cost: 73,
  on_demand_monthly: 173, effective_savings_pct: 30,
  details: { plan_type: 'EC2Instance', instance_family: 'm5', hourly_commitment: 0.1, offering_id: 'o-1', region: 'us-east-1' },
};
const quote = (over: Record<string, unknown> = {}) => ({
  recommendation_id: ROW.id, status: 'resource_associated', reason: 'identity_unproven', amount_provenance: 'stored_decimal_only',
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

async function openModal(page: Page, opts: { configured: boolean; quoteRoute?: QuoteRoute; rows?: unknown[] }) {
  const foreign: string[] = [];
  const quoteCalls: string[] = [];
  const executeBodies: string[] = [];
  const origin = new URL(test.info().project.use.baseURL ?? 'http://localhost:4173').origin;
  page.on('request', r => { if (!r.url().startsWith('data:') && new URL(r.url()).origin !== origin) foreign.push(r.url()); });
  const api = await mockApi(page);
  await seedAuth(page);
  const rows = opts.rows ?? [ROW];
  await page.route(/\/api\/recommendations(?:\?.*)?$/, route => route.fulfill({ json: {
    recommendations: rows, summary: { total_recommendations: rows.length, total_upfront_cost: 0, potential_monthly_savings: 100, avg_payback_months: 6 }, regions: ['us-east-1'],
  } }));
  await page.route('**/api/accounts/*/service-overrides', route => route.fulfill({ json: [] }));
  await page.route('**/api/insurance/status', r => r.fulfill({ json: { configured: opts.configured, missing: [] } }));
  await page.route('**/api/insurance/recommendations/*', async r => {
    quoteCalls.push(r.request().url());
    await (opts.quoteRoute ?? (route => route.fulfill({ json: quote() })))(r, r.request());
  });
  await page.route('**/api/purchases/execute', async r => {
    executeBodies.push(r.request().postData() ?? '');
    await r.fulfill({ json: { execution_id: 'exec-1', status: 'completed', total_savings: 0, total_upfront: 0, results: [] } });
  });
  await page.goto('/opportunities');
  await page.locator(`tr.recommendation-row[data-rec-id="${ROW.id}"]`).getByRole('checkbox', { name: /^Select / }).check();
  await page.locator('#bulk-purchase-btn').click();
  await expect(page.locator('#purchase-details')).toContainText(ROW.resource_type);
  return { api, foreign, quoteCalls, executeBodies };
}

async function baselineBody(page: Page): Promise<string> {
  const other = await page.context().newPage();
  const t = await openModal(other, { configured: false });
  const body = await purchase(other, t.executeBodies);
  await other.close();
  return body;
}

async function purchase(page: Page, bodies: string[]): Promise<string> {
  await page.locator('#execute-purchase-btn').click();
  const confirm = page.locator('.confirm-dialog, [role="alertdialog"], [role="dialog"]').filter({ hasText: 'for approval?' }).last();
  await confirm.getByRole('button').filter({ hasNotText: /cancel/i }).last().click();
  await expect.poll(() => bodies.length).toBe(1);
  return bodies[0]!;
}

test('gate off: no control and no quote request', async ({ page }) => {
  const t = await openModal(page, { configured: false });
  await expect(page.locator('.purchase-archera-btn')).toHaveCount(0);
  expect(t.quoteCalls).toEqual([]);
});

test('eligible row: click shows figures, hourly beside the row and the disclosures', async ({ page }) => {
  const t = await openModal(page, { configured: true });
  const btn = page.getByRole('button', { name: 'Check Archera quote' });
  await expect(btn).toBeVisible();
  expect(t.quoteCalls).toEqual([]);
  await btn.click();
  const box = page.locator('.purchase-archera');
  await expect(box.getByText('Not a guarantee (fixture).')).toBeVisible();
  await expect(box.getByText('Sponsorship (fixture).')).toBeVisible();
  await expect(box.getByText('73.00')).toBeVisible();
  await expect(box.locator('.purchase-archera-status')).toContainText('0.10');
  await expect(btn).toBeFocused();
  expect(t.quoteCalls).toHaveLength(1);
  expect(t.quoteCalls[0]).toContain(`/insurance/recommendations/${ROW.id}`);
  expect(t.foreign).toEqual([]);
});

test('ineligible row has no control and no request', async ({ page }) => {
  const other = { ...ROW, service: 'ec2', details: undefined };
  const t = await openModal(page, { configured: true, rows: [other] });
  await expect(page.locator('.purchase-archera-btn')).toHaveCount(0);
  expect(t.quoteCalls).toEqual([]);
});

test('identity mismatch hides the figures', async ({ page }) => {
  await openModal(page, { configured: true, quoteRoute: r => r.fulfill({ json: quote({ hourly_selected_commitment: '0.11' }) }) });
  await page.getByRole('button', { name: 'Check Archera quote' }).click();
  await expect(page.locator('.purchase-archera-status')).toContainText('does not match this purchase');
  await expect(page.locator('.purchase-archera')).not.toContainText('73.00');
});

test('a 500 quote leaves the execute body byte-identical to a no-quote run', async ({ page }) => {
  const baseline = await baselineBody(page);
  const t = await openModal(page, { configured: true, quoteRoute: r => r.fulfill({ status: 500, body: 'boom' }) });
  await page.getByRole('button', { name: 'Check Archera quote' }).click();
  await expect(page.locator('.purchase-archera-status')).toContainText('Archera quote unavailable. Your purchase is not affected.');
  await expect(page.locator('#execute-purchase-btn')).toBeEnabled();
  expect(await purchase(page, t.executeBodies)).toBe(baseline);
});

test('a hanging quote leaves the purchase usable and its body unchanged', async ({ page }) => {
  const baseline = await baselineBody(page);
  const t = await openModal(page, { configured: true, quoteRoute: () => new Promise<void>(() => undefined) });
  await page.getByRole('button', { name: 'Check Archera quote' }).click();
  await expect(page.locator('.purchase-archera-status')).toContainText('Loading Archera quote');
  await expect(page.locator('#execute-purchase-btn')).toBeEnabled();
  expect(await purchase(page, t.executeBodies)).toBe(baseline);
});

test('closing the modal clears the result', async ({ page }) => {
  await openModal(page, { configured: true });
  await page.getByRole('button', { name: 'Check Archera quote' }).click();
  await expect(page.locator('.purchase-archera')).toContainText('73.00');
  await page.locator('#close-purchase-modal-btn').click();
  await page.locator('#bulk-purchase-btn').click();
  await expect(page.locator('.purchase-archera')).not.toContainText('73.00');
});

test('closing the modal aborts a hanging quote request', async ({ page }) => {
  const aborted: string[] = [];
  page.on('requestfailed', r => { if (r.url().includes('/api/insurance/recommendations/')) aborted.push(r.url()); });
  await openModal(page, { configured: true, quoteRoute: () => new Promise<void>(() => undefined) });
  await page.getByRole('button', { name: 'Check Archera quote' }).click();
  await expect(page.locator('.purchase-archera-status')).toContainText('Loading Archera quote');
  await page.locator('#close-purchase-modal-btn').click();
  await expect.poll(() => aborted.length).toBe(1);
});

test('select-all unticking clears the figures and disables the button', async ({ page }) => {
  await openModal(page, { configured: true });
  const btn = page.getByRole('button', { name: 'Check Archera quote' });
  await btn.click();
  await expect(page.locator('.purchase-archera')).toContainText('73.00');
  await page.locator('#purchase-modal-select-all').uncheck();
  await expect(page.locator('.purchase-archera')).not.toContainText('73.00');
  await expect(btn).toBeDisabled();
  await page.locator('#purchase-modal-select-all').check();
  await expect(btn).toBeEnabled();
});

test('mobile width keeps the control inside the viewport', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openModal(page, { configured: true });
  const btn = page.getByRole('button', { name: 'Check Archera quote' });
  await btn.scrollIntoViewIfNeeded();
  await expect(btn).toBeVisible();
});

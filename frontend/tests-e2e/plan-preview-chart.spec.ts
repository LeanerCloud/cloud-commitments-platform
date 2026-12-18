import { test, expect, type Page } from '@playwright/test';
import { ACCOUNTS, mockApi, PURCHASER_PERMISSIONS, RECS, seedAuth, withPermissions, type PermissionEntry, type SmokeRec } from './fixtures/recs';

// The live plan preview in the Create plan dialog, with POST /api/plans/preview mocked.
const SHOTS = process.env['F8B_SHOTS'];

const step = (n: number, date: string, patch: Record<string, unknown> = {}): Record<string, unknown> => ({
  step: n, date, cum_percent: n * 25, achieved_percent: n * 20, monthly_savings: n * 600, on_demand_monthly: n * 2000,
  commitment_monthly: n * 1400, upfront: 0, step_commitment_total: 4200, no_purchase_reason: null, hidden_until: null,
  delayed: false, held_sp_skipped: false, recurring_monthly: n * 1400, first_expiry: '2027-12-09', ...patch,
});
const OK = {
  amount_status: 'ok', currency: 'USD', note: 'Savings and on-demand amounts are assumed to be in USD, the commitment currency.',
  baseline_on_demand_monthly: 10000, break_even_date: '2026-12-09',
  steps: [step(1, '2026-12-09'), step(2, '2026-12-16'), step(3, '2026-12-23'), step(4, '2026-12-30')],
};
const UNPRICED = (status: string): Record<string, unknown> => ({
  ...OK, amount_status: status, baseline_on_demand_monthly: null, break_even_date: null, first_expiry: null,
  steps: (OK.steps as Array<Record<string, unknown>>).map(s => ({ ...s, achieved_percent: null, monthly_savings: null, on_demand_monthly: null, commitment_monthly: null, upfront: null, recurring_monthly: null, first_expiry: null })),
});

const RECOMMENDATIONS: PermissionEntry[] = [
  { action: 'view', resource: 'plans' }, { action: 'create', resource: 'plans' }, { action: 'view', resource: 'accounts' },
];

interface Opened { created: Array<Record<string, unknown>>; previews: Array<Record<string, unknown>> }

async function openPlan(page: Page, permissions: PermissionEntry[], reply: () => Record<string, unknown>, delayMs = 0): Promise<Opened> {
  await seedAuth(page);
  await mockApi(page);
  await withPermissions(page, permissions, permissions === PURCHASER_PERMISSIONS);
  const opened: Opened = { created: [], previews: [] };
  await page.route('**/api/config', route => route.fulfill({ json: { global: { auto_purchase_enabled: true }, services: {} } }));
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/plans**', async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path.endsWith('/accounts')) await route.fulfill({ json: request.method() === 'GET' ? [ACCOUNTS[0]] : {} });
    else if (path.endsWith('/plans/preview')) {
      opened.previews.push(request.postDataJSON() as Record<string, unknown>);
      if (delayMs) await new Promise(resolve => setTimeout(resolve, delayMs));
      await route.fulfill({ json: reply() });
    } else if (request.method() === 'POST') {
      opened.created.push(request.postDataJSON() as Record<string, unknown>);
      await route.fulfill({ json: { id: 'plan-new' } });
    } else await route.fulfill({ json: { plans: [] } });
  });
  await page.goto('/plans');
  await page.getByRole('button', { name: 'New ladder', exact: true }).click();
  await page.locator('#plan-provider').selectOption('aws');
  await page.locator('#plan-account-search').fill('AWS Prod');
  await page.locator('#plan-account-suggestions').getByText('AWS Prod (acct-001) (111111111111)', { exact: true }).click();
  return opened;
}

const panel = (page: Page) => page.locator('#plan-editor-panel');
const shot = async (page: Page, name: string): Promise<void> => { if (SHOTS) await page.waitForTimeout(1000); if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png` }); };

test('while the preview request is pending the panel says amounts are loading', async ({ page }) => {
  await openPlan(page, PURCHASER_PERMISSIONS, () => OK, 3000);
  const reason = panel(page).locator('[data-editor="reason"]');
  const live = panel(page).locator('[data-editor="status"]');
  await expect(reason).toHaveText('Loading amounts...');
  await expect(live).toHaveText('Loading amounts...');
  await expect(panel(page).locator('.plan-preview-live')).toBeHidden();
  await expect(panel(page).locator('.plan-preview-live')).toBeVisible({ timeout: 10000 });
});

test('a priced preview shows tiles, legend, chart and table, and the footer quotes the same first date', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const { previews } = await openPlan(page, PURCHASER_PERMISSIONS, () => OK);
  await page.locator('label.ramp-option', { hasText: 'Weekly' }).click();
  await page.locator('#plan-max-step-commitment').fill('5000');
  await expect(panel(page).locator('[data-editor="tiles"] [data-kpi="steps"]')).toContainText('4');
  await expect(panel(page).locator('canvas')).toBeVisible();
  await expect(panel(page).getByRole('button', { name: 'Coverage after step' })).toHaveAttribute('aria-pressed', 'true');
  await expect(panel(page).locator('.schedule-preview-scroll')).toBeHidden();
  expect(previews.length).toBeGreaterThan(0);
  expect(previews[previews.length - 1]).toMatchObject({ provider: 'aws', ramp_schedule: 'weekly-25pct', notification_days_before: 3, target_accounts: [ACCOUNTS[0]!.id] });
  expect(previews[previews.length - 1]).not.toHaveProperty('name');
  // One date set: the footer quotes the preview's first date, and the panel keeps no hidden-dates class.
  await expect(page.locator('#plan-armed-summary-text')).toContainText('First purchase on or after Dec 9, 2026');
  expect(await page.locator('#plan-modal').getAttribute('class') ?? '').not.toContain('plan-footer-has-dates');
  await panel(page).locator('summary', { hasText: 'View as table' }).click();
  await expect(panel(page).locator('#plan-preview-chart-table tbody tr')).toHaveCount(4);
  await shot(page, 'priced-1440-light');
});

test('keyboard toggles a series and the choice survives a reload', async ({ page }) => {
  await openPlan(page, PURCHASER_PERMISSIONS, () => OK);
  const chip = panel(page).getByRole('button', { name: 'Monthly savings' });
  await chip.focus();
  await page.keyboard.press('Enter');
  await expect(chip).toHaveAttribute('aria-pressed', 'false');
  await expect(chip).toBeFocused();
  // The session draft reopens the dialog with its accounts, so the preview prices again after a reload.
  await page.reload();
  await expect(page.locator('#plan-modal')).toBeVisible();
  await expect(panel(page).getByRole('button', { name: 'Monthly savings' })).toHaveAttribute('aria-pressed', 'false');
});

test('no recommendations: the reason shows with the coverage-only staircase', async ({ page }) => {
  await openPlan(page, PURCHASER_PERMISSIONS, () => UNPRICED('no_recommendations'));
  await expect(panel(page).locator('[data-editor="reason"]')).toHaveText('Amount unavailable: no current recommendations match this provider, service, term, payment and these accounts.');
  await expect(panel(page).locator('[data-preview-step]')).toHaveCount(1);
  await expect(panel(page).locator('canvas')).toBeHidden();
  await shot(page, 'fallback-no-recommendations');
});

test('coverage 0 sends no request and draws no chart', async ({ page }) => {
  const { previews } = await openPlan(page, PURCHASER_PERMISSIONS, () => OK);
  await expect(panel(page).locator('canvas')).toBeVisible();
  const before = previews.length;
  await page.locator('#plan-coverage').fill('0');
  await expect(panel(page).locator('canvas')).toBeHidden();
  await page.waitForTimeout(600);
  expect(previews.length).toBe(before);
});

test('Savings Plans weekly: delayed steps are buys with a held-until note', async ({ page }) => {
  const delayed = { ...OK, steps: [step(1, '2026-12-09'), step(2, '2026-12-19', { delayed: true, hidden_until: '2026-12-16' })] };
  await openPlan(page, PURCHASER_PERMISSIONS, () => delayed);
  await page.locator('#plan-auto-purchase').uncheck();
  await page.locator('#plan-service').selectOption('savings-plans-compute');
  await panel(page).locator('summary', { hasText: 'View as table' }).click();
  await expect(panel(page).locator('#plan-preview-chart-table')).toContainText('Held until Dec 16, 2026 by the Savings Plans grace period; buys on Dec 19, 2026.');
});

test('a user without view:recommendations gets no preview and can still save', async ({ page }) => {
  const { created, previews } = await openPlan(page, RECOMMENDATIONS, () => OK);
  await expect(panel(page).locator('[data-editor="reason"]')).toHaveText('Amount unavailable: you need permission to view recommendations.');
  await expect(panel(page).locator('[data-preview-step]')).toHaveCount(1);
  await page.getByRole('button', { name: 'Save ladder', exact: true }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(previews).toHaveLength(0);
  expect(created[0]).toMatchObject({ auto_purchase: false });
});

test('a slow answer after a notice change never leaves two different first-purchase dates on screen', async ({ page }) => {
  let release: () => void = () => undefined;
  const gate = new Promise<void>(resolve => { release = resolve; });
  let calls = 0;
  await openPlan(page, PURCHASER_PERMISSIONS, () => OK);
  await page.route('**/api/plans/preview', async route => {
    calls++;
    if (calls > 1) await gate;
    await route.fulfill({ json: OK });
  });
  await page.locator('label.ramp-option', { hasText: 'Weekly' }).click();
  await page.locator('#plan-max-step-commitment').fill('5000');
  await expect(panel(page).locator('[data-kpi="first-purchase"]')).toContainText('Dec 9, 2026');
  await page.locator('#plan-notify-days').fill('10');
  // While the new answer is pending the priced block is gone and the staircase (same rule as the footer) is the only date set.
  await expect(panel(page).locator('[data-kpi="first-purchase"]')).toBeHidden();
  await expect(panel(page).locator('canvas')).toBeHidden();
  await expect(panel(page).locator('[data-editor="summary"]')).toBeVisible();
  await expect(panel(page).locator('[data-editor="summary"]')).not.toContainText('2026-12-09');
  await expect(page.locator('#plan-armed-summary-text')).not.toContainText('Dec 9, 2026');
  release();
  await expect(panel(page).locator('[data-kpi="first-purchase"]')).toBeVisible();
});

test('a ladder from selected recommendations previews with its groups', async ({ page }) => {
  await seedAuth(page);
  await mockApi(page);
  await withPermissions(page, PURCHASER_PERMISSIONS, true);
  const previews: Array<Record<string, unknown>> = [];
  await page.route('**/api/plans/preview', route => { previews.push(route.request().postDataJSON() as Record<string, unknown>); return route.fulfill({ json: OK }); });
  await page.goto('/');
  await page.getByRole('link', { name: 'Opportunities', exact: true }).click();
  await expect(page.locator('.recommendations-filter-live')).toContainText(`Showing ${RECS.length} of ${RECS.length} recommendations`);
  const selected = RECS.find(rec => rec.id === 'r01') as SmokeRec;
  await page.locator(`tr.recommendation-row[data-rec-id="${selected.id}"]`).getByRole('checkbox', { name: /^Select / }).check();
  await page.getByRole('button', { name: 'Ladder 1 selected' }).click();
  const modal = page.getByRole('dialog', { name: 'New ladder' });
  await expect(modal).toBeVisible();
  await expect(panel(page).locator('canvas')).toBeVisible();
  await expect(panel(page).locator('[data-editor="tiles"] [data-kpi="steps"]')).toContainText('4');
  const body = previews[previews.length - 1]!;
  expect(body['groups']).toEqual([expect.objectContaining({ provider: selected.provider, service: selected.service, recommendation_ids: [selected.id] })]);
  expect(body['target_accounts']).toEqual([selected.cloud_account_id]);
  expect(body).not.toHaveProperty('provider');
});

for (const [width, height] of [[1440, 900], [390, 844]] as const) for (const scheme of ['light', 'dark'] as const) {
  test(`renders at ${width} px without sideways page scroll (${scheme})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme });
    await page.setViewportSize({ width, height });
    await openPlan(page, PURCHASER_PERMISSIONS, () => OK);
    await expect(panel(page).locator('canvas')).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await panel(page).getByRole('button', { name: 'Planned ramp' }).focus();
    await shot(page, `priced-${width}-${scheme}`);
    if (SHOTS) await panel(page).locator('.plan-preview-chart-box').screenshot({ path: `${SHOTS}/chart-${width}-${scheme}.png` });
  });
}

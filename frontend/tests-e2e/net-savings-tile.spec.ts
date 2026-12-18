/**
 * H5: the headline "Potential Monthly Savings" tile nets RI overlap where the
 * backend derived net_savings, identically on Home and Opportunities, and says
 * so when it could not net. The formula is an estimate, unverified against
 * live Cost Explorer.
 */
import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth, RECS } from './fixtures/recs';

const EC2 = RECS.find((r) => r.service === 'ec2')!;

async function setup(page: Page, spExtra: Record<string, unknown>): Promise<void> {
  await seedAuth(page);
  await mockApi(page);
  const rows = [
    { ...EC2, id: 'sp1', service: 'savingsplans', resource_type: 'Compute', savings: 1000, ...spExtra },
    { ...EC2, id: 'ec2a', savings: 200 },
  ];
  await page.route('**/api/recommendations*', (route) =>
    route.fulfill({ json: { recommendations: rows, summary: {}, regions: ['us-east-1'] } }));
  await page.route('**/api/config', (route) =>
    route.fulfill({ json: { global: { enabled_providers: ['aws'] }, services: {} } }));
  await page.route('**/api/dashboard/upcoming', (route) => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/dashboard/summary**', (route) =>
    route.fulfill({
      json: {
        potential_monthly_savings: 0, total_recommendations: 2, active_commitments: 0,
        committed_monthly: 0, current_coverage: 0, target_coverage: 80, ytd_savings: 0, by_service: {},
      },
    }));
}

const homeTile = (page: Page) => page.locator('#summary [data-kpi="savings"]');
const oppTile = (page: Page) => page.locator('#recommendations-summary [data-kpi="savings"]');

test('Home and Opportunities show the same net tile with the gross figure in the tooltip', async ({ page }) => {
  await setup(page, { net_savings: 600 });

  await page.goto('/home');
  await expect(homeTile(page).locator('h3')).toHaveText('Potential Monthly Savings (net of RI overlap)');
  await expect(homeTile(page).locator('.kpi-tile-value')).toHaveText('$800');
  await expect(homeTile(page)).toHaveAttribute('title', /Gross: \$1,200/);
  const homeTitle = await homeTile(page).getAttribute('title');

  await page.goto('/opportunities');
  await expect(oppTile(page).locator('h3')).toHaveText('Potential Monthly Savings (net of RI overlap)');
  await expect(oppTile(page).locator('.kpi-tile-value')).toHaveText('$800');
  await expect(oppTile(page)).toHaveAttribute('title', /Gross: \$1,200/);
  await expect(oppTile(page)).toHaveAttribute('title', /unverified against live Cost Explorer/);
  await expect(oppTile(page)).toHaveAttribute('title', homeTitle ?? '');
  expect(homeTitle).toMatch(/Unscaled by the coverage cap/);
});

test('a net_savings_reason keeps the gross sum and says it was not netted', async ({ page }) => {
  await setup(page, { net_savings: null, net_savings_reason: 'zero_covered' });

  await page.goto('/home');
  await expect(homeTile(page).locator('h3')).toHaveText('Potential Monthly Savings (not netted for RI overlap)');
  await expect(homeTile(page).locator('.kpi-tile-value')).toHaveText('$1,200');

  await page.goto('/opportunities');
  await expect(oppTile(page).locator('h3')).toHaveText('Potential Monthly Savings (not netted for RI overlap)');
  await expect(oppTile(page).locator('.kpi-tile-value')).toHaveText('$1,200');
});

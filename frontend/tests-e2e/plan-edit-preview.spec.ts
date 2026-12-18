import { test, expect, type Page } from '@playwright/test';
import { OK } from './fixtures/plan-preview';
import { ACCOUNTS, mockApi, PURCHASER_PERMISSIONS, seedAuth, withPermissions } from './fixtures/recs';

const PLAN_ID = '11111111-1111-1111-1111-111111111111';

// Edit of a ladder built from selected recommendations: its services cannot be rebuilt from the form,
// so the preview names the stored ladder with plan_id. A ladder already in progress keeps the staircase.
const boundPlan = (currentStep: number): Record<string, unknown> => ({
  id: PLAN_ID, name: 'Bound ladder', enabled: true, auto_purchase: false, notification_days_before: 3,
  services: { 'aws/ec2#g1': { provider: 'aws', service: 'ec2', group_id: 'g1', enabled: true, term: 1, payment: 'no-upfront', coverage: 80, bound_count: 2 } },
  ramp_schedule: { type: 'weekly', allocation_mode: 'bound_groups', current_step: currentStep, total_steps: 4, step_interval_days: 7, percent_per_step: 25 },
});

async function openEdit(page: Page, plan: Record<string, unknown>): Promise<Array<Record<string, unknown>>> {
  const previews: Array<Record<string, unknown>> = [];
  await seedAuth(page);
  await mockApi(page);
  await withPermissions(page, PURCHASER_PERMISSIONS, true);
  await page.route('**/api/config', route => route.fulfill({ json: { global: { auto_purchase_enabled: true }, services: {} } }));
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/plans**', async route => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith('/plans/preview')) {
      previews.push(route.request().postDataJSON() as Record<string, unknown>);
      await route.fulfill({ json: OK });
    } else if (path.endsWith('/accounts')) await route.fulfill({ json: [ACCOUNTS[0]] });
    else if (path.endsWith('/' + PLAN_ID)) await route.fulfill({ json: plan });
    else await route.fulfill({ json: { plans: [plan] } });
  });
  await page.goto('/plans');
  await page.locator(`[data-action="edit-plan"][data-id="${PLAN_ID}"]`).click();
  await expect(page.locator('#plan-modal')).toBeVisible();
  return previews;
}

const panel = (page: Page) => page.locator('#plan-editor-panel');

test('Edit of a bound ladder not started prices the preview through plan_id', async ({ page }) => {
  const previews = await openEdit(page, boundPlan(0));
  await expect(panel(page).locator('[data-editor="tiles"] [data-kpi="steps"]')).toContainText('4');
  await expect(panel(page).locator('canvas')).toBeVisible();
  expect(previews.length).toBeGreaterThan(0);
  const body = previews[previews.length - 1]!;
  expect(body).toMatchObject({ plan_id: PLAN_ID, ramp_schedule: 'weekly-25pct', target_accounts: [ACCOUNTS[0]!.id] });
  expect(body).not.toHaveProperty('provider');
  expect(body).not.toHaveProperty('groups');
});

test('Edit of a bound ladder in progress sends no preview and says so', async ({ page }) => {
  const previews = await openEdit(page, boundPlan(2));
  await expect(panel(page).locator('[data-editor="reason"]')).toHaveText('Amounts are not shown for a ladder already in progress.');
  expect(previews).toHaveLength(0);
});

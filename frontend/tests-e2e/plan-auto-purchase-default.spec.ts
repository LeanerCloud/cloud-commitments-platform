import { test, expect, type Page } from '@playwright/test';
import { ACCOUNTS, mockApi, PURCHASER_PERMISSIONS, seedAuth, trackPermissionFallback, withPermissions, type PermissionEntry, mockPlanPreviewEmpty } from './fixtures/recs';

const SAVE = 'Save ladder';

// permissions: a loaded set, or 'failing' for a permissions endpoint that answers 500.
type Refusal = { status: number; error: string; code?: string };
interface PlanOptions { global?: Record<string, unknown>; refusals?: Refusal[] }

async function openNewPlan(page: Page, permissions: PermissionEntry[] | 'failing' = PURCHASER_PERMISSIONS, options: PlanOptions = {}): Promise<Array<Record<string, unknown>>> {
  await seedAuth(page);
  await mockApi(page);
  if (permissions === 'failing') await page.route('**/api/auth/me/permissions', route => route.fulfill({ status: 500, json: { error: 'boom' } }));
  else await withPermissions(page, permissions, permissions === PURCHASER_PERMISSIONS);
  const created: Array<Record<string, unknown>> = [];
  await page.route('**/api/config', route => route.fulfill({ json: { global: options.global ?? { auto_purchase_enabled: true }, services: {} }, }));
  const refusals = [...(options.refusals ?? [])];
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/plans**', async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path.endsWith('/accounts')) await route.fulfill({ json: request.method() === 'GET' ? [ACCOUNTS[0]] : {} });
    else if (request.method() === 'POST') {
      created.push(request.postDataJSON() as Record<string, unknown>);
      const refusal = refusals.shift();
      if (refusal) await route.fulfill({ status: refusal.status, json: { error: refusal.error, ...(refusal.code ? { code: refusal.code } : {}) } });
      else await route.fulfill({ json: { id: 'plan-new', ...created[created.length - 1] } });
    } else await route.fulfill({ json: { plans: [] } });
  });
  await mockPlanPreviewEmpty(page);
  await page.goto('/plans');
  await page.getByRole('button', { name: 'New ladder', exact: true }).click();
  await page.locator('#plan-provider').selectOption('aws');
  await page.locator('#plan-account-search').fill('AWS Prod');
  await page.locator('#plan-account-suggestions').getByText('AWS Prod (acct-001) (111111111111)', { exact: true }).click();
  return created;
}

test('a purchaser gets Auto-Purchase ticked and must enter a limit before saving', async ({ page }) => {
  const fallback = trackPermissionFallback(page);
  const created = await openNewPlan(page);
  await expect(page.locator('#plan-auto-purchase')).toBeChecked();
  expect(fallback).toEqual([]);
  await expect(page.getByRole('button', { name: SAVE, exact: true })).toBeDisabled();
  await expect(page.locator('#plan-cap-gate')).toHaveText('Enter an automatic buying limit, or untick Auto-Purchase to create a manual ladder.');
  await page.locator('#plan-max-step-commitment').fill('5000');
  await expect(page.locator('#plan-cap-gate')).toBeHidden();
  await page.getByRole('button', { name: SAVE, exact: true }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(created[0]).toMatchObject({ auto_purchase: true, enabled: true, max_step_commitment: 5000 });
});

test('a user without execute:purchases gets it unticked and can save a manual ladder', async ({ page }) => {
  const created = await openNewPlan(page, [
    { action: 'view', resource: 'plans' }, { action: 'create', resource: 'plans' },
    { action: 'view', resource: 'recommendations' }, { action: 'view', resource: 'accounts' },
  ]);
  await expect(page.locator('#plan-auto-purchase')).not.toBeChecked();
  await expect(page.locator('#plan-cap-gate')).toBeHidden();
  await page.getByRole('button', { name: SAVE, exact: true }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(created[0]).toMatchObject({ auto_purchase: false, max_step_commitment: null });
});

test('Savings Plans with a weekly ramp blocks Save while Auto-Purchase is on', async ({ page }) => {
  const created = await openNewPlan(page);
  await page.locator('#plan-max-step-commitment').fill('5000');
  await page.locator('#plan-service').selectOption('savings-plans-compute');
  await page.locator('label.ramp-option', { hasText: 'Weekly' }).click();
  await expect(page.locator('#plan-sp-gate')).toHaveText('Savings Plans need the Immediate ramp while Auto-Purchase is on. Choose Immediate, or untick Auto-Purchase.');
  await expect(page.getByRole('button', { name: SAVE, exact: true })).toBeDisabled();
  await page.locator('label.ramp-option', { hasText: 'Full coverage at once' }).click();
  await expect(page.locator('#plan-sp-gate')).toBeHidden();
  await page.getByRole('button', { name: SAVE, exact: true }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(created[0]).toMatchObject({ auto_purchase: true, ramp_schedule: 'immediate' });
});

test('unknown permissions (the permissions call fails) leave the box unticked even for a Purchaser group member', async ({ page }) => {
  const fallback = trackPermissionFallback(page);
  const created = await openNewPlan(page, 'failing');
  expect(fallback).toHaveLength(1);
  await expect(page.locator('#plan-auto-purchase')).not.toBeChecked();
  await page.getByRole('button', { name: SAVE, exact: true }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(created[0]).toMatchObject({ auto_purchase: false });
});

test('the armed summary states the limit and date, and does not warn on weekly ramps', async ({ page }) => {
  await openNewPlan(page);
  await page.locator('#plan-max-step-commitment').fill('5000');
  const summary = page.locator('#plan-armed-summary-text');
  await expect(summary).toContainText('Will buy automatically up to $5,000 per step. First purchase on or after');
  await expect(summary).toContainText('(UTC), after a 3-day notice.');
  await expect(page.locator('#plan-armed-warning')).toBeHidden();
  await page.locator('label.ramp-option', { hasText: 'Weekly' }).click();
  await expect(page.locator('#plan-armed-warning')).toBeHidden();
  await page.locator('label.ramp-option', { hasText: 'Full coverage at once' }).click();
  await expect(page.locator('#plan-armed-warning')).toBeHidden();
  await page.locator('#plan-auto-purchase').uncheck();
  await expect(page.locator('#plan-armed-summary')).toBeHidden();
});

test('says the ladder saves but nothing buys while the global switch is off, and states the 4-eyes rule', async ({ page }) => {
  await openNewPlan(page, PURCHASER_PERMISSIONS, { global: { auto_purchase_enabled: false, require_different_approver: true, purchase_delay_hours: 48 } });
  await expect(page.locator('#plan-auto-purchase-state')).toHaveText('Global Auto-Purchase is off. The ladder will save, but no step runs automatically until an admin turns it on.');
  const link = page.locator('#plan-auto-purchase-state a');
  await expect(link).toHaveText('Global Auto-Purchase');
  await expect(link).toHaveAttribute('target', '_blank');
  await expect(link).toHaveAttribute('href', '/admin/purchasing#global-auto-purchase');
  await expect(page.locator('#plan-four-eyes-state')).toHaveText('Each step still waits for a second approver (4-eyes approval is on), plus the purchase delay after approval (48 hours).');
  await page.locator('#plan-max-step-commitment').fill('5000');
  await expect(page.getByRole('button', { name: SAVE, exact: true })).toBeEnabled();
});

test('a refused arm shows inline and "Save as manual ladder" creates it with Auto-Purchase off', async ({ page }) => {
  const created = await openNewPlan(page, PURCHASER_PERMISSIONS, { refusals: [{ status: 403, error: 'permission denied: account scope does not cover this plan' }] });
  await page.locator('#plan-max-step-commitment').fill('5000');
  await page.getByRole('button', { name: SAVE, exact: true }).click();
  const refusal = page.locator('#plan-save-refusal');
  await expect(refusal).toContainText('The ladder was not saved: permission denied: account scope does not cover this plan');
  await expect(refusal).toBeFocused();
  await expect(page.locator('#plan-modal')).toBeVisible();
  await page.getByRole('button', { name: 'Save as manual ladder', exact: true }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(created).toHaveLength(2);
  expect(created[0]).toMatchObject({ auto_purchase: true, enabled: true, max_step_commitment: 5000 });
  expect(created[1]).toEqual({ ...created[0], auto_purchase: false });
});

test('a second 403 on the manual retry shows its message with no button', async ({ page }) => {
  const created = await openNewPlan(page, PURCHASER_PERMISSIONS, { refusals: [{ status: 403, error: 'first refusal' }, { status: 403, error: 'second refusal' }] });
  await page.locator('#plan-max-step-commitment').fill('5000');
  await page.getByRole('button', { name: SAVE, exact: true }).click();
  await page.getByRole('button', { name: 'Save as manual ladder', exact: true }).click();
  await expect(page.locator('#plan-save-refusal')).toContainText('The ladder was not saved: second refusal');
  await expect(page.getByRole('button', { name: 'Save as manual ladder', exact: true })).toBeHidden();
  expect(created).toHaveLength(2);
});

const LEGACY = {
  id: 'legacy-1', name: 'Legacy auto ladder', enabled: false, auto_purchase: true, max_step_commitment: null, notification_days_before: 3,
  services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
  ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0, current_step: 0, total_steps: 1 },
};

test('a legacy ladder with no limit says it will not buy, and enabling it shows the limit message on the card', async ({ page }) => {
  await seedAuth(page);
  await mockApi(page);
  await withPermissions(page, PURCHASER_PERMISSIONS, true);
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/plans**', async route => {
    const request = route.request();
    if (request.method() === 'PATCH') await route.fulfill({ status: 400, json: { error: 'max_step_commitment is required while auto_purchase is enabled', code: 'auto_purchase_requires_cap' } });
    else await route.fulfill({ json: request.url().endsWith('/accounts') ? [] : { plans: [LEGACY] } });
  });
  await page.goto('/plans');
  const card = page.locator('.plan-card', { hasText: 'Legacy auto ladder' });
  await expect(card).toContainText('Auto-Purchase on, no limit: will not buy');
  await card.locator('.slider').click();
  await expect(card.locator('[data-plan-error]')).toHaveText('Set an automatic buying limit or turn off Auto-Purchase before enabling this ladder.');
  await expect(card.locator('[data-action="toggle-plan"]')).not.toBeChecked();
});

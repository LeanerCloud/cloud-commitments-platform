import { test, expect, type Page } from '@playwright/test';
import { ACCOUNTS, mockApi, PURCHASER_PERMISSIONS, seedAuth, trackPermissionFallback, withPermissions, type PermissionEntry } from './fixtures/recs';

const SAVE = 'Save plan';

// permissions: a loaded set, or 'failing' for a permissions endpoint that answers 500.
async function openNewPlan(page: Page, permissions: PermissionEntry[] | 'failing' = PURCHASER_PERMISSIONS): Promise<Array<Record<string, unknown>>> {
  await seedAuth(page);
  await mockApi(page);
  if (permissions === 'failing') await page.route('**/api/auth/me/permissions', route => route.fulfill({ status: 500, json: { error: 'boom' } }));
  else await withPermissions(page, permissions, permissions === PURCHASER_PERMISSIONS);
  const created: Array<Record<string, unknown>> = [];
  await page.route('**/api/config', route => route.fulfill({ json: { global: { auto_purchase_enabled: true }, services: {} } }));
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/plans**', async route => {
    const request = route.request();
    const path = new URL(request.url()).pathname;
    if (path.endsWith('/accounts')) await route.fulfill({ json: request.method() === 'GET' ? [ACCOUNTS[0]] : {} });
    else if (request.method() === 'POST') {
      created.push(request.postDataJSON() as Record<string, unknown>);
      await route.fulfill({ json: { id: 'plan-new', ...created[created.length - 1] } });
    } else await route.fulfill({ json: { plans: [] } });
  });
  await page.goto('/plans');
  await page.getByRole('button', { name: 'New plan', exact: true }).click();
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
  await expect(page.locator('#plan-cap-gate')).toHaveText('Enter an automatic buying limit, or untick Auto-Purchase to create a manual plan.');
  await page.locator('#plan-max-step-commitment').fill('5000');
  await expect(page.locator('#plan-cap-gate')).toBeHidden();
  await page.getByRole('button', { name: SAVE, exact: true }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(created[0]).toMatchObject({ auto_purchase: true, enabled: true, max_step_commitment: 5000 });
});

test('a user without execute:purchases gets it unticked and can save a manual plan', async ({ page }) => {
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

import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth, mockPlanPreviewEmpty } from './fixtures/recs';

const PLAN = { id: 'p1', name: 'Saved ladder', enabled: true, auto_purchase: false, notification_days_before: 3, services: {},
  ramp_schedule: { type: 'weekly', current_step: 1, total_steps: 4, step_interval_days: 7, percent_per_step: 25 } };

async function openPlans(page: Page): Promise<void> {
  await page.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.fallback() : route.abort());
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/plans**', route => route.fulfill({
    json: new URL(route.request().url()).pathname.endsWith('/accounts') ? [] : { plans: [PLAN] },
  }));
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await mockPlanPreviewEmpty(page);
  await page.goto('/');
  await page.locator('.tab-btn[data-tab="plans"]').click(); // a history entry to go Back to
  await expect(page).toHaveURL(/\/plans$/);
}

async function openDirty(page: Page): Promise<void> {
  await openPlans(page);
  await page.locator('#new-plan-btn').click();
  await expect(page.locator('#plan-modal')).toBeVisible();
  await page.locator('#plan-name').fill('Unsaved edit');
}

const prompt = (page: Page) => page.locator('.modal-confirm', { hasText: 'Discard your changes to this ladder?' });

test('a clean ladder form closes at once by Cancel, the X and Escape', async ({ page }) => {
  await openPlans(page);
  for (const close of [
    () => page.locator('#close-plan-modal-btn').click(),
    () => page.locator('#plan-modal .modal-close').click(),
    () => page.keyboard.press('Escape'),
  ]) {
    await page.locator('#new-plan-btn').click();
    await expect(page.locator('#plan-modal')).toBeVisible();
    await close();
    await expect(page.locator('#plan-modal')).toBeHidden();
  }
});

test('Escape on a dirty form asks, focuses Keep editing, and Keep editing leaves the form as it was', async ({ page }) => {
  await openDirty(page);
  await page.keyboard.press('Escape');
  await expect(prompt(page)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Keep editing' })).toBeFocused();
  await page.keyboard.press('Escape'); // inside the prompt: Keep editing, and the form stays
  await expect(prompt(page)).toHaveCount(0);
  await expect(page.locator('#plan-modal')).toBeVisible();
  await expect(page.locator('#plan-name')).toHaveValue('Unsaved edit');
});

test('Cancel and the X ask on a dirty form; Discard changes closes it', async ({ page }) => {
  await openDirty(page);
  await page.locator('#plan-modal .modal-close').click();
  await expect(prompt(page)).toBeVisible();
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await page.locator('#close-plan-modal-btn').click();
  await expect(prompt(page)).toBeVisible();
  await page.getByRole('button', { name: 'Discard changes' }).click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  expect(await page.evaluate(() => sessionStorage.getItem('cudly:plan-form-draft'))).toBeNull();
});

test('Back on a dirty form keeps the page and URL, and asks once', async ({ page }) => {
  await openDirty(page);
  await page.goBack();
  await expect(prompt(page)).toBeVisible();
  await expect(page).toHaveURL(/\/plans$/);
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await expect(page.locator('#plan-name')).toHaveValue('Unsaved edit');
});

test('Back with the discard prompt open means Keep editing: nothing moves and nothing re-asks', async ({ page }) => {
  await openDirty(page);
  await page.locator('#close-plan-modal-btn').click();
  await expect(prompt(page)).toBeVisible();
  await page.goBack();
  await expect(prompt(page)).toHaveCount(0);
  await page.waitForTimeout(300);
  await expect(prompt(page)).toHaveCount(0);
  await expect(page.locator('#plan-modal')).toBeVisible();
  await expect(page).toHaveURL(/\/plans$/);
});

test('Back with a confirm open cancels it and the action does not run', async ({ page }) => {
  await openPlans(page);
  let deletes = 0;
  await page.route('**/api/plans/p1', route => { if (route.request().method() === 'DELETE') deletes++; return route.fulfill({ json: {} }); });
  await page.locator('[data-action="delete-plan"][data-id="p1"]').click();
  await expect(page.locator('.modal-confirm', { hasText: 'Delete this ladder?' })).toBeVisible();
  await page.goBack();
  await expect(page.locator('.modal-confirm')).toHaveCount(0);
  await expect(page).not.toHaveURL(/\/plans$/);
  expect(deletes).toBe(0);
});

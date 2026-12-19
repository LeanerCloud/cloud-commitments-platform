import { test, expect, type Page } from '@playwright/test';
import { ACCOUNTS, mockApi, seedAuth, mockPlanPreviewEmpty } from './fixtures/recs';

const PLAN = { id: 'p1', name: 'Saved ladder', enabled: true, auto_purchase: false, notification_days_before: 3,
  services: { 'aws:ec2': { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
  ramp_schedule: { type: 'weekly', current_step: 0, total_steps: 4, step_interval_days: 7, percent_per_step: 25 } };

async function openPlans(page: Page): Promise<void> {
  await page.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.fallback() : route.abort());
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/plans**', route => {
    const path = new URL(route.request().url()).pathname;
    return route.fulfill({ json: path.endsWith('/accounts') ? [] : path.endsWith('/p1') ? PLAN : { plans: [PLAN] } });
  });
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
  await page.waitForTimeout(300); // the undo of the held step lands after the prompt shows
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

test('Back on a dirty form after a reload still keeps the page', async ({ page }) => {
  await openPlans(page);
  await page.reload();
  await page.locator('#new-plan-btn').click();
  await page.locator('#plan-name').fill('Unsaved edit');
  await page.goBack();
  await expect(prompt(page)).toBeVisible();
  await page.waitForTimeout(300);
  await expect(page).toHaveURL(/\/plans$/);
  await expect(prompt(page)).toBeVisible();
  await expect(page.locator('#plans-tab')).toHaveClass(/active/);
});

test('an Edit whose account chips load after open closes without a prompt', async ({ page }) => {
  await openPlans(page);
  await page.route('**/api/plans/p1/accounts', async route => {
    await new Promise(resolve => setTimeout(resolve, 300));
    await route.fulfill({ json: [ACCOUNTS[0]] });
  });
  await page.locator('[data-action="edit-plan"][data-id="p1"]').click();
  await expect(page.locator('#plan-accounts-selected .account-chip')).toHaveCount(1);
  await page.locator('#close-plan-modal-btn').click();
  await expect(page.locator('#plan-modal')).toBeHidden();
  await expect(page.locator('.modal-confirm')).toHaveCount(0);
});

// Writes the final URL and history length of each failing sequence for the PR evidence; no-op unless asked.
async function logOutcome(page: Page, name: string): Promise<void> {
  const file = process.env['URL_LOG'];
  if (!file) return;
  const history = await page.evaluate(() => window.history.length);
  const { appendFileSync } = await import('node:fs');
  appendFileSync(file, `${name}: final URL ${page.url()}, history.length ${history}\n`);
}

// Finishes both sequences: Back twice onto the Plans entry, then a dirty ladder held through Forward and Back.
async function holdDirtyAcrossHistory(page: Page, name: string): Promise<void> {
  await page.goBack();
  await page.goBack();
  await expect(page).toHaveURL(/\/plans(#.*)?$/);
  await page.locator('#new-plan-btn').click();
  await page.locator('#plan-name').fill('Unsaved edit');
  await page.goForward();
  await expect(prompt(page)).toBeVisible();
  await page.waitForTimeout(300);
  await page.getByRole('button', { name: 'Keep editing' }).click();
  await page.goBack();
  await expect(prompt(page)).toBeVisible();
  await page.waitForTimeout(300);
  await logOutcome(page, name);
  await expect(page).toHaveURL(/\/plans$/);
  await expect(page.locator('#plans-tab')).toHaveClass(/active/);
  await expect(page.locator('#plan-modal')).toBeVisible();
}

test('Back and Forward on a dirty form hold after the skip link was used (no null-state entry)', async ({ page }) => {
  await openPlans(page); // / then Plans
  await page.locator('a.skip-to-main').focus();
  await page.keyboard.press('Enter');
  await page.locator('.tab-btn[data-tab="opportunities"]').click();
  await page.locator('.tab-btn[data-tab="plans"]').click();
  await holdDirtyAcrossHistory(page, 'skip link');
});

test('Back and Forward on a dirty form hold after a "Retried as" link was used', async ({ page }) => {
  await openPlans(page);
  const RETRY = '33333333-3333-3333-3333-333333333333';
  await page.route('**/api/history**', async route => {
    if (new URL(route.request().url()).pathname !== '/api/history') return route.fallback();
    await route.fulfill({ json: { summary: {}, purchases: [{
      purchase_id: '22222222-2222-2222-2222-222222222222', retry_execution_id: RETRY, timestamp: new Date().toISOString(),
      provider: 'aws', service: 'ec2', resource_type: 'm5.large', region: 'us-east-1', count: 1, term: 1, upfront_cost: 0,
      monthly_cost: 50, estimated_savings: 10, status: 'failed', account_id: 'acct-001', created_by_user_id: 'user-smoke',
    }] } });
  });
  await page.locator('.tab-btn[data-tab="purchases"]').click();
  const link = page.locator('a.history-retry-link');
  await expect(link).toBeVisible();
  const entry = () => page.evaluate(() => ({ id: (window.history.state as { id?: number } | null)?.id, length: window.history.length }));
  const before = await entry();
  await link.click();
  await logOutcome(page, `retry link right after the click (entry before: ${JSON.stringify(before)}, after: ${JSON.stringify(await entry())})`);
  expect(await entry()).toEqual(before); // the link must not add an entry without an id
  await page.locator('.tab-btn[data-tab="plans"]').click();
  await page.locator('.tab-btn[data-tab="opportunities"]').click();
  await page.locator('.tab-btn[data-tab="plans"]').click();
  await holdDirtyAcrossHistory(page, 'retry link');
});

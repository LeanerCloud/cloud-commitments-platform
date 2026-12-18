/**
 * Archera education overlay in a real browser: focus stays inside the overlay
 * (Tab and Shift+Tab wrap) and an /archera-insurance deep-link survives reload.
 */
import { test, expect } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

test.beforeEach(async ({ page }) => {
  await seedAuth(page);
  await mockApi(page);
});

test('Tab never leaves the Archera overlay and Escape closes it', async ({ page }) => {
  await page.goto('/archera-insurance');
  const overlay = page.locator('#archera-page-container');
  await expect(overlay.locator('h1')).toHaveText('Archera Insurance');

  for (let i = 0; i < 25; i++) {
    await page.keyboard.press('Tab');
    expect(await page.evaluate(() => !!document.activeElement?.closest('#archera-page-container'))).toBe(true);
  }
  for (let i = 0; i < 25; i++) {
    await page.keyboard.press('Shift+Tab');
    expect(await page.evaluate(() => !!document.activeElement?.closest('#archera-page-container'))).toBe(true);
  }

  await page.keyboard.press('Escape');
  await expect(overlay).toBeHidden();
  expect(new URL(page.url()).pathname).toBe('/home');
});

test('clicking non-interactive text keeps Tab and Escape inside the overlay', async ({ page }) => {
  await page.goto('/archera-insurance');
  const overlay = page.locator('#archera-page-container');
  await expect(overlay.locator('h1')).toHaveText('Archera Insurance');
  await overlay.locator('.archera-page-lead').click();
  await page.keyboard.press('Tab');
  expect(await page.evaluate(() => !!document.activeElement?.closest('#archera-page-container'))).toBe(true);
  await overlay.locator('.archera-page-lead').click();
  await page.keyboard.press('Escape');
  await expect(overlay).toBeHidden();
});

test('the overlay is a modal dialog named by its heading', async ({ page }) => {
  await page.goto('/archera-insurance');
  await expect(page.getByRole('dialog', { name: 'Archera Insurance' })).toBeVisible();
});

test('the /archera-insurance URL survives a reload', async ({ page }) => {
  await page.goto('/archera-insurance');
  await expect(page.locator('#archera-page-container h1')).toHaveText('Archera Insurance');
  expect(new URL(page.url()).pathname).toBe('/archera-insurance');
  await page.reload();
  await expect(page.locator('#archera-page-container h1')).toHaveText('Archera Insurance');
  expect(new URL(page.url()).pathname).toBe('/archera-insurance');
});

test('the tab title names the overlay while open and returns to Home on close', async ({ page }) => {
  await page.goto('/archera-insurance');
  await expect(page.locator('#archera-page-container h1')).toHaveText('Archera Insurance');
  await expect(page).toHaveTitle('CUDly — Archera Insurance');
  await page.keyboard.press('Escape');
  await expect(page.locator('#archera-page-container')).toBeHidden();
  await expect(page).toHaveTitle('CUDly — Home');
});

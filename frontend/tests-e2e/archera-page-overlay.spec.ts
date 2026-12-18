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

test('the /archera-insurance URL survives a reload', async ({ page }) => {
  await page.goto('/archera-insurance');
  await expect(page.locator('#archera-page-container h1')).toHaveText('Archera Insurance');
  expect(new URL(page.url()).pathname).toBe('/archera-insurance');
  await page.reload();
  await expect(page.locator('#archera-page-container h1')).toHaveText('Archera Insurance');
  expect(new URL(page.url()).pathname).toBe('/archera-insurance');
});

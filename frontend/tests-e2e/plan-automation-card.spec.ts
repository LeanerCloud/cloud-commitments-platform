import { test, expect } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

for (const width of [1024, 390]) {
  test(`automation card focus ring and field alignment at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await seedAuth(page);
    await mockApi(page);
    await page.goto('/plans');
    await page.getByRole('button', { name: 'New ladder', exact: true }).click();
    const cap = await page.locator('#plan-max-step-commitment').boundingBox();
    const notify = await page.locator('#plan-notify-days').boundingBox();
    expect(Math.abs(cap!.y - notify!.y)).toBeLessThan(1);

    await page.locator('#plan-notify-days').focus();
    await page.keyboard.press('Tab');
    await expect(page.locator('#plan-enabled')).toBeFocused();
    const shadow = await page.locator('.plan-automation-enabled .slider').evaluate(e => getComputedStyle(e).boxShadow);
    expect(shadow).not.toBe('none');
  });
}

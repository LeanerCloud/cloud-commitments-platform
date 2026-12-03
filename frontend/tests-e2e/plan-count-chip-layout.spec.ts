import { test, expect } from '@playwright/test';
import { mockApi, seedAuth, mockPlanPreviewEmpty } from './fixtures/recs';

test('the accounts count chip never covers the Target accounts legend at 320px', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 900 });
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/plans**', route => route.fulfill({ json: { plans: [] } }));
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await mockPlanPreviewEmpty(page);
  await page.goto('/plans');
  await page.locator('#new-plan-btn').click();
  await expect(page.locator('#plan-modal')).toBeVisible();
  await page.locator('#plan-accounts-count').evaluate(el => { el.textContent = '12 accounts selected'; });
  const box = await page.evaluate(() => {
    const legend = document.querySelector('#plan-accounts-count')!.parentElement!.querySelector('legend')!;
    const range = document.createRange();
    range.selectNodeContents(legend);
    const t = range.getBoundingClientRect(), c = document.querySelector('#plan-accounts-count')!.getBoundingClientRect();
    return { overlap: t.left < c.right && c.left < t.right && t.top < c.bottom && c.top < t.bottom,
      overflow: document.documentElement.scrollWidth - document.documentElement.clientWidth };
  });
  expect(box.overlap).toBe(false);
  expect(box.overflow).toBe(0);
});

import { test, expect, Page } from '@playwright/test';
import { mockApi, seedAuth, mockPlanPreviewEmpty } from './fixtures/recs';

async function openCreate(page: Page) {
  await page.route('**/*', route => new URL(route.request().url()).hostname === '127.0.0.1' ? route.fallback() : route.abort());
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/plans**', route => route.fulfill({ json: new URL(route.request().url()).pathname.endsWith('/accounts') ? [] : { plans: [] } }));
  await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/commitment-options**', route => route.fulfill({ json: { status: 'ok', aws: {} } }));
  await mockPlanPreviewEmpty(page);
  await page.goto('/plans');
  await page.locator('#new-plan-btn').click();
  const modal = page.locator('#plan-modal');
  await expect(modal).toBeVisible();
  return modal;
}

test('arrow keys move the ramp preset and update the preview', async ({ page }) => {
  const modal = await openCreate(page);
  await modal.locator('#plan-coverage').fill('80');
  const live = modal.locator('#plan-editor-panel [data-editor="summary"]');
  await modal.locator('input[name="ramp-schedule"][value="immediate"]').focus();
  await page.keyboard.press('ArrowRight');
  await expect(modal.locator('input[value="weekly-25pct"]')).toBeChecked();
  await expect(live).toContainText('in 4 steps');
  await page.keyboard.press('ArrowRight');
  await expect(modal.locator('input[value="monthly-10pct"]')).toBeChecked();
  await expect(live).toContainText('in 10 steps');
  await page.keyboard.press('ArrowLeft');
  await expect(modal.locator('input[value="weekly-25pct"]')).toBeChecked();
  await expect(live).toContainText('in 4 steps');
});

for (const [width, columns] of [[1440, 4], [1280, 4], [1024, 2]] as const) {
  test(`ramp option cards at ${width}px: ${columns} columns, equal height, inside the card`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const modal = await openCreate(page);
    const m = await modal.locator('label.ramp-option').evaluateAll(els => {
      const boxes = els.map(e => e.getBoundingClientRect());
      const fs = els[0]!.closest('fieldset')!.getBoundingClientRect();
      return { heights: boxes.map(b => Math.round(b.height)), xs: new Set(boxes.map(b => Math.round(b.left))).size,
        inside: boxes.every(b => b.left >= fs.left && b.right <= fs.right),
        oneLine: els.every(e => e.querySelector('.ramp-label')!.getBoundingClientRect().height < 24) };
    });
    expect(m.xs).toBe(columns);
    expect(new Set(m.heights).size).toBe(1);
    expect(m.inside).toBe(true);
    expect(m.oneLine).toBe(true);
  });
}

for (const width of [1024, 390, 320]) {
  test(`custom step inputs share a top at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const modal = await openCreate(page);
    await modal.locator('label.ramp-option').filter({ hasText: 'Custom' }).click();
    const tops = await modal.locator('#custom-ramp-config input').evaluateAll(els => els.map(e => Math.round(e.getBoundingClientRect().top)));
    expect(tops).toHaveLength(2);
    if (width >= 1024) expect(tops[0]).toBe(tops[1]);
  });
}

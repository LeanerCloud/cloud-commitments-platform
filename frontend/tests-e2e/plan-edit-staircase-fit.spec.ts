/**
 * The read-only staircase in Edit ladder scales to its pane instead of
 * clipping its last marker and label behind an unmarked scroll region.
 */
import { test, expect } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

const PLAN = { id: 'draft-plan', name: 'Existing ladder', enabled: true, auto_purchase: false, notification_days_before: 3,
  services: { ec2: { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'no-upfront', coverage: 80 } },
  ramp_schedule: { type: 'weekly', current_step: 1, total_steps: 10, step_interval_days: 7, percent_per_step: 10 } };

for (const width of [1440, 1024, 390]) {
  test(`Edit ladder staircase is legible and reachable at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await seedAuth(page);
    await mockApi(page);
    await page.route('**/api/plans**', route => route.fulfill({ json: new URL(route.request().url()).pathname.endsWith('/accounts') ? []
      : new URL(route.request().url()).pathname.endsWith('/draft-plan') ? PLAN : { plans: [PLAN] } }));
    await page.route('**/api/purchases/planned', route => route.fulfill({ json: { purchases: [] } }));
    await page.route('**/api/commitment-options**', route => route.fulfill({ json: { status: 'ok', aws: {} } }));
    await page.goto('/plans');
    await page.locator('[data-action="edit-plan"][data-id="draft-plan"]').click();
    const scroll = page.locator('#plan-editor-panel .schedule-preview-scroll');
    await expect(scroll).toBeVisible();
    await expect(scroll.locator('svg.preview-fit')).toHaveCount(1);
    const rendered = (await scroll.locator('svg').boundingBox())!.width;
    expect(rendered).toBeGreaterThanOrEqual(640 * 0.75 - 1);
    await scroll.evaluate(el => { el.scrollLeft = el.scrollWidth; });
    const fits = await scroll.evaluate(el => {
      const box = el.getBoundingClientRect();
      const inside = (node: Element): boolean => { const r = node.getBoundingClientRect(); return r.left >= box.left - 0.5 && r.right <= box.right + 0.5; };
      const markers = [...el.querySelectorAll('.preview-marker')], labels = [...el.querySelectorAll('svg text')];
      return { overflow: el.scrollWidth - el.clientWidth, lastMarker: inside(markers[markers.length - 1]!), lastLabel: inside(labels[labels.length - 1]!) };
    });
    expect(fits.lastMarker).toBe(true);
    expect(fits.lastLabel).toBe(true);
    if (fits.overflow > 1) await expect(scroll).toHaveClass(/scroll-hint-left/);
    else expect(rendered).toBeGreaterThanOrEqual(480 - 1);
  });
}

/**
 * Admin -> Purchasing policies: the sticky topbar and link row must never cover the target of a
 * scroll (anchor jump, deep link, focus or scrollIntoView). Layout only exists in Chromium.
 */
import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

const json = (body: unknown) => ({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
const event = { id: 'e1', config_id: 'config', run_id: 'run', layer_type: 'compute-sp', term: '1yr', payment_option: 'no-upfront', status: 'scheduled', run_status: 'planned', revision: 0, amount_usd_hr: '0.100000', scheduled_date: '2030-01-08T03:34:00Z', created_at: '2026-01-01T00:00:00Z' };

async function openPurchasing(page: Page, path = '/admin/purchasing'): Promise<void> {
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/config', (r) => r.fulfill(json({ global: { enabled_providers: ['aws'], default_term: 3, default_payment: 'all-upfront', default_coverage: 80, notification_email: 'ops@example.com' }, services: [] })));
  await page.route('**/api/config/service/**', (r) => r.fulfill(json({})));
  await page.route('**/api/ri-exchange/config', (r) => r.fulfill(json({ mode: 'manual', auto_exchange_enabled: false, utilization_threshold: 80, max_payment_per_exchange_usd: 0, max_payment_daily_usd: 0, lookback_days: 30 })));
  await page.route('**/api/ladder/configs**', (r) => r.fulfill(json({ configs: [{ id: 'config', cloud_account_id: 'acct-001', provider: 'aws', enabled: true, mode: 'email_approval', cadence: 'daily', target_coverage: 80, buffer_fraction: 0.1, baseline_percentile: 5, lookback_days: 30, buffer_utilization_threshold: 50, max_hourly_commit_per_run: 3, max_actions_per_run: 5, ramp_schedule: { steps: [{ after_days: 0, fraction: 1 }] } }] })));
  await page.route('**/api/ladder/runs?*', (r) => r.fulfill(json({ total_count: 0, runs: [] })));
  await page.route('**/api/ladder/tranches?*', (r) => r.fulfill(json({ total_count: 1, total_usd_hr: '0.100000', events: [event] })));
  await page.goto(path);
  await expect(page.locator('#purchasing-section-nav')).toBeVisible();
  await expect(page.locator('#ladder-purchase-timeline canvas')).toBeVisible();
}

// The link row is sticky only above 768px; below it scrolls away with the page and only the topbar stays.
async function coveredHeight(page: Page): Promise<number> {
  return page.evaluate(() => {
    const nav = document.getElementById('purchasing-section-nav')!;
    const topbar = document.querySelector('.app-topbar')!.getBoundingClientRect().bottom;
    return getComputedStyle(nav).position === 'sticky' ? nav.getBoundingClientRect().bottom : topbar;
  });
}

// The page scrolls smoothly: wait until it has moved and stopped.
async function scrolled(page: Page): Promise<void> {
  let last = -1;
  await expect.poll(async () => {
    const y = await page.evaluate(() => Math.round(window.scrollY));
    const stopped = y > 0 && y === last;
    last = y;
    return stopped;
  }, { intervals: [150] }).toBe(true);
}

// 1024 and 900 are in the band where the link row wraps to two rows.
for (const width of [1440, 1024, 900, 390]) {
  test.describe(`at ${width}px`, () => {
    test.use({ viewport: { width, height: 900 } });

    test('a control scrolled into view lands below the sticky bars', async ({ page }) => {
      await openPurchasing(page);
      const label = page.locator('label[for="setting-default-term"]');
      // Room below, so the page can scroll the label all the way to the top edge.
      await page.evaluate(() => { document.getElementById('purchasing-panel')!.style.paddingBottom = '2000px'; });
      await label.evaluate((el) => el.scrollIntoView({ block: 'start' }));
      await scrolled(page);
      const top = await label.evaluate((el) => el.getBoundingClientRect().top);
      expect(top).toBeGreaterThanOrEqual(await coveredHeight(page));
    });

    test('the Auto-laddering link lands the section below the sticky bars', async ({ page }) => {
      await openPurchasing(page);
      await page.locator('#purchasing-section-nav a[href="#commitment-laddering-settings"]').click();
      await scrolled(page);
      const top = await page.locator('#commitment-laddering-settings').evaluate((el) => el.getBoundingClientRect().top);
      expect(top).toBeGreaterThanOrEqual(await coveredHeight(page));
    });

    test('the Global Auto-Purchase deep link lands its row below the sticky bars', async ({ page }) => {
      await openPurchasing(page, '/admin/purchasing#global-auto-purchase');
      await scrolled(page);
      const top = await page.locator('#global-auto-purchase').evaluate((el) => el.getBoundingClientRect().top);
      expect(top).toBeGreaterThanOrEqual(await coveredHeight(page));
      await expect(page.locator('#global-auto-purchase')).toBeInViewport();
    });
  });
}

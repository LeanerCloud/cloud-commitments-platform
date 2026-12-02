/**
 * The Home "Savings by service" legend is a row of keyboard-operable toggle
 * buttons whose hidden layers are remembered across reloads.
 */
import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth, RECS } from './fixtures/recs';

const KEY = 'cudly.legend.home-savings-by-service';

async function openHome(page: Page): Promise<void> {
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/dashboard/upcoming', (route) => route.fulfill({ json: { purchases: [] } }));
  await page.route('**/api/dashboard/summary**', (route) =>
    route.fulfill({
      json: {
        potential_monthly_savings: 0, total_recommendations: RECS.length, active_commitments: 0,
        committed_monthly: 0, current_coverage: 0, target_coverage: 80, ytd_savings: 0, by_service: {},
      },
    }),
  );
  await page.route('**/api/history/analytics**', (route) => route.fulfill({ json: { summary: {}, data_points: [] } }));
  await page.goto('/home');
}

const canvasPixels = (page: Page): Promise<string> =>
  page.locator('#savings-by-service-chart').evaluate((c) => (c as HTMLCanvasElement).toDataURL());

test('legend chips toggle by mouse and keyboard and a reload keeps the hidden layer', async ({ page }) => {
  await openHome(page);
  const legend = page.getByRole('group', { name: 'Savings by service legend' });
  const chips = legend.getByRole('button');
  await expect(chips).toHaveText(['Current / Committed', 'Lowest option', 'Upside']);
  await expect(chips.nth(1)).toHaveAttribute('aria-pressed', 'true');

  let last = '';
  await expect.poll(async () => { const now = await canvasPixels(page); const settled = now === last; last = now; return settled; }).toBe(true);
  const before = await canvasPixels(page);
  await chips.nth(1).click();
  await expect(chips.nth(1)).toHaveAttribute('aria-pressed', 'false');
  await expect.poll(() => canvasPixels(page)).not.toBe(before);

  await chips.nth(2).focus();
  await page.keyboard.press('Enter');
  await expect(chips.nth(2)).toHaveAttribute('aria-pressed', 'false');
  await expect(chips.nth(2)).toBeFocused();
  await page.keyboard.press('Space');
  await expect(chips.nth(2)).toHaveAttribute('aria-pressed', 'true');
  await expect(chips.nth(2)).toBeFocused();

  expect(JSON.parse((await page.evaluate((k) => localStorage.getItem(k), KEY)) ?? '[]')).toEqual(['Lowest option']);

  await page.reload();
  await expect(chips.nth(1)).toHaveAttribute('aria-pressed', 'false');
  await expect(chips.nth(0)).toHaveAttribute('aria-pressed', 'true');
});

test('a hidden layer stays hidden and the swatches follow a theme change', async ({ page }) => {
  await openHome(page);
  const chips = page.getByRole('group', { name: 'Savings by service legend' }).getByRole('button');
  const swatch = (i: number): Promise<string> =>
    chips.nth(i).locator('.chart-legend-swatch').evaluate((el) => (el as HTMLElement).style.getPropertyValue('--legend-color'));
  // Pixels of the Lowest-option layer color on the canvas (the fixture has only that layer).
  const layerPixels = (color: string): Promise<number> =>
    page.locator('#savings-by-service-chart').evaluate((c, col) => {
      const probe = document.createElement('canvas').getContext('2d')!;
      probe.fillStyle = col;
      probe.fillRect(0, 0, 1, 1);
      const want = probe.getImageData(0, 0, 1, 1).data;
      const cv = c as HTMLCanvasElement;
      const d = cv.getContext('2d')!.getImageData(0, 0, cv.width, cv.height).data;
      let n = 0;
      for (let i = 0; i < d.length; i += 4) if (d[i] === want[0] && d[i + 1] === want[1] && d[i + 2] === want[2] && d[i + 3] > 0) n++;
      return n;
    }, color);

  const lightColor = await swatch(1);
  await expect.poll(() => layerPixels(lightColor)).toBeGreaterThan(0);
  await chips.nth(1).click();
  await expect(chips.nth(1)).toHaveAttribute('aria-pressed', 'false');

  const lightCurrent = await swatch(0);
  await page.evaluate(() => document.documentElement.setAttribute('data-theme', 'dark'));
  // The chips are re-rendered only after the themed chart is rebuilt, so a changed swatch color is the repaint signal.
  await expect.poll(() => swatch(0)).not.toBe(lightCurrent);

  await expect(chips.nth(1)).toHaveAttribute('aria-pressed', 'false');
  const darkLowest = await swatch(1);
  expect(await layerPixels(darkLowest)).toBe(0);
  expect(await layerPixels(lightColor)).toBe(0);
});

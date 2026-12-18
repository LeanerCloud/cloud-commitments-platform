import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth, withPermissions } from './fixtures/recs';

// Mirrors the backend refusals in internal/api/auto_purchase_grant.go.
const API_KEY_DENIED = 'arming auto-purchase requires a user holding execute:purchases; the admin API key cannot do it';
const SCOPE_DENIED = 'permission denied: arming a global switch requires unrestricted account access';

interface Harness {
  puts: unknown[];
  server: { on: boolean };
}

// Every route is fulfilled locally: nothing here can reach a real server or arm anything.
async function setup(page: Page, put: (n: number) => { status: number; json: unknown; committed?: boolean }, on = false): Promise<Harness> {
  const h: Harness = { puts: [], server: { on } };
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/commitment-options', route => route.fulfill({ json: { status: 'ok', aws: {} } }));
  await page.route('**/api/ri-exchange/config', route => route.fulfill({ json: {
    mode: 'manual', auto_exchange_enabled: false, utilization_threshold: 80,
    max_payment_per_exchange_usd: 0, max_payment_daily_usd: 0, lookback_days: 30,
  } }));
  await page.route('**/api/ladder/configs', route => route.fulfill({ json: { configs: [] } }));
  await page.route('**/api/ladder/runs?*', route => route.fulfill({ json: { total_count: 0, runs: [] } }));
  await page.route('**/api/ladder/tranches?*', route => route.fulfill({ json: { total_count: 0, total_usd_hr: '0.000000', events: [] } }));
  await page.route('**/api/config', async route => {
    if (route.request().method() === 'PUT') {
      const body = route.request().postDataJSON() as { auto_purchase_enabled?: boolean };
      h.puts.push(body);
      const res = put(h.puts.length);
      if ((res.status === 200 || res.committed) && typeof body.auto_purchase_enabled === 'boolean') h.server.on = body.auto_purchase_enabled;
      await route.fulfill({ status: res.status, json: res.json });
      return;
    }
    await route.fulfill({ json: { global: { auto_purchase_enabled: h.server.on }, services: [] } });
  });
  return h;
}

const ok = () => ({ status: 200, json: { status: 'ok' } });
const toggle = (page: Page) => page.locator('#setting-auto-purchase-enabled');
const slider = (page: Page) => page.locator('#global-auto-purchase .toggle-label');
const alert = (page: Page) => page.locator('#setting-auto-purchase-error');
const dialog = (page: Page) => page.getByRole('dialog', { name: 'Turn on Global Auto-Purchase?' });

test('confirming sends exactly {auto_purchase_enabled: true}', async ({ page }) => {
  const h = await setup(page, ok);
  await page.goto('/admin/purchasing');
  await expect(toggle(page)).toBeEnabled();
  await slider(page).click();
  await dialog(page).getByRole('button', { name: 'Turn on Global Auto-Purchase' }).click();
  await expect(toggle(page)).toBeChecked();
  await expect(toggle(page)).toBeEnabled();
  expect(h.puts).toEqual([{ auto_purchase_enabled: true }]);
});

test('keyboard: Space opens the confirm on Cancel, Enter cancels and sends nothing', async ({ page }) => {
  const h = await setup(page, ok);
  await page.goto('/admin/purchasing');
  await expect(toggle(page)).toBeEnabled();
  await toggle(page).focus();
  await page.keyboard.press('Space');
  await expect(dialog(page)).toBeVisible();
  await expect(dialog(page).getByRole('button', { name: 'Cancel' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toBeHidden();
  await expect(toggle(page)).not.toBeChecked();
  await expect(toggle(page)).toBeFocused();
  expect(h.puts).toEqual([]);
});

for (const [name, message] of [['the admin API key refusal', API_KEY_DENIED], ['the scoped-grant refusal', SCOPE_DENIED]] as const) {
  test(`a 403 with ${name} shows the server text and leaves the box off`, async ({ page }) => {
    const h = await setup(page, () => ({ status: 403, json: { error: message } }));
    await page.goto('/admin/purchasing');
    await expect(toggle(page)).toBeEnabled();
    await slider(page).click();
    await dialog(page).getByRole('button', { name: 'Turn on Global Auto-Purchase' }).click();
    await expect(alert(page)).toBeVisible();
    await expect(alert(page)).toHaveText(message);
    await expect(toggle(page)).not.toBeChecked();
    expect(h.puts).toHaveLength(1);
  });
}

test('a 500 that committed server-side leaves the box on with an explanation', async ({ page }) => {
  await setup(page, () => ({ status: 500, json: { error: 'boom' }, committed: true }));
  await page.goto('/admin/purchasing');
  await expect(toggle(page)).toBeEnabled();
  await slider(page).click();
  await dialog(page).getByRole('button', { name: 'Turn on Global Auto-Purchase' }).click();
  await expect(alert(page)).toContainText('Global Auto-Purchase is now on');
  await expect(toggle(page)).toBeChecked();
});

test('an admin without execute:purchases cannot arm it, even after the exchange form renders', async ({ page }) => {
  await setup(page, ok);
  await withPermissions(page, [{ action: 'admin', resource: '*' }]);
  await page.goto('/admin/purchasing');
  await expect(page.locator('#ri-exchange-settings-container, #ri-exchange-automation-settings').first()).toBeVisible();
  await expect(toggle(page)).toBeDisabled();
  await expect(page.locator('#setting-auto-purchase-note')).toContainText('execute:purchases');
});

test('a #global-auto-purchase deep link lands on the row once and drops the hash', async ({ page }) => {
  await setup(page, ok);
  await page.goto('/admin/purchasing#global-auto-purchase');
  const row = page.locator('#global-auto-purchase');
  await expect(row).toBeFocused();
  await expect(row).toBeInViewport();
  await expect(page).toHaveURL(/\/admin\/purchasing$/);

  await page.locator('#admin-subtab-general').click();
  await expect(page).toHaveURL(/\/admin\/general$/);
  await page.locator('#admin-subtab-purchasing').click();
  await expect(page).toHaveURL(/\/admin\/purchasing$/);
  await expect(toggle(page)).toBeEnabled();
  await expect(row).not.toBeFocused();
});

test('an unknown state is drawn neither as on nor as off', async ({ page }) => {
  await setup(page, ok, true);
  await page.goto('/admin/purchasing');
  await expect(toggle(page)).toBeEnabled();
  await expect(toggle(page)).toBeChecked();
  const knob = () => page.locator('#global-auto-purchase .slider').evaluate(el => ({
    image: getComputedStyle(el).backgroundImage,
    x: new DOMMatrix(getComputedStyle(el, '::before').transform).m41,
  }));
  await expect.poll(async () => (await knob()).x).toBe(24);
  const on = await knob();
  await page.route('**/api/config', route => route.fulfill({ status: 500, json: { error: 'boom' } }));
  await slider(page).click();
  await expect(toggle(page)).toBeDisabled();
  await expect(alert(page)).toContainText('may be on or off');
  expect(await toggle(page).evaluate((el: HTMLInputElement) => el.indeterminate)).toBe(true);
  await expect.poll(async () => (await knob()).x).toBe(12);
  const unknown = await knob();
  expect(unknown.image).toContain('repeating-linear-gradient');
  expect(on.x).toBe(24);
  expect(on.image).toBe('none');
});

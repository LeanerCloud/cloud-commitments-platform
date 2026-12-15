import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

// Issue #579: the RI-exchange approval email links to an SPA route that asks
// for confirmation and then POSTs the token. Landing on the link must not act.
const ID = '22222222-2222-2222-2222-222222222222';
const RECORD = {
  id: ID, account_id: 'acct-001', exchange_id: '', region: 'us-east-1', source_ri_ids: ['ri-1'],
  source_instance_type: 'm5.large', source_count: 2, target_offering_id: 'off-1', target_instance_type: 'm6i.large',
  target_count: 2, payment_due: '12.34', status: 'pending', mode: 'manual',
  created_at: '2026-10-20T10:00:00Z', updated_at: '2026-10-20T10:00:00Z',
};

async function fixture(page: Page, signedIn = true): Promise<{ posts: { url: string; body: string | null }[] }> {
  if (signedIn) await seedAuth(page);
  await mockApi(page);
  const posts: { url: string; body: string | null }[] = [];
  await page.route('**/api/ri-exchange/history**', route => route.fulfill({ json: { records: [RECORD] } }));
  await page.route(/\/api\/ri-exchange\/(approve|reject)\//, async route => {
    if (route.request().method() !== 'POST') return route.fulfill({ status: 405, json: { error: 'method not allowed' } });
    posts.push({ url: route.request().url(), body: route.request().postData() });
    // The real bodies: approve executes then reports, reject cancels.
    const approve = route.request().url().includes('/approve/');
    return route.fulfill({ json: approve ? { status: 'completed', exchange_id: 'exch-1' } : { status: 'canceled' } });
  });
  return { posts };
}

for (const [action, label, toast] of [
  ['approve', 'Approve exchange', 'RI exchange approved and executed.'],
  ['reject', 'Reject exchange', 'RI exchange rejected.'],
] as const) {
  for (const [mode, suffix] of [
    ['fragment', `#token=tok-${action}-frag`],
    ['legacy query', `?token=tok-${action}`],
  ] as const) {
    const expectedToken = mode === 'fragment' ? `tok-${action}-frag` : `tok-${action}`;
    test(`${action} (${mode}) link: confirm first, strip URL, then POST token in JSON body`, async ({ page }) => {
      const { posts } = await fixture(page);
      await page.goto(`/inventory/ri-exchange/${action}/${ID}${suffix}`);

      const dialog = page.locator('.modal-confirm-backdrop');
      await expect(dialog).toBeVisible();
      await expect(dialog).toContainText('2x m5.large -> 2x m6i.large in us-east-1');
      // Token is stripped from the URL before the confirm dialog opens.
      expect(page.url()).not.toContain('token=');
      expect(posts).toHaveLength(0);

      await dialog.getByRole('button', { name: label }).click();
      await expect(page.getByText(toast)).toBeVisible();
      expect(posts).toHaveLength(1);
      const url = new URL(posts[0]!.url);
      expect(url.pathname).toBe(`/api/ri-exchange/${action}/${ID}`);
      expect(url.searchParams.get('token')).toBeNull();
      expect(JSON.parse(posts[0]!.body!)).toEqual({ token: expectedToken });
      await expect(page).toHaveURL(/\/inventory\/ri-exchange$/);
      expect(page.url()).not.toContain('token=');
      await expect(page.locator('#inventory-ri-exchange')).toBeVisible();
    });
  }
}

test('dismissing the dialog sends nothing', async ({ page }) => {
  const { posts } = await fixture(page);
  await page.goto(`/inventory/ri-exchange/approve/${ID}#token=tok-1`);
  await page.locator('.modal-confirm-backdrop').getByRole('button', { name: 'Not now' }).click();
  await expect(page).toHaveURL(/\/inventory\/ri-exchange$/);
  expect(page.url()).not.toContain('token=');
  expect(posts).toHaveLength(0);
});

test('a signed-out visitor keeps the #token= fragment across login and reload', async ({ page }) => {
  const { posts } = await fixture(page, false);
  await page.route('**/api/info', route => route.fulfill({ json: { admin_exists: true } }));
  await page.route('**/api/auth/login', async route => {
    await seedAuth(page);
    return route.fulfill({ json: { token: 'fresh-token', csrf_token: 'fresh-csrf' } });
  });

  await page.goto(`/inventory/ri-exchange/approve/${ID}#token=tok-reload`);
  await expect(page.locator('#login-form')).toBeVisible();
  // The router must not rewrite the path or strip the fragment before login.
  expect(new URL(page.url()).pathname).toBe(`/inventory/ri-exchange/approve/${ID}`);
  expect(new URL(page.url()).hash).toBe('#token=tok-reload');

  await page.locator('#login-email').fill('smoke@example.com');
  await page.locator('#login-password').fill('correct horse battery');
  await page.locator('#login-form button[type="submit"]').click();

  const dialog = page.locator('.modal-confirm-backdrop');
  await expect(dialog).toBeVisible();
  expect(page.url()).not.toContain('token=');
  await dialog.getByRole('button', { name: 'Approve exchange' }).click();
  await expect(page.getByText('RI exchange approved and executed.')).toBeVisible();
  expect(posts).toHaveLength(1);
  expect(new URL(posts[0]!.url).searchParams.get('token')).toBeNull();
  expect(JSON.parse(posts[0]!.body!)).toEqual({ token: 'tok-reload' });
});

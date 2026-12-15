import { test, expect } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

const ID = '11111111-1111-1111-1111-111111111111';

for (const [mode, suffix, expectedToken] of [
  ['fragment', '#token=tok-rev-frag', 'tok-rev-frag'],
  ['legacy query', '?token=tok-rev-query', 'tok-rev-query'],
] as const) {
  test(`purchase revoke (${mode}) link: confirm first, strip URL, then POST token in JSON body`, async ({ page }) => {
    await seedAuth(page);
    await mockApi(page);
    const posts: { url: string; body: string | null }[] = [];
    await page.route(`**/api/purchases/revoke/${ID}**`, async route => {
      if (route.request().method() !== 'POST') return route.fulfill({ status: 405, json: { error: 'method not allowed' } });
      posts.push({ url: route.request().url(), body: route.request().postData() });
      return route.fulfill({ json: { status: 'revocation_requested' } });
    });

    await page.goto(`/purchases/revoke/${ID}${suffix}`);

    const dialog = page.locator('.modal-confirm-backdrop');
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText(`revoke purchase execution ${ID}`);
    expect(page.url()).not.toContain('token=');
    expect(posts).toHaveLength(0);

    await dialog.getByRole('button', { name: 'Revoke purchase' }).click();
    await expect(page.getByText('Purchase revocation requested.')).toBeVisible();
    expect(posts).toHaveLength(1);
    const url = new URL(posts[0]!.url);
    expect(url.pathname).toBe(`/api/purchases/revoke/${ID}`);
    expect(url.searchParams.get('token')).toBeNull();
    expect(JSON.parse(posts[0]!.body!)).toEqual({ token: expectedToken });
    await expect(page).toHaveURL(/\/purchases$/);
    expect(page.url()).not.toContain('token=');
  });
}

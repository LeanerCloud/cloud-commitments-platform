import { test, expect } from '@playwright/test';
import { mockApi } from './fixtures/recs';

for (const [mode, suffix, expectedToken] of [
  ['fragment', '#token=tok-reset-frag', 'tok-reset-frag'],
  ['legacy query', '?token=tok-reset-query', 'tok-reset-query'],
] as const) {
  test(`reset-password (${mode}) link: strips URL, POSTs token status, and completes reset`, async ({ page }) => {
    await mockApi(page);
    await page.route('**/api/info', route => route.fulfill({ json: { admin_exists: true } }));

    const requestUrls: string[] = [];
    page.on('request', req => {
      requestUrls.push(req.url());
    });

    const statusCalls: { url: string; method: string; contentType: string | undefined; body: string | null }[] = [];
    await page.route('**/api/auth/reset-password/status**', async route => {
      const req = route.request();
      statusCalls.push({
        url: req.url(),
        method: req.method(),
        contentType: req.headers()['content-type'],
        body: req.postData(),
      });
      if (req.method() !== 'POST') {
        return route.fulfill({ status: 405, json: { error: 'method not allowed' } });
      }
      return route.fulfill({ json: { state: 'valid', flow: 'reset' } });
    });

    const resetCalls: { url: string; body: string | null }[] = [];
    await page.route('**/api/auth/reset-password', async route => {
      const req = route.request();
      resetCalls.push({ url: req.url(), body: req.postData() });
      return route.fulfill({ json: { status: 'password reset successful' } });
    });

    await page.goto(`/reset-password${suffix}`);

    await expect(page.getByRole('heading', { name: 'Reset Your Password' })).toBeVisible();
    expect(page.url()).not.toContain('token=');
    expect(new URL(page.url()).pathname).toBe('/reset-password');

    expect(statusCalls).toHaveLength(1);
    expect(statusCalls[0]!.method).toBe('POST');
    expect(statusCalls[0]!.contentType).toContain('application/json');
    expect(new URL(statusCalls[0]!.url).searchParams.get('token')).toBeNull();
    expect(JSON.parse(statusCalls[0]!.body!)).toEqual({ token: expectedToken });

    if (mode === 'fragment') {
      for (const reqUrl of requestUrls) {
        expect(reqUrl).not.toContain('token=');
        expect(reqUrl).not.toContain(expectedToken);
      }
    } else {
      for (const reqUrl of requestUrls.filter(u => u.includes('/api/'))) {
        expect(reqUrl).not.toContain('token=');
        expect(reqUrl).not.toContain(expectedToken);
      }
    }

    await page.locator('#new-password').fill('StrongPass123!');
    await page.locator('#confirm-password').fill('StrongPass123!');
    await page.locator('#reset-password-form button[type="submit"]').click();

    await expect(page.locator('#reset-success')).toContainText('Password reset successful!');
    expect(resetCalls).toHaveLength(1);
    expect(new URL(resetCalls[0]!.url).searchParams.get('token')).toBeNull();
    expect(JSON.parse(resetCalls[0]!.body!)).toMatchObject({ token: expectedToken });

    // After the 2s redirect, reload lands on login without re-entering reset.
    await expect(page.locator('#login-form')).toBeVisible({ timeout: 5000 });
    expect(page.url()).not.toContain('token=');
  });
}

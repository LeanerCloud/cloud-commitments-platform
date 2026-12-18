import { test, expect, type Page } from '@playwright/test';
import { mockApi, seedAuth } from './fixtures/recs';

async function openSinglePurchase(page: Page): Promise<void> {
  await page.route('**/api/accounts/*/service-overrides', (route) => route.fulfill({ json: [] }));
  await page.goto('/opportunities');
  await page.locator('tr.recommendation-row[data-rec-id="r01"]')
    .getByRole('checkbox', { name: /^Select / }).check();
  await page.locator('#bulk-purchase-btn').click();
  await expect(page.getByRole('dialog', { name: 'Review purchase' })).toBeVisible();
}

async function confirmInitialSubmit(page: Page): Promise<void> {
  await page.locator('#execute-purchase-btn').click();
  await page.locator('.modal-confirm-backdrop')
    .getByRole('button', { name: /^Send for approval/ }).click();
}

test('single-bucket 422 QUANTITY_ABOVE_RECOMMENDED prompts for phrase and resubmits', async ({ page }) => {
  await seedAuth(page);
  await mockApi(page);
  const postedBodies: Array<Record<string, unknown>> = [];
  await page.route('**/api/purchases/execute', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as Record<string, unknown>;
    postedBodies.push(body);
    if (!body['quantity_override_confirmation']) {
      await route.fulfill({
        status: 422,
        json: {
          error: 'requested quantity (12) exceeds recommended quantity (8)',
          code: 'QUANTITY_ABOVE_RECOMMENDED',
          required_confirmation: 'buy 12 instead of 8',
          over_recommended: [{ index: 0, description: 'EC2 m5.large us-east-1', recommended: 8, requested: 12 }],
        },
      });
      return;
    }
    await route.fulfill({ json: { execution_id: 'exec-override-1', status: 'pending', email_sent: true } });
  });

  await openSinglePurchase(page);
  await confirmInitialSubmit(page);

  const dialog = page.locator('.modal-confirm-backdrop');
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('EC2 m5.large us-east-1: requested 12, recommended 8');
  const input = dialog.locator('.modal-confirm-require-input');
  const overrideBtn = dialog.getByRole('button', { name: 'Override and buy' });
  await expect(input).toBeFocused();
  await expect(overrideBtn).toBeDisabled();

  await input.fill('Buy 12 instead of 8');
  await expect(overrideBtn).toBeDisabled();
  await expect(dialog.locator('.modal-confirm-require-status')).toContainText('buy 12 instead of 8');

  await input.fill('buy 12 instead of 8');
  await expect(overrideBtn).toBeEnabled();
  await overrideBtn.click();

  await expect(page.getByRole('dialog', { name: 'Review purchase' })).toBeHidden();
  expect(postedBodies).toHaveLength(2);
  expect(postedBodies[1]!['quantity_override_confirmation']).toBe('buy 12 instead of 8');
});

test('replaces shown phrase when recommended count changes between refusal and confirmation', async ({ page }) => {
  await seedAuth(page);
  await mockApi(page);
  const postedBodies: Array<Record<string, unknown>> = [];
  await page.route('**/api/purchases/execute', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as Record<string, unknown>;
    postedBodies.push(body);
    if (postedBodies.length === 1) {
      await route.fulfill({
        status: 422,
        json: {
          error: 'requested quantity (12) exceeds recommended quantity (8)',
          code: 'QUANTITY_ABOVE_RECOMMENDED',
          required_confirmation: 'buy 12 instead of 8',
          over_recommended: [{ index: 0, description: 'EC2 m5.large', recommended: 8, requested: 12 }],
        },
      });
      return;
    }
    if (postedBodies.length === 2) {
      await route.fulfill({
        status: 422,
        json: {
          error: 'requested quantity (12) exceeds recommended quantity (6)',
          code: 'QUANTITY_ABOVE_RECOMMENDED',
          required_confirmation: 'buy 12 instead of 6',
          over_recommended: [{ index: 0, description: 'EC2 m5.large', recommended: 6, requested: 12 }],
        },
      });
      return;
    }
    await route.fulfill({ json: { execution_id: 'exec-override-2', status: 'pending', email_sent: true } });
  });

  await openSinglePurchase(page);
  await confirmInitialSubmit(page);

  const dialog = page.locator('.modal-confirm-backdrop');
  await dialog.locator('.modal-confirm-require-input').fill('buy 12 instead of 8');
  await dialog.getByRole('button', { name: 'Override and buy' }).click();

  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText('buy 12 instead of 6');
  await expect(dialog).toContainText('recommended 6');
  await dialog.locator('.modal-confirm-require-input').fill('buy 12 instead of 6');
  await dialog.getByRole('button', { name: 'Override and buy' }).click();

  await expect(page.getByRole('dialog', { name: 'Review purchase' })).toBeHidden();
  expect(postedBodies.map((b) => b['quantity_override_confirmation'])).toEqual([
    undefined,
    'buy 12 instead of 8',
    'buy 12 instead of 6',
  ]);
});

test('422 RECOMMENDATION_CHANGED shows refresh message with no phrase prompt', async ({ page }) => {
  await seedAuth(page);
  await mockApi(page);
  await page.route('**/api/purchases/execute', async (route) => {
    await route.fulfill({
      status: 422,
      json: {
        error: 'recommendations changed, refresh and review',
        code: 'RECOMMENDATION_CHANGED',
        over_recommended: [{ index: 0, description: 'EC2 m5.large', recommended: 4, requested: 8 }],
      },
    });
  });

  await openSinglePurchase(page);
  await confirmInitialSubmit(page);

  await expect(page.locator('.modal-confirm-backdrop')).toHaveCount(0);
  await expect(page.getByRole('dialog', { name: 'Review purchase' })).toBeVisible();
  await expect(page.locator('#toast-container')).toContainText('Refresh recommendations');
});

test('fan-out with one refused bucket surfaces partial failure and override retry', async ({ page }) => {
  await seedAuth(page);
  await mockApi(page);
  const posted: Array<{ provider: string; override?: string }> = [];
  await page.route('**/api/purchases/execute', async (route) => {
    const body = JSON.parse(route.request().postData() ?? '{}') as {
      recommendations: Array<{ provider: string }>;
      quantity_override_confirmation?: string;
    };
    const provider = body.recommendations[0]!.provider;
    posted.push({ provider, override: body.quantity_override_confirmation });
    if (provider === 'azure' && !body.quantity_override_confirmation) {
      await route.fulfill({
        status: 422,
        json: {
          error: 'requested quantity (10) exceeds recommended quantity (4)',
          code: 'QUANTITY_ABOVE_RECOMMENDED',
          required_confirmation: 'buy 10 instead of 4',
          over_recommended: [{ index: 0, description: 'Azure VM Standard_D2_v3', recommended: 4, requested: 10 }],
        },
      });
      return;
    }
    await route.fulfill({ json: { execution_id: `exec-${provider}-${posted.length}`, status: 'pending', email_sent: true } });
  });

  await page.route('**/api/accounts/*/service-overrides', (route) => route.fulfill({ json: [] }));
  await page.goto('/opportunities');
  for (const id of ['r01', 'r12', 'r16']) {
    await page.locator(`tr.recommendation-row[data-rec-id="${id}"]`)
      .getByRole('checkbox', { name: /^Select / }).check();
  }
  await page.locator('#bulk-purchase-btn').click();
  await expect(page.locator('section.fanout-bucket')).toHaveCount(3);
  await confirmInitialSubmit(page);

  const modal = page.getByRole('dialog', { name: 'Review purchase' });
  await expect(modal).toBeVisible();
  await expect(page.locator('#fanout-result')).toContainText('2 buckets submitted, 1 failed.');
  const failed = page.locator('section.fanout-bucket.fanout-bucket-failed');
  await expect(failed).toHaveCount(1);
  await expect(failed).toContainText('AZURE');

  await failed.getByRole('button', { name: 'Override quantity' }).click();
  const dialog = page.locator('.modal-confirm-backdrop');
  await expect(dialog).toBeVisible();
  await dialog.locator('.modal-confirm-require-input').fill('buy 10 instead of 4');
  await dialog.getByRole('button', { name: 'Override and buy' }).click();

  await expect(modal).toBeHidden();
  expect(posted.slice(3)).toEqual([{ provider: 'azure', override: 'buy 10 instead of 4' }]);
});

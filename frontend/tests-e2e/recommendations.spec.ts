import { expect, test, type Page } from '@playwright/test';

import { mockApi, PURCHASER_PERMISSIONS, RECS, seedAuth, trackPermissionFallback, withPermissions, type MockHandle, type SmokeRec } from './fixtures/recs';

async function openOpportunities(page: Page): Promise<void> {
  await seedAuth(page);
  await page.goto('/');
  await page.getByRole('link', { name: 'Opportunities', exact: true }).click();
  await expect(page.locator('.recommendations-filter-live')).toContainText(
    `Showing ${RECS.length} of ${RECS.length} recommendations`,
  );
}

async function selectRecommendation(page: Page, id: string): Promise<void> {
  const row = page.locator(`tr.recommendation-row[data-rec-id="${id}"]`);
  await row.getByRole('checkbox', { name: /^Select / }).check();
}

function callsTo(handle: MockHandle, suffix: string): Array<Record<string, unknown>> {
  return handle.calls
    .filter((call) => call.method === 'POST' && new URL(call.url).pathname === suffix)
    .map((call) => JSON.parse(call.postData ?? '{}') as Record<string, unknown>);
}

test('filters rows by a numeric expression derived from the fixture', async ({ page }) => {
  await mockApi(page);
  await openOpportunities(page);

  const expected = RECS.filter((rec) => rec.savings > 100);
  await page.getByRole('button', { name: 'Filter Monthly Savings' }).click();
  const expression = page.getByRole('dialog', { name: 'Filter Monthly Savings' })
    .getByLabel('Expression');
  await expression.fill('>100');
  await expression.press('Enter');

  await expect(page.locator('tr.recommendation-row')).toHaveCount(expected.length);
  await expect(page.locator('.recommendations-filter-live')).toHaveText(
    `Showing ${expected.length} of ${RECS.length} recommendations`,
  );
});

test('shows loading and zero-result filter states without losing filter controls', async ({ page }) => {
  const api = await mockApi(page);
  await openOpportunities(page);
  await page.getByRole('link', { name: 'Home', exact: true }).click();
  api.delayNextRecommendationsFetch(3_000);

  await Promise.all([
    expect(page.locator('#recommendations-list .skeleton-row')).toHaveCount(5),
    page.getByRole('link', { name: 'Opportunities', exact: true }).click(),
  ]);
  await expect(page.locator('.recommendations-filter-live')).toContainText(`Showing ${RECS.length}`);

  await page.getByRole('button', { name: 'Filter Monthly Savings' }).click();
  const expression = page.getByRole('dialog', { name: 'Filter Monthly Savings' })
    .getByLabel('Expression');
  await expression.fill('>999999');
  await expression.press('Enter');

  await expect(page.locator('#recommendations-list thead')).toBeVisible();
  // Issue #756: the hint now carries a Clear filters button as its next step.
  await expect(page.locator('#recommendations-list tbody .empty')).toContainText(
    'No rows match these filters.',
  );
  await expect(page.locator('#recommendations-list tbody .empty')
    .getByRole('button', { name: 'Clear filters' })).toBeVisible();
  await expect(page.locator('#recommendations-action-summary')).toHaveText(
    '(0 visible — adjust filters)',
  );
});

test('selection updates the sticky action summary and submits the selected purchase', async ({ page }) => {
  const api = await mockApi(page);
  await openOpportunities(page);
  const selected = RECS.find((rec) => rec.id === 'r01') as SmokeRec;

  await selectRecommendation(page, selected.id);
  await expect(page.locator('.recommendations-filter-live')).toContainText('1 selected');
  await expect(page.locator('#recommendations-action-summary')).toContainText('across 1 row');
  await page.getByRole('button', { name: 'Purchase 1 selected' }).click();
  await expect(page.getByRole('dialog', { name: 'Review purchase' })).toBeVisible();
  await page.getByRole('button', { name: 'Send for approval' }).click();
  await page.locator('.modal-confirm-backdrop')
    .getByRole('button', { name: 'Send for approval' })
    .click();

  await expect.poll(() => callsTo(api, '/api/purchases/execute').length).toBe(1);
  const body = callsTo(api, '/api/purchases/execute')[0] as {
    recommendations: Array<Record<string, unknown>>;
  };
  expect(body.recommendations).toHaveLength(1);
  expect(body.recommendations[0]).toMatchObject({
    id: selected.id,
    provider: selected.provider,
    service: selected.service,
    term: selected.term,
    payment: selected.payment,
    count: selected.count,
    recommended_count: selected.count,
    selected: true,
    purchased: false,
  });
});

test('submits a plan bound to the selected recommendation ids', async ({ page }) => {
  const api = await mockApi(page);
  await withPermissions(page, PURCHASER_PERMISSIONS, true);
  const fallback = trackPermissionFallback(page);
  await openOpportunities(page);
  const selected = RECS.find((rec) => rec.id === 'r01') as SmokeRec;

  await selectRecommendation(page, selected.id);
  await page.getByRole('button', { name: 'Ladder from 1 selected' }).click();
  const modal = page.getByRole('dialog', { name: 'Create purchase plan' });
  await expect(modal).toBeVisible();
  await expect(modal.getByLabel('Provider:')).toHaveValue(selected.provider);
  await expect(modal.getByLabel('Service:')).toHaveValue(selected.service);
  await expect(modal.getByLabel('Term:')).toHaveValue(String(selected.term));
  await expect(modal.getByLabel('Payment:')).toHaveValue(selected.payment);
  await expect(modal.locator('#plan-account-ids')).toHaveValue(selected.cloud_account_id);
  await expect(modal.getByRole('button', { name: 'Save plan' })).toBeDisabled();
  await modal.getByLabel('Automatic buying limit per step (USD)').fill('5000');
  await modal.getByRole('button', { name: 'Save plan' }).click();

  await expect.poll(() => callsTo(api, '/api/plans').length).toBe(1);
  const body = callsTo(api, '/api/plans')[0] as {
    groups: { provider: string; service: string; term: number; payment: string; recommendation_ids: string[] }[];
    target_accounts: string[];
    auto_purchase: boolean;
    max_step_commitment: number | null;
  };
  expect(body).toMatchObject({ auto_purchase: true, max_step_commitment: 5000 });
  expect(body.target_accounts).toEqual([selected.cloud_account_id]);
  expect(body.groups).toEqual([expect.objectContaining({
    provider: selected.provider,
    service: selected.service,
    term: selected.term,
    payment: selected.payment,
    recommendation_ids: [selected.id],
  })]);
  expect(body).not.toHaveProperty('recommendations');
  await expect(modal).toBeHidden();
  expect(fallback).toEqual([]);
});

test('a mixed selection becomes one plan with one group per combination (#1746)', async ({ page }) => {
  const api = await mockApi(page);
  await withPermissions(page, PURCHASER_PERMISSIONS, true);
  const fallback = trackPermissionFallback(page);
  await openOpportunities(page);
  const first = RECS.find((rec) => rec.id === 'r01') as SmokeRec;
  const second = RECS.find((rec) => rec.id === 'r02') as SmokeRec;

  await selectRecommendation(page, first.id);
  await selectRecommendation(page, second.id);
  await page.getByRole('button', { name: 'Ladder from 2 selected' }).click();
  const modal = page.getByRole('dialog', { name: 'Create purchase plan' });
  await expect(modal).toBeVisible();
  await expect(modal.getByRole('list', { name: 'Selected recommendation groups' }).getByRole('listitem')).toHaveCount(2);
  await expect(modal.getByLabel('Provider:')).toBeHidden();
  await expect(modal.locator('#plan-account-ids')).toHaveValue(first.cloud_account_id);
  await expect(modal.getByRole('button', { name: 'Save plan' })).toBeDisabled();
  await modal.getByLabel('Automatic buying limit per step (USD)').fill('5000');
  await modal.getByRole('button', { name: 'Save plan' }).click();

  await expect.poll(() => callsTo(api, '/api/plans').length).toBe(1);
  const body = callsTo(api, '/api/plans')[0] as { groups: { term: number; recommendation_ids: string[] }[] };
  expect(body.groups.map((g) => [g.term, g.recommendation_ids])).toEqual([
    [first.term, [first.id]], [second.term, [second.id]],
  ]);
  await expect(modal).toBeHidden();
  expect(fallback).toEqual([]);
});

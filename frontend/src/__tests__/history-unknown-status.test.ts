/** P5-2: an unlisted History status must not render as green Completed. */

import { statusBadgeHTML, buildStatusChipRowHTML } from '../historyflow/cells';
import type { HistoryPurchase } from '../types';

const row = (status: string): HistoryPurchase => ({ status }) as HistoryPurchase;

describe('unknown History status', () => {
  test('badge is muted and labelled with the raw status, not Completed', () => {
    const html = statusBadgeHTML('revocation_requested');
    expect(html).not.toContain('Completed');
    expect(html).not.toContain('success');
    expect(html).toContain('Revocation requested');
  });

  test('chip counts leave unknown statuses out of Completed', () => {
    const html = buildStatusChipRowHTML([row('completed'), row('brand_new_status')], 'all');
    expect(html).toContain('Completed (1)');
  });

  test('revocation_requested counts as pending and chips sum to All', () => {
    const rows = [row('completed'), row('pending'), row('failed'), row('revocation_requested')];
    const html = buildStatusChipRowHTML(rows, 'all');
    expect(html).toContain('All (4)');
    expect(html).toContain('Pending (2)');
    expect(html).toContain('Completed (1)');
    expect(html).toContain('Failed (1)');
  });
});

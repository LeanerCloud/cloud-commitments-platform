/**
 * T64 / P5-1: the bulk-purchase click must size the modal from the Capacity %
 * input the user sees, the same value the execute POST reads, never from a
 * diverged localStorage copy (blocked storage, a second tab, a stale value).
 */
import { handleBulkPurchaseClick } from '../recsflow/bulkPurchase';
import { openPurchaseModal } from '../recsflow/purchaseModal';
import { openFanOutModal } from '../recsflow/fanOutModal';
import { showToast } from '../toast';
import type { LocalRecommendation } from '../types';
import { localStorageMock } from './setup';

jest.mock('../recsflow/purchaseModal', () => ({ openPurchaseModal: jest.fn().mockResolvedValue(undefined) }));
jest.mock('../recsflow/fanOutModal', () => ({ openFanOutModal: jest.fn().mockResolvedValue(undefined) }));
jest.mock('../toast', () => ({ showToast: jest.fn(() => ({ dismiss: jest.fn() })) }));

function rec(): LocalRecommendation {
  return {
    id: 'r1',
    provider: 'aws',
    service: 'ec2',
    resource_type: 'm5.large',
    region: 'us-east-1',
    count: 10,
    term: 1,
    payment: 'no-upfront',
    upfront_cost: 100,
    monthly_cost: 10,
    savings: 50,
    on_demand_cost: 200,
  } as unknown as LocalRecommendation;
}

function mountInput(value: string): void {
  document.body.replaceChildren();
  const input = document.createElement('input');
  input.id = 'bulk-purchase-capacity';
  input.value = value;
  document.body.appendChild(input);
}

describe('bulk purchase capacity source of truth', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    localStorageMock.getItem.mockImplementation((key: string) =>
      key.includes('bulk') ? JSON.stringify({ capacity: 100 }) : null);
  });

  it('sizes the modal from the input when storage holds a different value', () => {
    mountInput('40');
    handleBulkPurchaseClick([rec()]);
    expect(openFanOutModal).not.toHaveBeenCalled();
    const [scaled, capacity] = (openPurchaseModal as jest.Mock).mock.calls[0];
    expect(capacity).toBe(40);
    expect(scaled[0].count).toBe(4);
  });

  it('falls back to the stored value when the toolbar is not mounted', () => {
    document.body.replaceChildren();
    localStorageMock.getItem.mockImplementation(() => JSON.stringify({ capacity: 50 }));
    handleBulkPurchaseClick([rec()]);
    const [scaled, capacity] = (openPurchaseModal as jest.Mock).mock.calls[0];
    expect(capacity).toBe(50);
    expect(scaled[0].count).toBe(5);
  });

  it.each(['', '0', '150', '33.5', 'abc'])('refuses invalid input %p instead of coercing it', (raw) => {
    mountInput(raw);
    handleBulkPurchaseClick([rec()]);
    expect(openPurchaseModal).not.toHaveBeenCalled();
    expect(openFanOutModal).not.toHaveBeenCalled();
    expect(showToast).toHaveBeenCalledWith(expect.objectContaining({
      message: 'Capacity % must be a whole number from 1 to 100.',
      kind: 'error',
    }));
  });
});

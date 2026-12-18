/**
 * Tests for T33 over-recommended 422 handling in api/purchases.ts,
 * appflow/purchase.ts, and appflow/fanoutSubmit.ts.
 */
const showToast = jest.fn();
const confirmDialog = jest.fn();
const closePurchaseModal = jest.fn();
const clearFanOutBuckets = jest.fn();
const openArcheraOfferModal = jest.fn();
const apiRequest = jest.fn();

let fanOutBuckets: Array<Record<string, unknown>> | null = null;
const singleRec = {
  service: 'ec2',
  provider: 'aws',
  region: 'us-east-1',
  resource_type: 'm5.large',
  count: 12,
  term: 1,
  payment: 'no-upfront',
  upfront_cost: 0,
};

jest.mock('../toast', () => ({ showToast: (...a: unknown[]) => showToast(...a) }));
jest.mock('../confirmDialog', () => ({ confirmDialog: (...a: unknown[]) => confirmDialog(...a) }));
jest.mock('../api/client', () => ({ apiRequest: (...a: unknown[]) => apiRequest(...a) }));
jest.mock('../state', () => ({}));
jest.mock('../auth', () => ({}));
jest.mock('../dashboard', () => ({ loadDashboard: jest.fn(), setupDashboardHandlers: jest.fn() }));
jest.mock('../navigation', () => ({}));
jest.mock('../plans', () => ({ closePurchaseModal: () => closePurchaseModal() }));
jest.mock('../settings', () => ({}));
jest.mock('../users', () => ({}));
jest.mock('../apikeys', () => ({}));
jest.mock('../history', () => ({}));
jest.mock('../modules/savings-history', () => ({}));
jest.mock('../riexchange', () => ({}));
jest.mock('../purchases-deeplink', () => ({}));
jest.mock('../archera', () => ({ handleArcheraDeeplink: jest.fn(), openArcheraOfferModal: () => openArcheraOfferModal() }));
jest.mock('../modal', () => ({ closeModal: jest.fn() }));
jest.mock('../recommendations', () => ({
  setupRecommendationsHandlers: jest.fn(),
  getPurchaseModalSession: () => 1,
  getPurchaseModalRecommendations: () => [singleRec],
  clearPurchaseModalRecommendations: jest.fn(),
  getFanOutBuckets: () => (fanOutBuckets ? fanOutBuckets.map((b) => ({ ...b })) : null),
  clearFanOutBuckets: () => { clearFanOutBuckets(); fanOutBuckets = null; },
  retainFanOutBuckets: (ids: Set<string>) => {
    fanOutBuckets = (fanOutBuckets ?? []).filter((b) => ids.has(b['id'] as string));
  },
  getExecuteMode: () => '',
  clearExecuteMode: jest.fn(),
  fanOutBucketAccountLabel: (b: { id?: string }) => `acct-${b.id}`,
  getAccountName: () => 'acct',
}));

import { executePurchase } from '../api/purchases';
import { handleExecutePurchase } from '../appflow/purchase';

function make422(details: Record<string, unknown>, message = 'over recommended'): Error & { status: number; details: Record<string, unknown> } {
  const err = new Error(message) as Error & { status: number; details: Record<string, unknown> };
  err.status = 422;
  err.details = details;
  return err;
}

const flush = async (): Promise<void> => {
  for (let i = 0; i < 8; i++) await Promise.resolve();
};

describe('T33 purchase quantity override', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    fanOutBuckets = null;
    confirmDialog.mockResolvedValue(true);
    document.body.innerHTML = '<button id="execute-purchase-btn"></button>';
  });

  it('executePurchase includes quantity_override_confirmation only when provided', async () => {
    apiRequest.mockResolvedValue({ execution_id: 'e1', status: 'pending' });

    await executePurchase([singleRec as never], 100, undefined);
    const firstBody = JSON.parse((apiRequest.mock.calls[0]![1] as { body: string }).body) as Record<string, unknown>;
    expect(firstBody).not.toHaveProperty('quantity_override_confirmation');

    await executePurchase([singleRec as never], 100, undefined, 'buy 12 instead of 8');
    const secondBody = JSON.parse((apiRequest.mock.calls[1]![1] as { body: string }).body) as Record<string, unknown>;
    expect(secondBody['quantity_override_confirmation']).toBe('buy 12 instead of 8');
  });

  it('prompts with requireText on 422 QUANTITY_ABOVE_RECOMMENDED and resubmits with phrase', async () => {
    apiRequest
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 12 instead of 8',
        over_recommended: [{ index: 0, description: 'EC2 m5.large us-east-1', recommended: 8, requested: 12 }],
      }))
      .mockResolvedValueOnce({ execution_id: 'exec-ok', status: 'pending', email_sent: true });

    await handleExecutePurchase();

    expect(confirmDialog).toHaveBeenCalledTimes(2);
    const overrideCall = confirmDialog.mock.calls[1]![0] as { requireText: string; body: HTMLElement };
    expect(overrideCall.requireText).toBe('buy 12 instead of 8');
    expect(overrideCall.body.textContent).toContain('EC2 m5.large us-east-1: requested 12, recommended 8');

    expect(apiRequest).toHaveBeenCalledTimes(2);
    const retryBody = JSON.parse((apiRequest.mock.calls[1]![1] as { body: string }).body) as Record<string, unknown>;
    expect(retryBody['quantity_override_confirmation']).toBe('buy 12 instead of 8');
    expect(closePurchaseModal).toHaveBeenCalledTimes(1);
  });

  it('replaces the shown phrase when count changes between refusal and confirmation', async () => {
    apiRequest
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 12 instead of 8',
        over_recommended: [{ index: 0, description: 'EC2 m5.large', recommended: 8, requested: 12 }],
      }))
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 12 instead of 6',
        over_recommended: [{ index: 0, description: 'EC2 m5.large', recommended: 6, requested: 12 }],
      }))
      .mockResolvedValueOnce({ execution_id: 'exec-ok', status: 'pending', email_sent: true });

    await handleExecutePurchase();

    expect(confirmDialog).toHaveBeenCalledTimes(3);
    const secondPrompt = confirmDialog.mock.calls[2]![0] as { requireText: string; body: HTMLElement };
    expect(secondPrompt.requireText).toBe('buy 12 instead of 6');
    expect(secondPrompt.body.textContent).toContain('recommended 6');

    const finalBody = JSON.parse((apiRequest.mock.calls[2]![1] as { body: string }).body) as Record<string, unknown>;
    expect(finalBody['quantity_override_confirmation']).toBe('buy 12 instead of 6');
  });

  it('keeps modal open and skips phrase prompt on 422 RECOMMENDATION_CHANGED', async () => {
    apiRequest.mockRejectedValueOnce(make422({
      code: 'RECOMMENDATION_CHANGED',
      over_recommended: [{ index: 0, description: 'EC2 m5.large', recommended: 8, requested: 12 }],
    }));

    await handleExecutePurchase();

    expect(confirmDialog).toHaveBeenCalledTimes(1);
    expect(closePurchaseModal).not.toHaveBeenCalled();
    const toasts = showToast.mock.calls.map((c) => (c[0] as { message: string }).message).join('\n');
    expect(toasts).toMatch(/Refresh recommendations/i);
  });

  it('keeps modal open when user cancels the override dialog', async () => {
    confirmDialog.mockResolvedValueOnce(true).mockResolvedValueOnce(false);
    apiRequest.mockRejectedValueOnce(make422({
      code: 'QUANTITY_ABOVE_RECOMMENDED',
      required_confirmation: 'buy 12 instead of 8',
      over_recommended: [{ index: 0, description: 'EC2 m5.large', recommended: 8, requested: 12 }],
    }));

    await handleExecutePurchase();

    expect(apiRequest).toHaveBeenCalledTimes(1);
    expect(closePurchaseModal).not.toHaveBeenCalled();
  });

  it('fan-out: surfaces per-bucket 422 override action and retries only the refused bucket', async () => {
    fanOutBuckets = [
      { id: 'b0', provider: 'aws', service: 'ec2', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'ec2', count: 2 }] },
      { id: 'b1', provider: 'azure', service: 'vm', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'vm', count: 10 }] },
    ];
    document.body.innerHTML = `
      <div id="purchase-modal" class="modal">
        <div id="purchase-details">
          <div id="fanout-summary"></div>
          <section class="fanout-bucket" data-bucket-id="b0"><h4>ec2</h4><select><option>no-upfront</option></select></section>
          <section class="fanout-bucket" data-bucket-id="b1"><h4>vm</h4><select><option>no-upfront</option></select></section>
        </div>
        <button id="execute-purchase-btn"></button>
      </div>`;

    apiRequest
      .mockResolvedValueOnce({ execution_id: 'exec-aws', status: 'pending', email_sent: true })
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 10 instead of 4',
        over_recommended: [{ index: 0, description: 'Azure VM D2s_v3', recommended: 4, requested: 10 }],
      }));

    await handleExecutePurchase();

    expect(closePurchaseModal).not.toHaveBeenCalled();
    const b1 = document.querySelector<HTMLElement>('section.fanout-bucket[data-bucket-id="b1"]')!;
    const overrideBtn = b1.querySelector<HTMLButtonElement>('.fanout-bucket-override-btn')!;
    expect(overrideBtn).not.toBeNull();

    apiRequest.mockResolvedValueOnce({ execution_id: 'exec-az', status: 'pending', email_sent: true });
    overrideBtn.click();
    await flush();

    const overridePrompt = confirmDialog.mock.calls[1]![0] as { requireText: string };
    expect(overridePrompt.requireText).toBe('buy 10 instead of 4');
    const retryBody = JSON.parse((apiRequest.mock.calls[2]![1] as { body: string }).body) as Record<string, unknown>;
    expect(retryBody['quantity_override_confirmation']).toBe('buy 10 instead of 4');
    expect(closePurchaseModal).toHaveBeenCalledTimes(1);
    expect(openArcheraOfferModal).toHaveBeenCalledTimes(1);
  });

  it('fan-out: RECOMMENDATION_CHANGED shows refresh message with no override button', async () => {
    fanOutBuckets = [
      { id: 'b0', provider: 'aws', service: 'ec2', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'ec2', count: 2 }] },
      { id: 'b1', provider: 'azure', service: 'vm', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'vm', count: 10 }] },
    ];
    document.body.innerHTML = `
      <div id="purchase-modal" class="modal">
        <div id="purchase-details">
          <div id="fanout-summary"></div>
          <section class="fanout-bucket" data-bucket-id="b0"><h4>ec2</h4><select><option>no-upfront</option></select></section>
          <section class="fanout-bucket" data-bucket-id="b1"><h4>vm</h4><select><option>no-upfront</option></select></section>
        </div>
        <button id="execute-purchase-btn"></button>
      </div>`;

    apiRequest
      .mockResolvedValueOnce({ execution_id: 'exec-aws', status: 'pending', email_sent: true })
      .mockRejectedValueOnce(make422({ code: 'RECOMMENDATION_CHANGED', over_recommended: [] }));

    await handleExecutePurchase();

    const b1 = document.querySelector<HTMLElement>('section.fanout-bucket[data-bucket-id="b1"]')!;
    expect(b1.querySelector('.fanout-bucket-override-btn')).toBeNull();
    expect(b1.querySelector('.fanout-bucket-result')?.textContent).toMatch(/Refresh recommendations/i);
  });

  it('fan-out override: does not close or mutate a newly opened modal if replaced in flight', async () => {
    fanOutBuckets = [
      { id: 'b0', provider: 'aws', service: 'ec2', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'ec2', count: 2 }] },
      { id: 'b1', provider: 'azure', service: 'vm', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'vm', count: 10 }] },
    ];
    document.body.innerHTML = `
      <div id="purchase-modal" class="modal">
        <div id="purchase-details">
          <div id="fanout-summary"></div>
          <section class="fanout-bucket" data-bucket-id="b0"><h4>ec2</h4><select class="fanout-bucket-payment"><option>no-upfront</option></select></section>
          <section class="fanout-bucket" data-bucket-id="b1"><h4>vm</h4><select class="fanout-bucket-payment"><option>no-upfront</option></select></section>
        </div>
        <button id="execute-purchase-btn"></button>
      </div>`;

    apiRequest
      .mockResolvedValueOnce({ execution_id: 'exec-aws', status: 'pending', email_sent: true })
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 10 instead of 4',
        over_recommended: [{ index: 0, description: 'Azure VM', recommended: 4, requested: 10 }],
      }));
    await handleExecutePurchase();

    let resolveOverride: (v: unknown) => void = () => undefined;
    apiRequest.mockReturnValueOnce(new Promise((r) => { resolveOverride = r; }));

    const execBtn = document.getElementById('execute-purchase-btn') as HTMLButtonElement;
    const b1Select = document.querySelector<HTMLSelectElement>('section.fanout-bucket[data-bucket-id="b1"] select')!;
    const overrideBtn = document.querySelector<HTMLButtonElement>('section.fanout-bucket[data-bucket-id="b1"] .fanout-bucket-override-btn')!;
    overrideBtn.click();
    await flush();

    // While POST is in flight, execute button and failed bucket payment select are disabled.
    expect(execBtn.disabled).toBe(true);
    expect(b1Select.disabled).toBe(true);

    // Replace modal with a brand-new bulk modal before the override POST settles.
    fanOutBuckets = [{ id: 'next-0', provider: 'gcp', service: 'gce', term: 1, payment: 'monthly', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'gce', count: 1 }] }];
    document.body.innerHTML = `
      <div id="purchase-modal" class="modal">
        <div id="purchase-details">
          <div id="fanout-summary"></div>
          <section class="fanout-bucket" data-bucket-id="next-0"><h4>gce</h4><select class="fanout-bucket-payment"><option>monthly</option></select></section>
        </div>
        <button id="execute-purchase-btn">Send for approval</button>
      </div>`;

    resolveOverride({ execution_id: 'exec-az', status: 'pending', email_sent: true });
    await flush();

    expect(closePurchaseModal).not.toHaveBeenCalled();
    expect(clearFanOutBuckets).not.toHaveBeenCalled();
    expect(fanOutBuckets.map((b) => b['id'])).toEqual(['next-0']);
    expect((document.getElementById('execute-purchase-btn') as HTMLButtonElement).disabled).toBe(false);
  });

  it('fan-out override: respects updated payment, handles duplicate + payment_adjustments on final bucket', async () => {
    fanOutBuckets = [
      { id: 'b0', provider: 'aws', service: 'ec2', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'ec2', count: 2 }] },
      { id: 'b1', provider: 'azure', service: 'vm', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'vm', count: 10 }] },
    ];
    document.body.innerHTML = `
      <div id="purchase-modal" class="modal">
        <div id="purchase-details">
          <div id="fanout-summary"></div>
          <section class="fanout-bucket" data-bucket-id="b0"><h4>ec2</h4><select class="fanout-bucket-payment"><option>no-upfront</option></select></section>
          <section class="fanout-bucket" data-bucket-id="b1"><h4>vm</h4><select class="fanout-bucket-payment"><option>no-upfront</option></select></section>
        </div>
        <button id="execute-purchase-btn"></button>
      </div>`;

    apiRequest
      .mockResolvedValueOnce({ execution_id: 'exec-aws', status: 'pending', email_sent: true })
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 10 instead of 4',
        over_recommended: [{ index: 0, description: 'Azure VM', recommended: 4, requested: 10 }],
      }));
    await handleExecutePurchase();

    // Simulate user changing b1's payment option before clicking Override.
    fanOutBuckets![0]!['payment'] = 'all-upfront';
    apiRequest.mockResolvedValueOnce({
      execution_id: 'dup12345-0000',
      status: 'pending',
      duplicate: true,
      payment_adjustments: [{ provider: 'azure', service: 'vm', requested_payment_option: 'all-upfront', applied_payment_option: 'monthly' }],
    });

    document.querySelector<HTMLButtonElement>('.fanout-bucket-override-btn')!.click();
    await flush();

    const sentBody = JSON.parse((apiRequest.mock.calls[2]![1] as { body: string }).body) as {
      recommendations: Array<{ payment: string }>;
    };
    expect(sentBody.recommendations[0]!.payment).toBe('all-upfront');
    const msgs = showToast.mock.calls.map((c) => (c[0] as { message: string }).message).join('\n');
    expect(msgs).toContain('dup12345');
    expect(msgs).toMatch(/existing execution/i);
    expect(msgs).toMatch(/monthly/i);
    expect(closePurchaseModal).toHaveBeenCalledTimes(1);
  });

  it('fan-out override: replaces phrase on fresh 422 and keeps modal open when other failed buckets remain', async () => {
    fanOutBuckets = [
      { id: 'b0', provider: 'aws', service: 'ec2', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'ec2', count: 2 }] },
      { id: 'b1', provider: 'azure', service: 'vm', term: 1, payment: 'no-upfront', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'vm', count: 10 }] },
      { id: 'b2', provider: 'gcp', service: 'gce', term: 1, payment: 'monthly', capacityPercent: 100, paymentSource: 'toolbar', recs: [{ service: 'gce', count: 5 }] },
    ];
    document.body.innerHTML = `
      <div id="purchase-modal" class="modal">
        <div id="purchase-details">
          <div id="fanout-summary"></div>
          <section class="fanout-bucket" data-bucket-id="b0"><h4>ec2</h4><select class="fanout-bucket-payment"><option>no-upfront</option></select></section>
          <section class="fanout-bucket" data-bucket-id="b1"><h4>vm</h4><select class="fanout-bucket-payment"><option>no-upfront</option></select></section>
          <section class="fanout-bucket" data-bucket-id="b2"><h4>gce</h4><select class="fanout-bucket-payment"><option>monthly</option></select></section>
        </div>
        <button id="execute-purchase-btn"></button>
      </div>`;

    apiRequest
      .mockResolvedValueOnce({ execution_id: 'exec-aws', status: 'pending', email_sent: true })
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 10 instead of 4',
        over_recommended: [{ index: 0, description: 'Azure VM', recommended: 4, requested: 10 }],
      }))
      .mockRejectedValueOnce(new Error('GCP quota'));
    await handleExecutePurchase();

    apiRequest
      .mockRejectedValueOnce(make422({
        code: 'QUANTITY_ABOVE_RECOMMENDED',
        required_confirmation: 'buy 10 instead of 3',
        over_recommended: [{ index: 0, description: 'Azure VM', recommended: 3, requested: 10 }],
      }))
      .mockResolvedValueOnce({ execution_id: 'exec-az', status: 'pending', email_sent: true });

    document.querySelector<HTMLButtonElement>('section.fanout-bucket[data-bucket-id="b1"] .fanout-bucket-override-btn')!.click();
    await flush();

    expect((confirmDialog.mock.calls[2]![0] as { requireText: string }).requireText).toBe('buy 10 instead of 3');
    expect(closePurchaseModal).not.toHaveBeenCalled();
    expect(document.getElementById('execute-purchase-btn')!.textContent).toBe('Retry 1 failed');
    expect((document.getElementById('execute-purchase-btn') as HTMLButtonElement).disabled).toBe(false);
    expect(fanOutBuckets.map((b) => b['id'])).toEqual(['b2']);
  });
});

import { getInsuranceComparison, getInsuranceExecutionRecommendation, getInsuranceRecommendation, getInsuranceStatus } from '../api/insurance';
import { apiRequest } from '../api/client';

jest.mock('../api/client', () => ({ apiRequest: jest.fn() }));

describe('insurance api', () => {
  beforeEach(() => jest.resetAllMocks());

  it('status is a plain GET with no query or body', async () => {
    await getInsuranceStatus();
    expect(apiRequest).toHaveBeenCalledWith('/insurance/status');
  });

  it('comparison is a plain GET with no query or body', async () => {
    await getInsuranceComparison();
    expect(apiRequest).toHaveBeenCalledWith('/insurance/comparison');
  });

  it('comparison encodes optional filters in query string when provided', async () => {
    await getInsuranceComparison({
      line_item_ids: ['id-1', 'id-2'],
      contract_terms: ['one_year'],
      payment_options: ['no_upfront', 'all_upfront'],
    });
    expect(apiRequest).toHaveBeenCalledWith(
      '/insurance/comparison?line_item_ids=id-1&line_item_ids=id-2&contract_terms=one_year&payment_options=no_upfront&payment_options=all_upfront',
    );
  });

  it('recommendation quote is a GET on the encoded id and forwards the signal', async () => {
    const ac = new AbortController();
    await getInsuranceRecommendation('a/b c', ac.signal);
    expect(apiRequest).toHaveBeenCalledWith('/insurance/recommendations/a%2Fb%20c', { signal: ac.signal });
    await getInsuranceRecommendation('x');
    expect(apiRequest).toHaveBeenLastCalledWith('/insurance/recommendations/x', {});
  });

  it('execution quote is a GET on the two encoded ids with no query or body, forwarding signal and timeout', async () => {
    const ac = new AbortController();
    await getInsuranceExecutionRecommendation('e/1', 'r 2', ac.signal, 25_000);
    expect(apiRequest).toHaveBeenCalledWith('/insurance/executions/e%2F1/recommendations/r%202', { signal: ac.signal, timeoutMs: 25_000 });
    await getInsuranceExecutionRecommendation('e', 'r');
    expect(apiRequest).toHaveBeenLastCalledWith('/insurance/executions/e/recommendations/r', {});
  });
});

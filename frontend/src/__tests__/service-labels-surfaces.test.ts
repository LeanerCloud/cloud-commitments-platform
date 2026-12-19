import { describeGroup } from '../lib/plan-groups';
import { extractPlanInfo } from '../plansflow/planModel';
import { renderPlannedPurchaseRow } from '../plansflow/plannedRows';
import type { PlannedPurchase } from '../api';

// Ladder cards, the planned queue and selection groups name a service through the same serviceLabel.
describe('service names are consistent across ladder surfaces', () => {
  test.each([['gcp', 'compute', 'Compute'], ['azure', 'compute', 'Compute'], ['aws', 'ec2', 'EC2']])('%s %s shows %s', (provider, service, label) => {
    const info = extractPlanInfo({
      id: 'p', name: 'Ladder', enabled: true, auto_purchase: false,
      services: { [`${provider}:${service}`]: { provider, service, term: 1, coverage: 80 } },
    } as never);
    expect(info.serviceDisplay).toBe(label);
    expect(describeGroup({ provider, service, term: 1, payment: 'monthly' }, 2)).toContain(`${provider.toUpperCase()} ${label}, `);
    const row = renderPlannedPurchaseRow({
      id: 'x', plan_id: 'p', plan_name: 'Ladder', scheduled_date: '2030-01-01', provider, service,
      step_number: 1, total_steps: 2, status: 'pending',
    } as unknown as PlannedPurchase);
    expect(row).toContain(`<td>${label}</td>`);
  });
});

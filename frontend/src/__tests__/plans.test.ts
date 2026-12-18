/**
 * Plans module tests
 */
// The harness registers the module mocks, so it must be imported first.
import {
  mockConfirmDialog,
  mockOpenArcheraOfferModal,
} from './plans-harness';
import { httpStatusMessage } from '../api/errors';
import {
  loadPlans,
  closePlanModal,
  openCreatePlanModal,
  openNewPlanModal,
  _resetRampHandlersForTest,
} from '../plans';

import * as api from '../api';
import * as state from '../state';

describe('Ladders Module', () => {
  beforeEach(() => {
    mockOpenArcheraOfferModal.mockClear();
    // Reset DOM with full form structure
    document.body.innerHTML = `
      <div id="plans-list"></div>
      <div id="planned-purchases-list"></div>
      <div id="plan-modal" class="hidden">
        <h3 id="plan-modal-title">New ladder</h3>
        <form id="plan-form">
          <input type="hidden" id="plan-id">
          <input type="text" id="plan-name">
          <textarea id="plan-description"></textarea>
          <p id="plan-selection-groups-intro" hidden></p>
          <ul id="plan-selection-groups" hidden></ul>
          <div id="plan-service-fields">
          <select id="plan-provider">
            <option value="aws">AWS</option>
            <option value="azure">Azure</option>
            <option value="gcp">GCP</option>
          </select>
          <select id="plan-service">
            <optgroup label="AWS Services" data-provider="aws">
              <option value="ec2">EC2</option>
              <option value="rds">RDS</option>
            </optgroup>
            <!-- Issue #241: mirrors the real markup's AWS Savings Plans
                 optgroup, whose human-readable label ("Savings Plans") does
                 not contain "aws" -- only the data-provider attribute ties
                 it to the AWS provider. -->
            <optgroup label="Savings Plans" data-provider="aws">
              <option value="savings-plans-compute">Compute SP</option>
            </optgroup>
            <optgroup label="Azure Services" data-provider="azure">
              <option value="compute">Compute</option>
            </optgroup>
            <optgroup label="GCP Services" data-provider="gcp">
              <option value="compute">Compute</option>
            </optgroup>
          </select>
          <select id="plan-term">
            <option value="1">1 Year</option>
            <option value="3">3 Years</option>
          </select>
          <select id="plan-payment">
            <option value="no-upfront">No Upfront</option>
            <option value="partial-upfront">Partial Upfront</option>
            <option value="all-upfront">All Upfront</option>
          </select>
          </div>
          <input type="number" id="plan-coverage" value="80">
          <input type="checkbox" id="plan-auto-purchase">
          <input type="text" id="plan-max-step-commitment">
          <p id="plan-auto-purchase-state"></p>
          <input type="number" id="plan-notify-days" value="3">
          <input type="checkbox" id="plan-enabled" checked>
          <input type="radio" name="ramp-schedule" value="immediate" checked>
          <input type="radio" name="ramp-schedule" value="weekly-25pct">
          <input type="radio" name="ramp-schedule" value="monthly-10pct">
          <input type="radio" name="ramp-schedule" value="custom">
          <div id="custom-ramp-config" class="hidden">
            <input type="number" id="ramp-step-percent" value="20">
            <input type="number" id="ramp-interval-days" value="7">
          </div>
          <!-- Target Accounts section (universal-plans fix). The hidden
               plan-account-ids field is the contract between renderPlan
               AccountChips and savePlan; the submit button's disabled
               state is recomputed every time the chip list changes. -->
          <div id="plan-accounts-selected" class="selected-accounts"></div>
          <input type="hidden" id="plan-account-ids" value="">
          <div id="plan-filters-notice" class="hidden"></div>
          <button type="submit">Save ladder</button>
        </form>
      </div>
      <div id="purchase-modal" class="hidden"></div>
    `;

    jest.clearAllMocks();
    window.alert = jest.fn();
    window.confirm = jest.fn().mockReturnValue(true);
    // Default confirmDialog to confirmed so tests that don't override it
    // behave like the old window.confirm() returning true (finding 11-L2).
    mockConfirmDialog.mockResolvedValue(true);
    // Reset ramp-handlers install-once guard: DOM is rebuilt each beforeEach,
    // so static modal elements are fresh and need listeners re-attached (H3 fix).
    _resetRampHandlersForTest();
  });

  describe('ladder cap and global state on modal open', () => {
    test.each([true, false, undefined])('shows the read-only global state %s', async (enabled) => {
      (api.getConfig as jest.Mock).mockResolvedValue({ global: { auto_purchase_enabled: enabled } });
      openNewPlanModal();
      await Promise.resolve();
      expect(document.getElementById('plan-auto-purchase-state')?.textContent).toContain(enabled === true ? 'Global Auto-Purchase is on.' : enabled === false ? 'Global Auto-Purchase is off. The ladder will save, but no step runs automatically until an admin turns it on.' : 'could not be loaded');
    });

    test('does not fetch configuration without permission', () => {
      (state.getCurrentUser as jest.Mock).mockReturnValueOnce({ id: 'reader', groups: [], effectivePermissions: [] });
      openNewPlanModal();
      expect(api.getConfig).not.toHaveBeenCalled();
      expect(document.getElementById('plan-auto-purchase-state')?.textContent).toContain('unavailable to you');
    });

    test('shows configuration read failure explicitly', async () => {
      (api.getConfig as jest.Mock).mockRejectedValueOnce(new Error('unavailable'));
      openNewPlanModal();
      await Promise.resolve();
      expect(document.getElementById('plan-auto-purchase-state')?.textContent).toContain('could not be loaded');
    });

    test('does not let a stale configuration response overwrite a new modal session', async () => {
      let finish!: (config: unknown) => void;
      (api.getConfig as jest.Mock).mockReturnValueOnce(new Promise(resolve => { finish = resolve; }));
      openNewPlanModal();
      closePlanModal();
      (api.getConfig as jest.Mock).mockResolvedValueOnce({ global: { auto_purchase_enabled: false } });
      openNewPlanModal();
      await Promise.resolve();
      finish({ global: { auto_purchase_enabled: true } });
      await Promise.resolve();
      expect(document.getElementById('plan-auto-purchase-state')?.textContent).toContain('Global Auto-Purchase is off.');
    });

    test('new and selected-recommendation modals clear an existing cap', () => {
      const cap = document.getElementById('plan-max-step-commitment') as HTMLInputElement;
      cap.value = '100.10';
      openNewPlanModal();
      expect(cap.value).toBe('');
      cap.value = '100.10';
      openCreatePlanModal();
      expect(cap.value).toBe('');
    });
  });

  describe('loadPlans', () => {
    test('fetches and renders ladders', async () => {
      (api.getPlans as jest.Mock).mockResolvedValue({
        plans: [
          {
            id: 'plan-1',
            name: 'Test Ladder',
            enabled: true,
            auto_purchase: true,
            services: {
              'ec2': {
                provider: 'aws',
                service: 'ec2',
                enabled: true,
                term: 1,
                payment: 'all-upfront',
                coverage: 80
              }
            },
            ramp_schedule: {
              type: 'immediate',
              percent_per_step: 100,
              step_interval_days: 0,
              current_step: 2,
              total_steps: 4
            }
          }
        ]
      });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      await loadPlans();

      const list = document.getElementById('plans-list');
      expect(list?.innerHTML).toContain('Test Ladder');
      // #1683: the Service field shows the display name.
      expect(list?.innerHTML).toContain('EC2');
    });

    test.each([
      [{ current_step: 2, total_steps: 4 }, '2/4 steps'],
      [{ current_step: 0, total_steps: 0 }, '\u2014'],
      [{ current_step: 0 }, '\u2014'],
    ])('ramp progress %j renders %s instead of a fabricated 0/1 (#136)', async (steps, expected) => {
      (api.getPlans as jest.Mock).mockResolvedValue({
        plans: [{
          id: 'plan-1', name: 'Ramp Ladder', enabled: true, auto_purchase: true,
          services: { ec2: { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'all-upfront', coverage: 80 } },
          ramp_schedule: { type: 'weekly', percent_per_step: 25, step_interval_days: 7, ...steps },
        }],
      });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      await loadPlans();

      const progress = Array.from(document.querySelectorAll('#plans-list .plan-detail'))
        .find((el) => el.querySelector('.plan-detail-label')?.textContent === 'Progress');
      expect(progress?.querySelector('.plan-detail-value')?.textContent).toBe(expected);
    });

    test('a ladder with no ramp_schedule renders progress as unknown, not 0/1 (#151)', async () => {
      (api.getPlans as jest.Mock).mockResolvedValue({
        plans: [{
          id: 'plan-1', name: 'No Ramp Ladder', enabled: true, auto_purchase: true,
          services: { ec2: { provider: 'aws', service: 'ec2', enabled: true, term: 1, payment: 'all-upfront', coverage: 80 } },
        }],
      });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      await loadPlans();

      const progress = Array.from(document.querySelectorAll('#plans-list .plan-detail'))
        .find((el) => el.querySelector('.plan-detail-label')?.textContent === 'Progress');
      expect(progress?.querySelector('.plan-detail-value')?.textContent).toBe('\u2014');
      expect(document.getElementById('plans-list')?.textContent).toContain('Immediate');
    });

    test('multi-SP ladder summary lists every plan-type covered (issue #131)', async () => {
      // Pre-fix: extractPlanInfo took serviceValues[0], so a plan
      // covering both Compute SP and SageMaker SP rendered only
      // "Compute Savings Plans" — the SageMaker side was hidden.
      // Post-fix: every entry is rendered, comma-joined, with the
      // SP slugs abbreviated so 4 plan-types still fit in the card.
      (api.getPlans as jest.Mock).mockResolvedValue({
        plans: [
          {
            id: 'plan-multi-sp',
            name: 'Multi SP ladder',
            enabled: true,
            auto_purchase: true,
            services: {
              'aws:savings-plans-compute': {
                provider: 'aws',
                service: 'savings-plans-compute',
                enabled: true,
                term: 3,
                payment: 'no-upfront',
                coverage: 80,
              },
              'aws:savings-plans-sagemaker': {
                provider: 'aws',
                service: 'savings-plans-sagemaker',
                enabled: true,
                term: 3,
                payment: 'no-upfront',
                coverage: 80,
              },
            },
            ramp_schedule: {
              type: 'immediate',
              percent_per_step: 100,
              step_interval_days: 0,
              current_step: 0,
              total_steps: 1,
            },
          },
        ],
      });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      await loadPlans();

      const list = document.getElementById('plans-list');
      expect(list?.innerHTML).toContain('Compute SP');
      expect(list?.innerHTML).toContain('SageMaker SP');
      // The pre-fix "Multiple" placeholder must be gone.
      expect(list?.innerHTML).not.toContain('Multiple');
    });

    test('single-service ladder still renders one label (no regression)', async () => {
      (api.getPlans as jest.Mock).mockResolvedValue({
        plans: [
          {
            id: 'plan-ec2',
            name: 'EC2 only',
            enabled: true,
            services: { ec2: { provider: 'aws', service: 'ec2', term: 3, coverage: 80 } },
            ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0, current_step: 0, total_steps: 1 },
          },
        ],
      });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      await loadPlans();

      const list = document.getElementById('plans-list');
      // #1683: the Service field shows the display name, not the slug.
      const values = Array.from(list?.querySelectorAll('.plan-detail') ?? [])
        .filter((d) => d.querySelector('.plan-detail-label')?.textContent === 'Service')
        .map((d) => d.querySelector('.plan-detail-value')?.textContent);
      expect(values).toEqual(['EC2']);
    });

    test('shows empty message when no ladders', async () => {
      (api.getPlans as jest.Mock).mockResolvedValue({
        plans: []
      });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      await loadPlans();

      const list = document.getElementById('plans-list');
      expect(list?.innerHTML).toContain('No ladders configured');
    });

    test('provider filter derives provider from first service entry', async () => {
      // Regression: backend config.PurchasePlan has no top-level
      // `provider` field — it lives on each service inside the `services`
      // map. Filtering via p.provider directly returned 0 rows every
      // time and was the cause of "switching Provider: AWS empties the
      // list" seen in the 2026-04-22 screenshots.
      //
      // Issue #344 T2: provider filter source moved from a per-section
      // <select> to the global topbar (state.ts). Simulate "user picked
      // AWS in the topbar" by pointing the mock at 'aws'.
      const state = await import('../state');
      (state.getCurrentProvider as jest.Mock).mockReturnValue('aws');

      (api.getPlans as jest.Mock).mockResolvedValue({
        plans: [
          {
            id: 'plan-aws',
            name: 'AWS fanout',
            enabled: true,
            services: { ec2: { provider: 'aws', service: 'ec2', term: 3, coverage: 80 } },
            ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0, current_step: 0, total_steps: 1 },
          },
          {
            id: 'plan-gcp',
            name: 'GCP CUDs',
            enabled: true,
            services: { compute: { provider: 'gcp', service: 'compute', term: 3, coverage: 80 } },
            ramp_schedule: { type: 'immediate', percent_per_step: 100, step_interval_days: 0, current_step: 0, total_steps: 1 },
          },
        ],
      });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      try {
        await loadPlans();

        const list = document.getElementById('plans-list');
        expect(list?.innerHTML).toContain('AWS fanout');
        expect(list?.innerHTML).not.toContain('GCP CUDs');
      } finally {
        // Restore the mock so the next test's "no provider scope"
        // default holds (it relies on getCurrentProvider returning '').
        (state.getCurrentProvider as jest.Mock).mockReturnValue('');
      }
    });

    describe('ladders with several service groups (#1746)', () => {
      const ramp = { type: 'immediate', percent_per_step: 100, step_interval_days: 0, current_step: 0, total_steps: 1 };
      const group = (provider: string, service: string, term: number, coverage: number, extra: object = {}) =>
        ({ provider, service, enabled: true, term, payment: 'all-upfront', coverage, ...extra });
      const bound = {
        id: 'plan-bound', name: 'Bound mix', enabled: true,
        services: {
          'aws/ec2#g1': group('aws', 'ec2', 3, 70, { bound_count: 5 }),
          'aws/ec2#g2': group('aws', 'ec2', 1, 80, { bound_count: 2 }),
          'azure/compute#g3': group('azure', 'compute', 1, 80, { bound_count: 4 }),
          'gcp/compute#g4': group('gcp', 'compute', 1, 0, { bound_count: 0 }),
        },
        ramp_schedule: { ...ramp, allocation_mode: 'bound_groups' },
      };
      const unmarked = {
        id: 'plan-legacy', name: 'Legacy two providers', enabled: true,
        services: { ec2: group('aws', 'ec2', 3, 80, { bound_count: 9 }), compute: group('azure', 'compute', 1, 60) },
        ramp_schedule: ramp,
      };
      const detail = (label: string, planName: string) => {
        const card = Array.from(document.querySelectorAll('.plan-card')).find((c) => c.textContent?.includes(planName));
        return Array.from(card?.querySelectorAll('.plan-detail') ?? [])
          .find((d) => d.querySelector('.plan-detail-label')?.textContent === label)?.querySelector('.plan-detail-value')?.textContent;
      };
      const load = async (provider: string) => {
        const state = await import('../state');
        (state.getCurrentProvider as jest.Mock).mockReturnValue(provider);
        (api.getPlans as jest.Mock).mockResolvedValue({ plans: [bound, unmarked] });
        (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });
        try { await loadPlans(); } finally { (state.getCurrentProvider as jest.Mock).mockReturnValue(''); }
      };

      test('a bound ladder card shows every provider, service, term, coverage and the recommendation count', async () => {
        await load('');
        expect(detail('Service', 'Bound mix')).toBe('EC2, Compute');
        expect(detail('Term', 'Bound mix')).toContain(',');
        expect(detail('Coverage', 'Bound mix')).toBe('70%, 80%, 0%');
        expect(detail('Recommendations', 'Bound mix')).toBe('11');
        expect(detail('Provider', 'Bound mix')).toMatch(/AWS.*Azure/i);
        expect(detail('Provider', 'Legacy two providers')).not.toMatch(/Azure/i);
        expect(detail('Recommendations', 'Legacy two providers')).toBeUndefined();
        expect(detail('Coverage', 'Legacy two providers')).toBe('80%');
      });

      test('the provider filter keeps a bound ladder that has a group of that provider', async () => {
        await load('azure');
        expect(document.getElementById('plans-list')?.innerHTML).toContain('Bound mix');
        expect(document.getElementById('plans-list')?.innerHTML).not.toContain('Legacy two providers');
      });

      test('a ladder without the marker still filters on its first entry only', async () => {
        await load('aws');
        expect(document.getElementById('plans-list')?.innerHTML).toContain('Legacy two providers');
        await load('gcp');
        expect(document.getElementById('plans-list')?.innerHTML).not.toContain('Legacy two providers');
        expect(document.getElementById('plans-list')?.innerHTML).toContain('Bound mix');
      });
    });

    test('passes account_ids to api.getPlans when account filter is active (issue #705)', async () => {
      // Regression test for the Account global filter being non-functional
      // on the Plans page. loadPlans must forward the account selection to
      // api.getPlans so the backend can JOIN plan_accounts and prune the list.
      const state = await import('../state');
      const accountID = 'aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa';
      (state.getCurrentAccountIDs as jest.Mock).mockReturnValue([accountID]);

      (api.getPlans as jest.Mock).mockResolvedValue({ plans: [] });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      try {
        await loadPlans();

        expect(api.getPlans).toHaveBeenCalledWith({ account_ids: [accountID] });
      } finally {
        (state.getCurrentAccountIDs as jest.Mock).mockReturnValue([]);
      }
    });

    test('calls api.getPlans with empty object when no account is selected', async () => {
      // When no account chip is active, getPlans receives {} so the backend
      // returns all plans (no account_ids filter applied).
      const state = await import('../state');
      (state.getCurrentAccountIDs as jest.Mock).mockReturnValue([]);

      (api.getPlans as jest.Mock).mockResolvedValue({ plans: [] });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });

      await loadPlans();

      expect(api.getPlans).toHaveBeenCalledWith({});
    });

    test('shows error on API failure', async () => {
      (api.getPlans as jest.Mock).mockRejectedValue(new Error('API Error'));
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });
      console.error = jest.fn();

      await loadPlans();

      const list = document.getElementById('plans-list');
      expect(list?.innerHTML).toContain('Failed to load ladders');
    });

    describe('load error wording by status', () => {
      const fail = async (status: number, extra: object = {}) => {
        (api.getPlans as jest.Mock).mockRejectedValue(Object.assign(new Error(httpStatusMessage(status)), { status }, extra));
        (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });
        console.error = jest.fn();
        await loadPlans();
        const list = document.getElementById('plans-list')!;
        return { text: list.textContent ?? '', retry: list.querySelector('.error-callout-retry'), alert: list.querySelector('[role="alert"]') };
      };

      test('403 says permission and offers no retry', async () => {
        const { text, retry, alert } = await fail(403);
        expect(text).toContain('you do not have permission');
        expect(text).not.toContain('Try again');
        expect(retry).toBeNull();
        expect(alert).not.toBeNull();
      });

      test('429 with Retry-After names the wait and keeps retry', async () => {
        const { text, retry, alert } = await fail(429, { retryAfterSeconds: 30 });
        expect(text).toContain('Wait 30 seconds, then try again.');
        expect(text).not.toContain('Wait a moment and try again');
        expect(retry).not.toBeNull();
        expect(alert).not.toBeNull();
      });

      test('429 without Retry-After says to wait a moment', async () => {
        const { text } = await fail(429);
        expect(text).toContain('Wait a moment, then try again.');
        expect(text).not.toContain('Wait a moment and try again');
      });

      test('other statuses keep the generic hint and retry', async () => {
        const { text, retry } = await fail(503);
        expect(text).toContain('Try again; if the problem continues');
        expect(retry).not.toBeNull();
      });
    });

    test('card action buttons carry unique names that include the ladder name', async () => {
      const plans = [{ id: 'p-1', name: 'Alpha', enabled: true }, { id: 'p-2', name: 'Beta', enabled: true }];
      (api.getPlans as jest.Mock).mockResolvedValue({ plans });
      (api.getPlannedPurchases as jest.Mock).mockResolvedValue({ purchases: [] });
      await loadPlans();
      const cards = Array.from(document.querySelectorAll('.plan-card'));
      expect(cards).toHaveLength(2);
      for (const [i, card] of cards.entries()) {
        const buttons = Array.from(card.querySelectorAll('.plan-actions button'));
        expect(buttons.length).toBeGreaterThan(0);
        const names = buttons.map((button) => (button.getAttribute('aria-labelledby') ?? '').split(' ')
          .map((id) => document.getElementById(id)?.textContent?.trim()).join(' '));
        for (const name of names) expect(name).toMatch(new RegExp(`${plans[i]!.name}$`));
        expect(new Set(names).size).toBe(names.length);
        expect(names.some((name) => name.startsWith('History '))).toBe(true);
      }
    });

  });
});

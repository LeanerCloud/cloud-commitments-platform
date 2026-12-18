// A priced POST /api/plans/preview reply shared by the plan preview specs.

export const step = (n: number, date: string, patch: Record<string, unknown> = {}): Record<string, unknown> => ({
  step: n, date, cum_percent: n * 25, achieved_percent: n * 20, monthly_savings: n * 600, on_demand_monthly: n * 2000,
  commitment_monthly: n * 1400, upfront: 0, step_commitment_total: 4200, no_purchase_reason: null, hidden_until: null,
  delayed: false, held_sp_skipped: false, recurring_monthly: n * 1400, first_expiry: '2027-12-09', ...patch,
});
export const OK = {
  amount_status: 'ok', currency: 'USD', note: 'Savings and on-demand amounts are assumed to be in USD, the commitment currency.',
  baseline_on_demand_monthly: 10000, break_even_date: '2026-12-09',
  steps: [step(1, '2026-12-09'), step(2, '2026-12-16'), step(3, '2026-12-23'), step(4, '2026-12-30')],
};

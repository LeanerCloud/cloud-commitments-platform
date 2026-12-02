import type { PlanPreviewResponse } from '../../api/types-plans-history';

// Real JSON dumped from the Go handler for the 4-step weekly plan (dates shifted by the dump day).
export const okResponse: PlanPreviewResponse = {
  "amount_status": "ok",
  "currency": "USD",
  "note": "Savings and on-demand amounts are assumed to be in USD, the commitment currency.",
  "baseline_on_demand_monthly": 10000,
  "steps": [
    {
      "step": 1,
      "date": "2026-12-09",
      "cum_percent": 25,
      "achieved_percent": 20,
      "monthly_savings": 600,
      "on_demand_monthly": 2000,
      "commitment_monthly": 1400,
      "upfront": 16800,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    },
    {
      "step": 2,
      "date": "2026-12-12",
      "cum_percent": 50,
      "achieved_percent": 40,
      "monthly_savings": 1200,
      "on_demand_monthly": 4000,
      "commitment_monthly": 2800,
      "upfront": 33600,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    },
    {
      "step": 3,
      "date": "2026-12-16",
      "cum_percent": 75,
      "achieved_percent": 60,
      "monthly_savings": 1800,
      "on_demand_monthly": 6000,
      "commitment_monthly": 4200,
      "upfront": 50400,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    },
    {
      "step": 4,
      "date": "2026-12-23",
      "cum_percent": 100,
      "achieved_percent": 80,
      "monthly_savings": 2400,
      "on_demand_monthly": 8000,
      "commitment_monthly": 5600,
      "upfront": 67200,
      "step_commitment_total": 16800,
      "no_purchase_reason": null,
      "hidden_until": null,
      "delayed": false,
      "held_sp_skipped": false,
      "recurring_monthly": 0,
      "first_expiry": "2027-12-09"
    }
  ],
  "break_even_date": "2027-10-09",
  "first_expiry": "2027-12-09"
};

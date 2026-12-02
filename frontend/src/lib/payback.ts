import type { LocalRecommendation } from '../types';
import { isSavingsPlanService } from './purchase-compatibility';

const MONTHS_PER_YEAR = 12;

/**
 * Monthly savings before the amortised upfront is deducted, the denominator
 * of a payback period. AWS reservations and Azure report `savings` net of the
 * amortised upfront (Cost Explorer's own break-even only reproduces that way),
 * so upfront / savings overstates payback. Savings Plans and GCP are left as
 * reported: their semantics are not established. Mirrors
 * RecommendationRecord.AmortizedUpfrontMonthly in the backend.
 */
export function grossMonthlySavings(
  rec: Pick<LocalRecommendation, 'provider' | 'service' | 'term' | 'savings' | 'upfront_cost'>,
): number {
  const netOfUpfront = rec.provider === 'azure' || (rec.provider === 'aws' && !isSavingsPlanService(rec.service));
  const termMonths = rec.term * MONTHS_PER_YEAR;
  if (!netOfUpfront || !(rec.upfront_cost > 0) || !(termMonths > 0)) return rec.savings;
  return rec.savings + rec.upfront_cost / termMonths;
}

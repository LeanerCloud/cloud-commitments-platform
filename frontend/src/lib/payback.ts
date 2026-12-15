import type { LocalRecommendation } from '../types';
import { isSavingsPlanService } from './purchase-compatibility';

const MONTHS_PER_YEAR = 12;

export const PAYBACK_UNVERIFIED_LABEL_SUFFIX = ' (approximate)';
export const PAYBACK_UNVERIFIED_DETAIL = 'Savings Plans upfront payback unverified';
export const PAYBACK_UNVERIFIED_NOTE = 'Approximate; AWS Savings Plans payback is unverified against live Cost Explorer (reported savings may already deduct amortized upfront).';

function validBreakEven(breakEven: number | null | undefined): number | null {
  return typeof breakEven === 'number' && Number.isFinite(breakEven) && breakEven > 0 ? breakEven : null;
}

/**
 * True when an AWS Savings Plan carries an upfront cost without a
 * provider-reported break-even: Cost Explorer SP savings semantics are not
 * yet verified live (known_issues/45).
 */
export function isPaybackUnverified(
  rec: Pick<LocalRecommendation, 'provider' | 'service' | 'upfront_cost' | 'break_even_months'>,
): boolean {
  return rec.provider === 'aws' && isSavingsPlanService(rec.service) && rec.upfront_cost > 0 && validBreakEven(rec.break_even_months) === null;
}

/**
 * Monthly savings before the amortised upfront is deducted, the denominator
 * of a payback period. Prefers provider-reported `break_even_months` when
 * present so upfront / gross reproduces the provider figure; otherwise AWS
 * reservations and Azure add amortised upfront back to reported savings, while
 * Savings Plans and GCP are left as reported (their semantics are unverified).
 * Mirrors RecommendationRecord.AmortizedUpfrontMonthly in the backend.
 */
export function grossMonthlySavings(
  rec: Pick<LocalRecommendation, 'provider' | 'service' | 'term' | 'savings' | 'upfront_cost' | 'break_even_months'>,
): number {
  const breakEven = validBreakEven(rec.break_even_months);
  if (breakEven !== null && rec.upfront_cost > 0) return rec.upfront_cost / breakEven;
  const netOfUpfront = rec.provider === 'azure' || (rec.provider === 'aws' && !isSavingsPlanService(rec.service));
  const termMonths = rec.term * MONTHS_PER_YEAR;
  if (!netOfUpfront || !(rec.upfront_cost > 0) || !(termMonths > 0)) return rec.savings;
  return rec.savings + rec.upfront_cost / termMonths;
}

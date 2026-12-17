/**
 * Archera comparison API functions (read-only, explicit user action).
 */

import { apiRequest } from './client';
import type {
  ArcheraComparison,
  ArcheraComparisonFilters,
  ArcheraRecommendationComparison,
  InsuranceStatus,
} from './types';

/** Reports whether the comparison is configured. Makes no vendor call. */
export async function getInsuranceStatus(): Promise<InsuranceStatus> {
  return apiRequest<InsuranceStatus>('/insurance/status');
}

/** Fetches the Archera comparison now. One vendor request per call, no caching. */
export async function getInsuranceComparison(filters?: ArcheraComparisonFilters): Promise<ArcheraComparison> {
  const params = new URLSearchParams();
  for (const id of filters?.line_item_ids ?? []) {
    const trimmed = id.trim();
    if (trimmed) params.append('line_item_ids', trimmed);
  }
  for (const term of filters?.contract_terms ?? []) {
    const trimmed = term.trim();
    if (trimmed) params.append('contract_terms', trimmed);
  }
  for (const opt of filters?.payment_options ?? []) {
    const trimmed = opt.trim();
    if (trimmed) params.append('payment_options', trimmed);
  }
  const qs = params.toString();
  return apiRequest<ArcheraComparison>(qs ? `/insurance/comparison?${qs}` : '/insurance/comparison');
}

/**
 * Fetches the Archera quote for one stored recommendation. One vendor
 * request per call, no caching; the caller may abort it.
 */
export async function getInsuranceRecommendation(
  id: string,
  signal?: AbortSignal,
  timeoutMs?: number,
): Promise<ArcheraRecommendationComparison> {
  return apiRequest<ArcheraRecommendationComparison>(
    `/insurance/recommendations/${encodeURIComponent(id)}`,
    { ...(signal ? { signal } : {}), ...(timeoutMs !== undefined ? { timeoutMs } : {}) },
  );
}

/**
 * Fetches the Archera quote for one selected recommendation of a purchase
 * execution, at the amount persisted on the execution (the sized amount that
 * approval buys). One vendor request per call; the caller may abort it.
 */
export async function getInsuranceExecutionRecommendation(
  executionId: string,
  recId: string,
  signal?: AbortSignal,
  timeoutMs?: number,
): Promise<ArcheraRecommendationComparison> {
  return apiRequest<ArcheraRecommendationComparison>(
    `/insurance/executions/${encodeURIComponent(executionId)}/recommendations/${encodeURIComponent(recId)}`,
    { ...(signal ? { signal } : {}), ...(timeoutMs !== undefined ? { timeoutMs } : {}) },
  );
}

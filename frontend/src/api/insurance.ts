/**
 * Archera comparison API functions (read-only, explicit user action).
 */

import { apiRequest } from './client';
import type { ArcheraComparison, ArcheraRecommendationComparison, InsuranceStatus } from './types';

/** Reports whether the comparison is configured. Makes no vendor call. */
export async function getInsuranceStatus(): Promise<InsuranceStatus> {
  return apiRequest<InsuranceStatus>('/insurance/status');
}

/** Fetches the Archera comparison now. One vendor request per call, no caching. */
export async function getInsuranceComparison(): Promise<ArcheraComparison> {
  return apiRequest<ArcheraComparison>('/insurance/comparison');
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

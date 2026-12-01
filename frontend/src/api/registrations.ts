/**
 * Account Registrations API functions
 */

import { apiRequest } from './client';
import type { Provider } from './types';
import type { CloudAccount, CloudAccountRequest } from './accounts';

export interface AccountRegistration {
  id: string;
  reference_token: string;
  status: 'pending' | 'approved' | 'rejected';
  provider: Provider;
  external_id: string;
  account_name: string;
  contact_email: string;
  description?: string;
  source_provider?: Provider;
  aws_role_arn?: string;
  aws_auth_mode?: string;
  aws_external_id?: string;
  azure_subscription_id?: string;
  azure_tenant_id?: string;
  azure_client_id?: string;
  azure_auth_mode?: string;
  gcp_project_id?: string;
  gcp_client_email?: string;
  gcp_auth_mode?: string;
  gcp_wif_audience?: string;
  has_credentials?: boolean;
  rejection_reason?: string;
  cloud_account_id?: string;
  reviewed_by?: string;
  reviewed_at?: string;
  created_at: string;
  updated_at: string;
}

// The server returns at most this many registrations per request; keep in
// step with maxRegistrationsPageSize in internal/api/handler_registrations_limits.go.
export const REGISTRATIONS_PAGE_SIZE = 50;
// Upper bound on requests per list, so a server that ignores limit/offset
// cannot keep the loop running.
export const REGISTRATIONS_MAX_PAGES = 200;

export async function listRegistrations(status?: string): Promise<AccountRegistration[]> {
  const all: AccountRegistration[] = [];
  let firstId: string | undefined;
  for (let pageNo = 0; pageNo < REGISTRATIONS_MAX_PAGES; pageNo++) {
    const params = new URLSearchParams();
    if (status) params.set('status', status);
    params.set('limit', String(REGISTRATIONS_PAGE_SIZE));
    params.set('offset', String(pageNo * REGISTRATIONS_PAGE_SIZE));
    const page = await apiRequest<AccountRegistration[]>(`/registrations?${params.toString()}`);
    const pageFirstId = page[0]?.id;
    if (pageNo === 0) firstId = pageFirstId;
    else if (pageFirstId !== undefined && pageFirstId === firstId) {
      throw new Error('Registrations list did not advance: the server ignored offset');
    }
    all.push(...page);
    if (page.length < REGISTRATIONS_PAGE_SIZE) return all;
  }
  throw new Error(`Registrations list exceeded ${REGISTRATIONS_MAX_PAGES} pages`);
}

export async function getRegistration(id: string): Promise<AccountRegistration> {
  return apiRequest<AccountRegistration>(`/registrations/${encodeURIComponent(id)}`);
}

export async function approveRegistration(id: string, account: CloudAccountRequest): Promise<CloudAccount> {
  return apiRequest<CloudAccount>(`/registrations/${encodeURIComponent(id)}/approve`, {
    method: 'POST',
    body: JSON.stringify(account),
  });
}

export async function rejectRegistration(id: string, reason?: string): Promise<AccountRegistration> {
  return apiRequest<AccountRegistration>(`/registrations/${encodeURIComponent(id)}/reject`, {
    method: 'POST',
    body: JSON.stringify({ reason: reason || '' }),
  });
}

export async function deleteRegistration(id: string): Promise<void> {
  await apiRequest<void>(`/registrations/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

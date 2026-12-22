import { ApiError, type ApiProblem } from './client';
import type { PreparedForm } from './tally';

export interface ClientRiskSummary {
  company_id: string;
  legal_name: string;
  entity_type: string;
  pan: string;
  gstin_count: number;
  risk_score: number;
  risk_tier: 'high' | 'medium' | 'low';
  high_findings_count: number;
  medium_findings_count: number;
  low_findings_count: number;
  overdue_forms_count: number;
  due_soon_forms_count: number;
  total_exposure_paise: number;
  assigned_trainee: string;
  assigned_manager: string;
  last_tally_sync_at?: string;
}

export interface ReviewQueueItem {
  id: string;
  company_id: string;
  company_name: string;
  financial_year: string;
  item_type: 'prepared_form' | 'reconciliation_finding' | 'tally_push_preview' | 'new_form_alert' | 'label_mapping_confirmation';
  reference_id: string;
  severity: 'high' | 'medium' | 'low';
  title: string;
  status: 'open' | 'client_queried' | 'resolved';
  created_at: string;
  resolved_at?: string;
}

export interface GraphNode {
  id: string;
  form_code: string;
  form_label: string;
  status: string;
  prepared_form_id?: string;
  is_origin: boolean;
  is_impacted: boolean;
}

export interface GraphEdge {
  id: string;
  source: string;
  target: string;
  reason: string;
}

export interface FindingDetail {
  id: string;
  company_id: string;
  company_name: string;
  financial_year: string;
  period_key: string;
  match_pair: string;
  severity: 'high' | 'medium' | 'low';
  status: string;
  left_source_label: string;
  left_value_paise: number;
  right_source_label: string;
  right_value_paise: number;
  difference_paise: number;
  summary_text: string;
  resolution_reason?: string;
  source_vouchers: {
    id: string;
    voucher_number: string;
    voucher_type: string;
    voucher_date: string;
    invoice_number?: string;
    total_amount_paise: number;
    narration?: string;
  }[];
  affected_graph: {
    nodes: GraphNode[];
    edges: GraphEdge[];
  };
  review_item_id?: string;
}

export interface AuditLogRow {
  id: string;
  occurred_at: string;
  actor_role?: { UserRole: string; Valid: boolean } | string;
  entity_type: string;
  action: string;
  reason?: { String: string; Valid: boolean } | string;
}

async function reqJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'include',
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    ...init,
  });
  const body = await res.json();
  if (!res.ok) {
    const p = body as ApiProblem;
    throw new ApiError(res.status, p.detail ?? `HTTP ${res.status}`, p);
  }
  return body as T;
}

export interface ClientQueryItem {
  id: string;
  company_id: string;
  company_name: string;
  review_item_id?: string;
  finding_id?: string;
  question_text: string;
  client_response?: string;
  status: 'open' | 'answered' | 'closed';
  asked_by_name: string;
  asked_at: string;
  answered_at?: string;
}

export interface EditPreviewCell {
  field_key: string;
  label: string;
  old_value_paise: number;
  new_value_paise: number;
}

export interface EditImpactPreview {
  prepared_form_id: string;
  form_code: string;
  self_changes: EditPreviewCell[];
  downstream_impact: {
    prepared_form_id: string;
    form_code: string;
    period_key: string;
    current_status: string;
    will_revert_to_under_review: boolean;
    recalculated_cells: EditPreviewCell[];
  }[];
}

export const reviewApi = {
  getOverview: (fy: string) =>
    reqJSON<{ clients: ClientRiskSummary[]; financial_year: string }>(`/api/v1/review/overview?fy=${encodeURIComponent(fy)}`),
  listQueue: (fy: string, filters?: { companyId?: string; itemType?: string; severity?: string; status?: string }) => {
    const params = new URLSearchParams({ fy });
    if (filters?.companyId) params.set('company_id', filters.companyId);
    if (filters?.itemType) params.set('item_type', filters.itemType);
    if (filters?.severity) params.set('severity', filters.severity);
    if (filters?.status) params.set('status', filters.status);
    return reqJSON<{ items: ReviewQueueItem[]; financial_year: string }>(`/api/v1/review/queue?${params.toString()}`);
  },
  getFindingDetail: (findingId: string) => reqJSON<FindingDetail>(`/api/v1/findings/${findingId}`),
  getFormDetail: (preparedFormId: string) => reqJSON<PreparedForm>(`/api/v1/forms/${preparedFormId}`),
  markFormFiled: (preparedFormId: string, filedDate: string, ackNumber: string) =>
    reqJSON<PreparedForm>(`/api/v1/forms/${preparedFormId}/mark-filed`, {
      method: 'POST',
      body: JSON.stringify({ filed_date: filedDate, acknowledgement_number: ackNumber }),
    }),
  previewEdit: (itemId: string, edited_fields: { field_key: string; value_paise: number }[]) =>
    reqJSON<EditImpactPreview>(`/api/v1/review/items/${itemId}/preview-edit`, {
      method: 'POST',
      body: JSON.stringify({ edited_fields }),
    }),
  executeAction: (
    itemId: string,
    payload: {
      action: 'approve' | 'edit_and_approve' | 'reject' | 'ask_client' | 'accept_difference';
      reason?: string;
      edited_fields?: { field_key: string; value_paise: number }[];
    },
  ) =>
    reqJSON<{
      item_id: string;
      action: string;
      new_item_status: string;
      downstream_reverted_form_ids?: string[];
      tally_push_status?: string;
      updated_risk_score: number;
    }>(`/api/v1/review/items/${itemId}/action`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  listClientQueries: (companyId?: string, status = 'all') => {
    const params = new URLSearchParams({ status });
    if (companyId) params.set('company_id', companyId);
    return reqJSON<{ queries: ClientQueryItem[] }>(`/api/v1/client-queries?${params.toString()}`);
  },
  respondClientQuery: (queryId: string, client_response: string, close = false) =>
    reqJSON<ClientQueryItem>(`/api/v1/client-queries/${queryId}/respond`, {
      method: 'POST',
      body: JSON.stringify({ client_response, close }),
    }),
  listAuditLogs: () => reqJSON<{ items: AuditLogRow[] }>('/api/v1/audit-logs?limit=100'),
};

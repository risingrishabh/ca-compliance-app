import { ApiError, type ApiProblem } from './client';

export interface TallyConnection {
  company_id: string;
  mode: 'direct_lan' | 'cloud_connector' | 'file_export';
  tally_host_url: string;
  tally_company_name: string;
  last_max_alter_id: number;
  last_sync_at?: string;
  connector_token?: string;
}

export interface TallySyncSummary {
  sync_run_id: string;
  ledgers_synced: number;
  vouchers_upserted: number;
  from_alter_id: number;
  to_alter_id: number;
  status: string;
}

export interface PreparedFormField {
  field_key: string;
  section_name: string;
  label: string;
  value_paise: number;
  value_text?: string;
  previous_value_paise?: number;
  is_missing: boolean;
  formula_description: string;
  source_voucher_ids: string[];
}

export interface PreparedForm {
  id: string;
  obligation_id: string;
  form_code: string;
  form_label: string;
  scope_key: string;
  period_key: string;
  revision: number;
  status: 'draft' | 'under_review' | 'approved' | 'filed';
  is_impacted: boolean;
  impact_reason?: string;
  fvu_validation_status?: string;
  fvu_validation_report?: string;
  filed_ack_number?: string;
  fields?: PreparedFormField[];
}

export interface ReconciliationFinding {
  id: string;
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
  affected_form_ids: string[];
}

export interface LiabilityLedgerRow {
  tax_head: string;
  sub_key: string;
  period_key: string;
  opening_shortfall_paise: number;
  current_due_paise: number;
  total_expected_paise: number;
  paid_paise: number;
  closing_outstanding_paise: number;
  interest_paise: number;
}

export interface TallyPushRequest {
  id: string;
  push_type: string;
  caapp_reference_tag: string;
  status: string;
  preview: {
    voucher_type: string;
    voucher_date: string;
    narration: string;
    total_debit_paise: number;
    total_credit_paise: number;
    lines: { ledger_name: string; amount_paise: number; is_debit: boolean }[];
  };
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

export const tallyApi = {
  getConnection: (companyId: string) => reqJSON<TallyConnection>(`/api/v1/companies/${companyId}/tally/connection`),
  saveConnection: (companyId: string, cfg: Partial<TallyConnection>) =>
    reqJSON<TallyConnection>(`/api/v1/companies/${companyId}/tally/connection`, { method: 'PUT', body: JSON.stringify(cfg) }),
  sync: (companyId: string, fy: string, syncType: 'full' | 'incremental') =>
    reqJSON<TallySyncSummary>(`/api/v1/companies/${companyId}/tally/sync`, {
      method: 'POST',
      body: JSON.stringify({ financial_year: fy, sync_type: syncType }),
    }),
  listForms: (companyId: string, fy: string) =>
    reqJSON<{ forms: PreparedForm[] }>(`/api/v1/companies/${companyId}/forms?fy=${encodeURIComponent(fy)}`),
  prepareForm: (companyId: string, obligationId: string) =>
    reqJSON<PreparedForm>(`/api/v1/companies/${companyId}/forms/prepare`, {
      method: 'POST',
      body: JSON.stringify({ obligation_id: obligationId }),
    }),
  runReconciliation: (companyId: string, fy: string) =>
    reqJSON<{ findings_opened: number; findings_closed: number; open_findings: ReconciliationFinding[]; liability_ledger: LiabilityLedgerRow[] }>(
      `/api/v1/companies/${companyId}/reconciliations/run`,
      { method: 'POST', body: JSON.stringify({ financial_year: fy }) },
    ),
  listFindings: (companyId: string, fy: string) =>
    reqJSON<{ findings: ReconciliationFinding[] }>(`/api/v1/companies/${companyId}/findings?fy=${encodeURIComponent(fy)}&include_closed=true`),
  getLiabilityLedger: (companyId: string, fy: string) =>
    reqJSON<{ ledger: LiabilityLedgerRow[] }>(`/api/v1/companies/${companyId}/liability-ledger?fy=${encodeURIComponent(fy)}`),
  listPushes: (companyId: string, fy: string) =>
    reqJSON<{ pushes: TallyPushRequest[] }>(`/api/v1/companies/${companyId}/tally-pushes?fy=${encodeURIComponent(fy)}`),
  approveAndPush: (pushId: string) =>
    reqJSON<TallyPushRequest>(`/api/v1/tally-pushes/${pushId}/approve-and-push`, { method: 'POST' }),
};

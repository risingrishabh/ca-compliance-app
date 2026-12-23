import { ApiError, type ApiProblem } from './client';

export interface CompanyListItem {
  id: string;
  legal_name: string;
  trade_name: string;
  entity_type: string;
  pan: string;
  accounting_software: 'tally' | 'other' | 'none';
  onboarding_date: string;
  gstin_count: number;
  applicable_forms_count: number;
  backlog_count: number;
}

export interface GSTINInput {
  gstin: string;
  state_code: string;
  registration_type: string;
  filing_frequency: 'monthly' | 'qrmp';
  qrmp_due_day: number;
  effective_from: string;
}

export interface DirectorInput {
  full_name: string;
  din: string;
  pan: string;
  designation: string;
  email: string;
  mobile: string;
  is_authorised_signatory: boolean;
  has_dsc: boolean;
  dsc_expiry_date?: string;
}

export interface AuditorInput {
  firm_name: string;
  frn: string;
  partner_name: string;
  membership_number: string;
  appointment_fy: string;
  tenure_years: number;
}

export interface FiledFormHistory {
  form_code: string;
  scope_key?: string;
  period_key: string;
  filed_date: string;
  acknowledgement_number: string;
}

export interface LabourRegInput {
  registration_type: 'pf' | 'esic' | 'pt' | 'lwf';
  state_code: string;
  registration_number: string;
  effective_from?: string;
}

export interface CompanyProfile {
  id?: string;
  legal_name: string;
  trade_name: string;
  entity_type: 'pvt_ltd' | 'public_ltd' | 'opc' | 'llp' | 'partnership' | 'proprietorship';
  cin?: string;
  date_of_incorporation: string;
  pan: string;
  tan?: string;
  registered_address: Record<string, string>;
  registered_state_code: string;
  email: string;
  phone: string;
  udyam_number?: string;
  iec_code?: string;
  dpiit_number?: string;
  accounting_software: 'tally' | 'other' | 'none';
  books_maintained_upto: string;
  onboarding_date: string;
  gstins: GSTINInput[];
  labour_registrations?: LabourRegInput[];
  directors: DirectorInput[];
  auditors?: AuditorInput[];
}

export interface OnboardingAnswers {
  is_subsidiary: boolean;
  has_subsidiaries: boolean;
  is_small_company: boolean;
  is_dpiit_startup: boolean;
  msme_category: string;
  sector: string;
  supply_nature: string;
  sells_on_marketplaces: boolean;
  holds_stock: boolean;
  does_job_work: boolean;
  prev_fy_turnover_paise: number;
  expected_fy_turnover_paise: number;
  paid_up_capital_paise: number;
  net_worth_paise: number;
  net_profit_paise: number;
  total_employees: number;
  employees_earning_upto_21000: number;
  uses_contract_labour: boolean;
  gst_registered: boolean;
  gst_turnover_above_5cr: boolean;
  has_exports: boolean;
  common_costs_across_gstins: boolean;
  has_rcm_services: boolean;
  tax_regime: string;
  above_tax_audit_limit: boolean;
  cash_above_5pct: boolean;
  deducts_tds: boolean;
  tds_payment_types: string[];
  collects_tcs: boolean;
  has_foreign_group_txns: boolean;
  pays_mat: boolean;
  advance_tax_payable: boolean;
  has_sft_txns: boolean;
  foreign_tax_paid: boolean;
  last_agm_date?: string;
  has_loans_or_deposits: boolean;
  has_mse_dues_beyond_45d: boolean;
  meets_csr_thresholds: boolean;
  in_cost_audit_sector: boolean;
  has_foreign_investment: boolean;
  pf_registered: boolean;
  esic_registered: boolean;
  pt_states: string[];
  lwf_states: string[];
  filed_forms?: FiledFormHistory[];
  previous_ca?: string;
  previous_software?: string;
  open_notices?: boolean;
  known_unpaid_dues?: boolean;
}

export interface ApplicableForm {
  form_code: string;
  form_label: string;
  tax_domain: string;
  scope_key: string;
  source: string;
  reason: string;
}

export interface Obligation {
  id: string;
  form_code: string;
  form_label: string;
  tax_domain: string;
  scope_key: string;
  period_key: string;
  statutory_due_date: string;
  effective_due_date: string;
  estimated_due_date: boolean;
  is_backlog: boolean;
  status: string;
  filed_date?: string;
  acknowledgement_number?: string;
}

export interface DocumentRequirement {
  id: string;
  cadence: 'once' | 'monthly' | 'yearly' | 'large_extra';
  document_code: string;
  document_label: string;
  required_for_tally: boolean;
  period_key: string;
  status: 'pending' | 'uploaded' | 'verified' | 'waived';
  uploaded_document_id?: string;
}

export interface EvaluationSummary {
  company_id: string;
  financial_year: string;
  applicable_forms: ApplicableForm[];
  obligations: Obligation[];
  backlog_count: number;
  document_checklist: DocumentRequirement[];
}

export interface ApplicabilityRuleItem {
  id: string;
  rule_code: string;
  form_code: string;
  version: number;
  expr_condition: string;
  supersedes_form?: string;
  reason_template: string;
  is_active: boolean;
  ca_verified_by?: string;
  ca_verified_at?: string;
}

export interface DueDateExtensionItem {
  form_code: string;
  financial_year: string;
  period_key: string;
  state_code?: string;
  extended_due_date: string;
  notification_ref: string;
}

export interface RuleCatalogResponse {
  financial_year: string;
  thresholds: Record<string, number>;
  rules: ApplicabilityRuleItem[];
  extensions: DueDateExtensionItem[];
}

async function reqJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'include',
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    ...init,
  });
  const body = await res.json();
  if (!res.ok) {
    const problem = body as ApiProblem;
    throw new ApiError(res.status, problem.detail ?? `HTTP ${res.status}`, problem);
  }
  return body as T;
}

export const onboardingApi = {
  listCompanies: (fy: string) =>
    reqJSON<{ companies: CompanyListItem[]; financial_year: string }>(`/api/v1/companies?fy=${encodeURIComponent(fy)}`),
  getCompany: (id: string) => reqJSON<CompanyProfile>(`/api/v1/companies/${id}`),
  createCompany: (payload: CompanyProfile) =>
    reqJSON<CompanyProfile>('/api/v1/companies', { method: 'POST', body: JSON.stringify(payload) }),
  updateCompany: (id: string, payload: Partial<CompanyProfile>) =>
    reqJSON<CompanyProfile>(`/api/v1/companies/${id}`, { method: 'PATCH', body: JSON.stringify(payload) }),
  evaluateOnboarding: (companyId: string, financialYear: string, answers: OnboardingAnswers) =>
    reqJSON<EvaluationSummary>(`/api/v1/companies/${companyId}/onboarding-answers`, {
      method: 'PUT',
      body: JSON.stringify({ financial_year: financialYear, answers }),
    }),
  getApplicableForms: (companyId: string, fy: string) =>
    reqJSON<{ applicable_forms: ApplicableForm[] }>(`/api/v1/companies/${companyId}/applicable-forms?fy=${encodeURIComponent(fy)}`),
  getCalendar: (companyId: string, fy: string, backlogOnly = false) =>
    reqJSON<{ obligations: Obligation[] }>(
      `/api/v1/companies/${companyId}/calendar?fy=${encodeURIComponent(fy)}&backlog_only=${backlogOnly}`,
    ),
  getDocuments: (companyId: string, fy: string) =>
    reqJSON<{ documents: DocumentRequirement[] }>(`/api/v1/companies/${companyId}/documents?fy=${encodeURIComponent(fy)}`),
  uploadDocument: async (companyId: string, fy: string, requirementId: string, category: string, file: File) => {
    const form = new FormData();
    form.append('financial_year', fy);
    form.append('requirement_id', requirementId);
    form.append('category', category);
    form.append('file', file);
    const res = await fetch(`/api/v1/companies/${companyId}/documents`, {
      method: 'POST',
      credentials: 'include',
      body: form,
    });
    const body = await res.json();
    if (!res.ok) {
      throw new ApiError(res.status, (body as ApiProblem).detail ?? 'Upload failed');
    }
    return body as { document_id: string; size_bytes: number; sha256_hex: string; status: string };
  },
  recheckThresholds: (companyId: string, fy: string, delta: { current_total_employees?: number; ytd_turnover_paise?: number }) =>
    reqJSON<{ newly_applicable_forms: ApplicableForm[]; alerts_raised: number }>(
      `/api/v1/companies/${companyId}/recheck-thresholds`,
      { method: 'POST', body: JSON.stringify({ financial_year: fy, ...delta }) },
    ),
  getRuleCatalog: (fy: string) =>
    reqJSON<RuleCatalogResponse>(`/api/v1/rules/applicability?fy=${encodeURIComponent(fy)}`),
  verifyRule: (ruleId: string) =>
    reqJSON<ApplicabilityRuleItem>(`/api/v1/rules/applicability/${ruleId}/verify`, { method: 'POST' }),
  upsertThreshold: (payload: { financial_year: string; threshold_key: string; value_int64: number; unit: string; statutory_ref: string }) =>
    reqJSON<{ status: string }>('/api/v1/rules/thresholds', { method: 'PUT', body: JSON.stringify(payload) }),
  createExtension: (payload: { form_code: string; financial_year: string; period_key: string; state_code?: string; extended_due_date: string; notification_ref: string }) =>
    reqJSON<{ obligations_updated: number; notification_ref: string }>('/api/v1/rules/extensions', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
};

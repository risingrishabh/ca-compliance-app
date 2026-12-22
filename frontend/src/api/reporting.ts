import { ApiError, type ApiProblem } from './client';

export interface ReportKPI {
  label: string;
  value: number;
  format_type: 'number' | 'money_paise' | 'percent';
}

export interface ReportColumn {
  key: string;
  label: string;
  type: 'text' | 'number' | 'money_paise' | 'date';
}

export interface ReportChartSpec {
  title: string;
  value_unit: 'count' | 'money_paise' | 'score';
  categories: string[];
  series: {
    name: string;
    type: 'bar' | 'line';
    data: number[];
  }[];
}

export interface BalanceSheetSummary {
  debtors_paise: number;
  creditors_paise: number;
  cash_and_bank_paise: number;
  current_assets_paise: number;
  current_liabilities_paise: number;
  fixed_assets_paise: number;
  equity_and_reserves_paise: number;
  current_ratio: string;
  debtor_days: number;
  creditor_days: number;
}

export interface ReportDataset {
  report_key: string;
  title: string;
  description: string;
  financial_year: string;
  data_as_of: string;
  kpis: ReportKPI[];
  balance_sheet?: BalanceSheetSummary;
  chart: ReportChartSpec;
  columns: ReportColumn[];
  rows: Record<string, unknown>[];
}

export const REPORT_CATALOG = [
  { key: 'compliance_status', label: 'Compliance Status', audience: 'CA & Company' },
  { key: 'due_date_calendar', label: 'Due-Date Calendar & Late Fees', audience: 'CA' },
  { key: 'tax_due_vs_paid', label: 'Tax Due vs Paid', audience: 'CA & Company' },
  { key: 'reconciliation_summary', label: 'Reconciliation Summary', audience: 'CA' },
  { key: 'gst_itc_report', label: 'GST ITC (Books vs GSTR-2B)', audience: 'CA & Company' },
  { key: 'tds_credit_report', label: 'TDS Credit (Books vs Form 168)', audience: 'CA & Company' },
  { key: 'client_risk_trend', label: 'Client Risk Trend', audience: 'CA' },
  { key: 'team_workload', label: 'Team Workload', audience: 'CA' },
  { key: 'monthly_mis', label: 'Monthly MIS (P&L & EBITDA)', audience: 'Company' },
  { key: 'filing_history', label: 'Filing History', audience: 'CA & Company' },
] as const;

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

export const reportingApi = {
  getReport: (reportKey: string, fy: string, companyId?: string, formType?: string) => {
    const params = new URLSearchParams({ fy });
    if (companyId) params.set('company_id', companyId);
    if (formType) params.set('form_type', formType);
    return reqJSON<ReportDataset>(`/api/v1/reports/${reportKey}?${params.toString()}`);
  },
  refreshViews: () => reqJSON<{ status: string }>('/api/v1/reports/refresh', { method: 'POST' }),
  exportURL: (reportKey: string, format: 'xlsx' | 'pdf', fy: string, companyId?: string, formType?: string) => {
    const params = new URLSearchParams({ format, fy });
    if (companyId) params.set('company_id', companyId);
    if (formType) params.set('form_type', formType);
    return `/api/v1/reports/${reportKey}/export?${params.toString()}`;
  },
};

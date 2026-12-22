import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { BarChart3, Download, FileSpreadsheet, FileText, RefreshCw } from 'lucide-react';
import { onboardingApi } from '@/api/onboarding';
import { REPORT_CATALOG, reportingApi } from '@/api/reporting';
import { useAuth } from '@/features/auth/AuthContext';
import { formatINR } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { EChartBox } from './EChartBox';

export function ReportsPage() {
  const { financialYear } = useAuth();
  const queryClient = useQueryClient();

  const [reportKey, setReportKey] = useState<string>('compliance_status');
  const [companyId, setCompanyId] = useState<string>('');
  const [formType, setFormType] = useState<string>('');
  const [refreshing, setRefreshing] = useState(false);

  const companiesQ = useQuery({
    queryKey: ['companies', financialYear],
    queryFn: () => onboardingApi.listCompanies(financialYear),
  });

  const reportQ = useQuery({
    queryKey: ['report', reportKey, financialYear, companyId, formType],
    queryFn: () => reportingApi.getReport(reportKey, financialYear, companyId || undefined, formType || undefined),
  });

  const handleRefreshViews = async () => {
    setRefreshing(true);
    try {
      await reportingApi.refreshViews();
      await queryClient.invalidateQueries({ queryKey: ['report'] });
    } finally {
      setRefreshing(false);
    }
  };

  const ds = reportQ.data;
  const companies = companiesQ.data?.companies ?? [];

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900">Reporting Dashboards</h1>
          <p className="text-sm text-slate-500 mt-1">
            Spec 4 — Interactive Apache ECharts dashboards &amp; Excel/PDF exports powered exclusively by Spec 1–3 views.
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => void handleRefreshViews()} disabled={refreshing}>
            <RefreshCw className={`h-3.5 w-3.5 ${refreshing ? 'animate-spin' : ''}`} />
            Refresh Views
          </Button>
          <a href={reportingApi.exportURL(reportKey, 'xlsx', financialYear, companyId || undefined, formType || undefined)}>
            <Button variant="outline" size="sm">
              <FileSpreadsheet className="h-3.5 w-3.5 text-emerald-700" />
              Export Excel (.xlsx)
            </Button>
          </a>
          <a href={reportingApi.exportURL(reportKey, 'pdf', financialYear, companyId || undefined, formType || undefined)}>
            <Button size="sm">
              <FileText className="h-3.5 w-3.5" />
              Export PDF (.pdf)
            </Button>
          </a>
        </div>
      </div>

      {/* Report picker + Filter bar */}
      <div className="flex flex-wrap items-center gap-2">
        {REPORT_CATALOG.map((r) => (
          <Button
            key={r.key}
            size="sm"
            variant={reportKey === r.key ? 'default' : 'outline'}
            onClick={() => setReportKey(r.key)}
          >
            {r.label}
          </Button>
        ))}
      </div>

      <div className="flex flex-wrap items-center gap-3 rounded-lg border border-slate-200 bg-white px-4 py-3 text-sm">
        <span className="text-xs font-semibold uppercase text-slate-500">Filters:</span>
        <select
          value={companyId}
          onChange={(e) => setCompanyId(e.target.value)}
          className="h-8 rounded-md border border-slate-300 bg-white px-2.5 text-xs"
        >
          <option value="">All Accessible Clients</option>
          {companies.map((c) => (
            <option key={c.id} value={c.id}>
              {c.legal_name} ({c.pan})
            </option>
          ))}
        </select>

        <select
          value={formType}
          onChange={(e) => setFormType(e.target.value)}
          className="h-8 rounded-md border border-slate-300 bg-white px-2.5 text-xs"
        >
          <option value="">All Tax Domains</option>
          <option value="GST">GST</option>
          <option value="TDS">TDS</option>
          <option value="Income Tax">Income Tax</option>
          <option value="MCA">MCA</option>
          <option value="Labour">Labour</option>
        </select>

        {ds && (
          <span className="ml-auto text-xs text-slate-400">
            Data as of {ds.data_as_of.slice(0, 19).replace('T', ' ')} UTC
          </span>
        )}
      </div>

      {reportQ.isLoading && <p className="text-sm text-slate-500">Loading report dataset...</p>}

      {ds && (
        <>
          {/* KPI Cards */}
          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-4">
            {ds.kpis.map((k) => (
              <Card key={k.label}>
                <CardHeader className="pb-2">
                  <CardDescription>{k.label}</CardDescription>
                  <CardTitle className="text-2xl tabular-nums text-slate-900">
                    {k.format_type === 'money_paise' ? formatINR(k.value) : k.value.toLocaleString('en-IN')}
                  </CardTitle>
                </CardHeader>
              </Card>
            ))}
          </div>

          {/* Interactive Apache ECharts Card */}
          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <BarChart3 className="h-4 w-4 text-indigo-600" />
                {ds.chart.title}
              </CardTitle>
              <CardDescription>{ds.description}</CardDescription>
            </CardHeader>
            <CardContent>
              {ds.chart.categories.length > 0 ? (
                <EChartBox chart={ds.chart} />
              ) : (
                <p className="text-sm text-slate-500 py-8 text-center">No chart series data for current filters.</p>
              )}
            </CardContent>
          </Card>

          {/* Tabular Drilldown */}
          <Card>
            <CardHeader className="flex flex-row items-center justify-between">
              <div>
                <CardTitle>Detailed Records ({ds.rows.length})</CardTitle>
                <CardDescription>Exact figures matching Excel and PDF exports.</CardDescription>
              </div>
              <Badge variant="outline" className="gap-1">
                <Download className="h-3 w-3" /> FY {ds.financial_year}
              </Badge>
            </CardHeader>
            <CardContent>
              {ds.rows.length === 0 ? (
                <p className="text-sm text-slate-500 py-6 text-center">No rows match the selected filters.</p>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-sm text-left tabular-nums">
                    <thead>
                      <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                        {ds.columns.map((c) => (
                          <th key={c.key} className={`py-2 px-3 ${c.type === 'money_paise' || c.type === 'number' ? 'text-right' : ''}`}>
                            {c.label}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100">
                      {ds.rows.map((row, idx) => (
                        <tr key={idx} className="hover:bg-slate-50">
                          {ds.columns.map((c) => {
                            const v = row[c.key];
                            const formatted =
                              c.type === 'money_paise'
                                ? formatINR(Number(v ?? 0))
                                : v === null || v === undefined || v === ''
                                  ? '—'
                                  : String(v);
                            return (
                              <td
                                key={c.key}
                                className={`py-2.5 px-3 ${c.type === 'money_paise' || c.type === 'number' ? 'text-right font-medium' : ''}`}
                              >
                                {formatted}
                              </td>
                            );
                          })}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}

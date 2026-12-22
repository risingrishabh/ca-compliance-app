import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
  type ColumnDef,
  type SortingState,
} from '@tanstack/react-table';
import { ArrowUpDown, BarChart3, Download, FileSpreadsheet, FileText, RefreshCw } from 'lucide-react';
import { onboardingApi } from '@/api/onboarding';
import { REPORT_CATALOG, reportingApi, type ReportColumn } from '@/api/reporting';
import { useAuth } from '@/features/auth/AuthContext';
import { formatINR } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { EChartBox } from './EChartBox';

function ReportDataTable({
  columns,
  rows,
}: {
  columns: ReportColumn[];
  rows: Record<string, unknown>[];
}) {
  const [sorting, setSorting] = useState<SortingState>([]);
  const [globalFilter, setGlobalFilter] = useState('');

  const columnDefs = useMemo<ColumnDef<Record<string, unknown>>[]>(
    () =>
      columns.map((c) => ({
        id: c.key,
        accessorFn: (row) => row[c.key] ?? '',
        header: () => c.label,
        meta: { type: c.type },
        cell: (info) => {
          const v = info.getValue();
          if (c.type === 'money_paise') return formatINR(Number(v ?? 0));
          if (v === null || v === undefined || v === '') return '—';
          return String(v);
        },
      })),
    [columns],
  );

  const table = useReactTable({
    data: rows,
    columns: columnDefs,
    state: { sorting, globalFilter },
    onSortingChange: setSorting,
    onGlobalFilterChange: setGlobalFilter,
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    initialState: { pagination: { pageSize: 20 } },
  });

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Input
          className="max-w-xs h-8 text-xs"
          placeholder="Search rows..."
          value={globalFilter}
          onChange={(e) => setGlobalFilter(e.target.value)}
        />
        <div className="flex items-center gap-2 text-xs text-slate-600">
          <span>
            Page {table.getState().pagination.pageIndex + 1} of {Math.max(1, table.getPageCount())} ({table.getFilteredRowModel().rows.length} rows)
          </span>
          <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => table.previousPage()} disabled={!table.getCanPreviousPage()}>
            Prev
          </Button>
          <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => table.nextPage()} disabled={!table.getCanNextPage()}>
            Next
          </Button>
        </div>
      </div>

      <div className="overflow-x-auto">
        <table className="w-full text-sm text-left tabular-nums">
          <thead>
            {table.getHeaderGroups().map((hg) => (
              <tr key={hg.id} className="border-b border-slate-200 text-xs uppercase text-slate-500">
                {hg.headers.map((header) => {
                  const colType = (header.column.columnDef.meta as { type?: string } | undefined)?.type;
                  const numeric = colType === 'money_paise' || colType === 'number';
                  return (
                    <th
                      key={header.id}
                      onClick={header.column.getToggleSortingHandler()}
                      className={`py-2 px-3 cursor-pointer select-none hover:text-slate-900 ${numeric ? 'text-right' : ''}`}
                    >
                      <span className="inline-flex items-center gap-1">
                        {flexRender(header.column.columnDef.header, header.getContext())}
                        <ArrowUpDown className="h-3 w-3 opacity-50" />
                      </span>
                    </th>
                  );
                })}
              </tr>
            ))}
          </thead>
          <tbody className="divide-y divide-slate-100">
            {table.getRowModel().rows.map((row) => (
              <tr key={row.id} className="hover:bg-slate-50">
                {row.getVisibleCells().map((cell) => {
                  const colType = (cell.column.columnDef.meta as { type?: string } | undefined)?.type;
                  const numeric = colType === 'money_paise' || colType === 'number';
                  return (
                    <td key={cell.id} className={`py-2.5 px-3 ${numeric ? 'text-right font-medium' : ''}`}>
                      {flexRender(cell.column.columnDef.cell, cell.getContext())}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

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
            Spec 4 — Interactive Apache ECharts dashboards, Balance Sheet ratios, &amp; Excel/PDF exports powered exclusively by Spec 1–3 views.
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

          {/* Balance Sheet & Working Capital Ratios (Monthly MIS) */}
          {ds.balance_sheet && (
            <Card>
              <CardHeader className="pb-3">
                <CardTitle className="text-base">Balance Sheet Summary &amp; Financial Ratios (from Tally Snapshots)</CardTitle>
                <CardDescription>Computed deterministically from Tally Trial Balance / Balance Sheet closing balances.</CardDescription>
              </CardHeader>
              <CardContent>
                <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-3 text-sm tabular-nums">
                  <div className="rounded-lg border border-slate-200 p-3">
                    <div className="text-xs text-slate-500">Current Ratio</div>
                    <div className="text-lg font-bold text-indigo-700 mt-0.5">{ds.balance_sheet.current_ratio}</div>
                  </div>
                  <div className="rounded-lg border border-slate-200 p-3">
                    <div className="text-xs text-slate-500">Debtor Days</div>
                    <div className="text-lg font-bold text-slate-900 mt-0.5">{ds.balance_sheet.debtor_days}d</div>
                  </div>
                  <div className="rounded-lg border border-slate-200 p-3">
                    <div className="text-xs text-slate-500">Creditor Days</div>
                    <div className="text-lg font-bold text-slate-900 mt-0.5">{ds.balance_sheet.creditor_days}d</div>
                  </div>
                  <div className="rounded-lg border border-slate-200 p-3">
                    <div className="text-xs text-slate-500">Trade Debtors</div>
                    <div className="text-sm font-semibold text-slate-900 mt-1">{formatINR(ds.balance_sheet.debtors_paise)}</div>
                  </div>
                  <div className="rounded-lg border border-slate-200 p-3">
                    <div className="text-xs text-slate-500">Trade Creditors</div>
                    <div className="text-sm font-semibold text-slate-900 mt-1">{formatINR(ds.balance_sheet.creditors_paise)}</div>
                  </div>
                  <div className="rounded-lg border border-slate-200 p-3">
                    <div className="text-xs text-slate-500">Cash &amp; Bank</div>
                    <div className="text-sm font-semibold text-emerald-700 mt-1">{formatINR(ds.balance_sheet.cash_and_bank_paise)}</div>
                  </div>
                </div>
              </CardContent>
            </Card>
          )}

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

          {/* Interactive TanStack Table Drilldown */}
          <Card>
            <CardHeader className="flex flex-row items-center justify-between">
              <div>
                <CardTitle>Detailed Records ({ds.rows.length})</CardTitle>
                <CardDescription>Click any column header to sort; exact figures match Excel and PDF exports.</CardDescription>
              </div>
              <Badge variant="outline" className="gap-1">
                <Download className="h-3 w-3" /> FY {ds.financial_year}
              </Badge>
            </CardHeader>
            <CardContent>
              {ds.rows.length === 0 ? (
                <p className="text-sm text-slate-500 py-6 text-center">No rows match the selected filters.</p>
              ) : (
                <ReportDataTable key={`${ds.report_key}-${ds.financial_year}`} columns={ds.columns} rows={ds.rows} />
              )}
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}

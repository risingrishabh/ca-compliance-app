import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Calendar, CheckCircle2, FileText, RefreshCw, Upload } from 'lucide-react';
import { onboardingApi } from '@/api/onboarding';
import { useAuth } from '@/features/auth/AuthContext';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';

export function CompanyDetailPage() {
  const { companyId = '' } = useParams();
  const { financialYear } = useAuth();
  const queryClient = useQueryClient();

  const [tab, setTab] = useState<'forms' | 'calendar' | 'documents'>('calendar');
  const [backlogOnly, setBacklogOnly] = useState(false);
  const [recheckMsg, setRecheckMsg] = useState<string | null>(null);

  const companyQ = useQuery({
    queryKey: ['company', companyId],
    queryFn: () => onboardingApi.getCompany(companyId),
    enabled: Boolean(companyId),
  });
  const formsQ = useQuery({
    queryKey: ['applicable-forms', companyId, financialYear],
    queryFn: () => onboardingApi.getApplicableForms(companyId, financialYear),
    enabled: Boolean(companyId),
  });
  const calendarQ = useQuery({
    queryKey: ['calendar', companyId, financialYear, backlogOnly],
    queryFn: () => onboardingApi.getCalendar(companyId, financialYear, backlogOnly),
    enabled: Boolean(companyId),
  });
  const docsQ = useQuery({
    queryKey: ['documents', companyId, financialYear],
    queryFn: () => onboardingApi.getDocuments(companyId, financialYear),
    enabled: Boolean(companyId),
  });

  const handleUpload = async (requirementId: string, docCode: string, file: File | undefined) => {
    if (!file) return;
    await onboardingApi.uploadDocument(companyId, financialYear, requirementId, docCode, file);
    await queryClient.invalidateQueries({ queryKey: ['documents', companyId, financialYear] });
  };

  const handleSimulateRecheck = async () => {
    const res = await onboardingApi.recheckThresholds(companyId, financialYear, { current_total_employees: 25 });
    setRecheckMsg(
      res.alerts_raised > 0
        ? `Threshold crossed! Added ${res.alerts_raised} newly applicable form(s) and alerted CA review queue.`
        : 'Re-check complete: no new thresholds crossed.',
    );
    await queryClient.invalidateQueries({ queryKey: ['applicable-forms', companyId, financialYear] });
    await queryClient.invalidateQueries({ queryKey: ['calendar', companyId, financialYear] });
  };

  const company = companyQ.data;
  const applicableForms = formsQ.data?.applicable_forms ?? [];
  const obligations = calendarQ.data?.obligations ?? [];
  const documents = docsQ.data?.documents ?? [];
  const backlogCount = obligations.filter((o) => o.is_backlog).length;

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <Link to="/companies" className="text-xs text-indigo-700 hover:underline">
            ← Back to Companies
          </Link>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900 mt-1">
            {company?.legal_name ?? 'Loading Company...'}
          </h1>
          {company && (
            <p className="text-sm text-slate-500 mt-0.5">
              PAN <span className="font-mono">{company.pan}</span> • {company.entity_type.replace('_', ' ').toUpperCase()} •
              Books: <strong className="uppercase">{company.accounting_software}</strong> • Onboarded {company.onboarding_date}
            </p>
          )}
        </div>
        <Button variant="outline" size="sm" onClick={() => void handleSimulateRecheck()}>
          <RefreshCw className="h-3.5 w-3.5" />
          Run Monthly Threshold Re-Check
        </Button>
      </div>

      {recheckMsg && (
        <div className="rounded-md border border-indigo-200 bg-indigo-50 px-4 py-2.5 text-sm text-indigo-900">
          {recheckMsg}
        </div>
      )}

      {/* Tabs */}
      <div className="flex items-center gap-2 border-b border-slate-200 pb-2">
        <Button variant={tab === 'calendar' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('calendar')}>
          <Calendar className="h-4 w-4" />
          Compliance Calendar ({obligations.length})
        </Button>
        <Button variant={tab === 'forms' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('forms')}>
          <CheckCircle2 className="h-4 w-4" />
          Applicable Forms ({applicableForms.length})
        </Button>
        <Button variant={tab === 'documents' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('documents')}>
          <FileText className="h-4 w-4" />
          Required Documents ({documents.length})
        </Button>
      </div>

      {tab === 'calendar' && (
        <Card>
          <CardHeader className="flex flex-row items-center justify-between">
            <div>
              <CardTitle>FY {financialYear} Compliance Schedule</CardTitle>
              <CardDescription>
                Statutory deadlines, government extensions, and mid-year onboarding backlog ({backlogCount} backlog items shown).
              </CardDescription>
            </div>
            <label className="flex items-center gap-2 text-xs font-medium text-slate-700">
              <input type="checkbox" checked={backlogOnly} onChange={(e) => setBacklogOnly(e.target.checked)} />
              Backlog Only
            </label>
          </CardHeader>
          <CardContent>
            <div className="overflow-x-auto">
              <table className="w-full text-sm text-left">
                <thead>
                  <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                    <th className="py-2 pr-3">Form</th>
                    <th className="py-2 px-3">Domain</th>
                    <th className="py-2 px-3">Scope</th>
                    <th className="py-2 px-3">Period</th>
                    <th className="py-2 px-3">Effective Due</th>
                    <th className="py-2 pl-3">Status</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100">
                  {obligations.map((ob) => (
                    <tr key={ob.id} className="hover:bg-slate-50">
                      <td className="py-2.5 pr-3 font-medium text-slate-900">{ob.form_label}</td>
                      <td className="py-2.5 px-3 text-xs text-slate-600">{ob.tax_domain}</td>
                      <td className="py-2.5 px-3 font-mono text-xs text-slate-600">{ob.scope_key}</td>
                      <td className="py-2.5 px-3 text-xs">{ob.period_key}</td>
                      <td className="py-2.5 px-3 tabular-nums text-xs">
                        {ob.effective_due_date.slice(0, 10)}
                        {ob.estimated_due_date && <span className="ml-1 text-slate-400">(est.)</span>}
                      </td>
                      <td className="py-2.5 pl-3">
                        {ob.is_backlog ? (
                          <Badge variant="high" className="gap-1">
                            <AlertTriangle className="h-3 w-3" />
                            Backlog / Overdue
                          </Badge>
                        ) : ob.status === 'filed' ? (
                          <Badge variant="low">Filed ({ob.acknowledgement_number || 'Ack'})</Badge>
                        ) : (
                          <Badge variant="secondary" className="capitalize">
                            {ob.status}
                          </Badge>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </CardContent>
        </Card>
      )}

      {tab === 'forms' && (
        <Card>
          <CardHeader>
            <CardTitle>Applicable Statutory Forms (FY {financialYear})</CardTitle>
            <CardDescription>Computed deterministically from data-driven PostgreSQL rules via expr.</CardDescription>
          </CardHeader>
          <CardContent className="grid grid-cols-1 md:grid-cols-2 gap-3">
            {applicableForms.map((f) => (
              <div key={`${f.form_code}-${f.scope_key}`} className="rounded-lg border border-slate-200 p-3 space-y-1">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold text-slate-900">{f.form_label}</span>
                  <div className="flex items-center gap-1.5">
                    <Badge variant="outline">{f.tax_domain}</Badge>
                    {f.source === 'monthly_recheck' && <Badge variant="high">New Alert</Badge>}
                  </div>
                </div>
                <div className="text-xs font-mono text-slate-500">Scope: {f.scope_key}</div>
                <p className="text-xs text-slate-600">{f.reason}</p>
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      {tab === 'documents' && (
        <Card>
          <CardHeader>
            <CardTitle>Tailored Required Documents Checklist</CardTitle>
            <CardDescription>
              {company?.accounting_software === 'tally'
                ? 'TallyPrime company: monthly bank/sales/purchase/payroll uploads are skipped automatically; only KYC, portal downloads, and annual records are requested.'
                : 'Non-Tally company: includes full monthly bank statements, invoices, payroll register, and portal downloads.'}
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-2">
            {documents.map((d) => (
              <div key={d.id} className="flex items-center justify-between gap-4 rounded-lg border border-slate-200 px-4 py-2.5 text-sm">
                <div>
                  <div className="font-medium text-slate-900">{d.document_label}</div>
                  <div className="text-xs text-slate-500 uppercase">
                    {d.cadence.replace('_', ' ')} • {d.period_key}
                  </div>
                </div>
                <div className="flex items-center gap-3">
                  <Badge variant={d.status === 'uploaded' || d.status === 'verified' ? 'low' : 'secondary'} className="capitalize">
                    {d.status}
                  </Badge>
                  <label className="inline-flex items-center gap-1.5 rounded-md border border-slate-300 bg-white px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 cursor-pointer">
                    <Upload className="h-3.5 w-3.5" />
                    Upload
                    <input
                      type="file"
                      className="hidden"
                      onChange={(e) => void handleUpload(d.id, d.document_code, e.target.files?.[0])}
                    />
                  </label>
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}

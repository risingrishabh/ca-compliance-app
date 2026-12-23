import { useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Calendar, CheckCircle2, FileText, Pencil, RefreshCw, Upload, X } from 'lucide-react';
import { onboardingApi, type CompanyProfile } from '@/api/onboarding';
import { useAuth } from '@/features/auth/AuthContext';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

export function CompanyDetailPage() {
  const { companyId = '' } = useParams();
  const { financialYear } = useAuth();
  const queryClient = useQueryClient();

  const [tab, setTab] = useState<'forms' | 'calendar' | 'documents'>('calendar');
  const [backlogOnly, setBacklogOnly] = useState(false);
  const [recheckMsg, setRecheckMsg] = useState<string | null>(null);
  const [editingProfile, setEditingProfile] = useState(false);
  const [savingProfile, setSavingProfile] = useState(false);
  const [profileErr, setProfileErr] = useState<string | null>(null);
  const [editDraft, setEditDraft] = useState<{
    legal_name: string;
    trade_name: string;
    cin: string;
    tan: string;
    email: string;
    phone: string;
    udyam_number: string;
    iec_code: string;
    dpiit_number: string;
    accounting_software: CompanyProfile['accounting_software'];
    books_maintained_upto: string;
  }>({
    legal_name: '',
    trade_name: '',
    cin: '',
    tan: '',
    email: '',
    phone: '',
    udyam_number: '',
    iec_code: '',
    dpiit_number: '',
    accounting_software: 'tally',
    books_maintained_upto: '',
  });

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

  const openEditProfile = () => {
    if (!company) return;
    setProfileErr(null);
    setEditDraft({
      legal_name: company.legal_name ?? '',
      trade_name: company.trade_name ?? '',
      cin: company.cin ?? '',
      tan: company.tan ?? '',
      email: company.email ?? '',
      phone: company.phone ?? '',
      udyam_number: company.udyam_number ?? '',
      iec_code: company.iec_code ?? '',
      dpiit_number: company.dpiit_number ?? '',
      accounting_software: company.accounting_software ?? 'tally',
      books_maintained_upto: (company.books_maintained_upto ?? '').slice(0, 10),
    });
    setEditingProfile(true);
  };

  const handleSaveProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!companyId) return;
    setSavingProfile(true);
    setProfileErr(null);
    try {
      await onboardingApi.updateCompany(companyId, {
        legal_name: editDraft.legal_name.trim(),
        trade_name: editDraft.trade_name.trim(),
        cin: editDraft.cin.trim(),
        tan: editDraft.tan.trim(),
        email: editDraft.email.trim(),
        phone: editDraft.phone.trim(),
        udyam_number: editDraft.udyam_number.trim(),
        iec_code: editDraft.iec_code.trim(),
        dpiit_number: editDraft.dpiit_number.trim(),
        accounting_software: editDraft.accounting_software,
        books_maintained_upto: editDraft.books_maintained_upto,
      });
      setEditingProfile(false);
      setRecheckMsg('Company profile updated and recorded in audit log.');
      await queryClient.invalidateQueries({ queryKey: ['company', companyId] });
      await queryClient.invalidateQueries({ queryKey: ['companies'] });
    } catch (err) {
      setProfileErr(err instanceof Error ? err.message : 'Failed to update company profile');
    } finally {
      setSavingProfile(false);
    }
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
              PAN <span className="font-mono">{company.pan}</span>
              {company.tan ? (
                <>
                  {' '}
                  • TAN <span className="font-mono">{company.tan}</span>
                </>
              ) : null}{' '}
              • {company.entity_type.replace('_', ' ').toUpperCase()} • Books:{' '}
              <strong className="uppercase">{company.accounting_software}</strong> • Onboarded {company.onboarding_date}
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button
            variant={editingProfile ? 'secondary' : 'outline'}
            size="sm"
            disabled={!company}
            onClick={() => (editingProfile ? setEditingProfile(false) : openEditProfile())}
          >
            {editingProfile ? <X className="h-3.5 w-3.5" /> : <Pencil className="h-3.5 w-3.5" />}
            {editingProfile ? 'Close Edit' : 'Edit Company Profile'}
          </Button>
          <Button variant="outline" size="sm" onClick={() => void handleSimulateRecheck()}>
            <RefreshCw className="h-3.5 w-3.5" />
            Run Monthly Threshold Re-Check
          </Button>
        </div>
      </div>

      {recheckMsg && (
        <div className="rounded-md border border-indigo-200 bg-indigo-50 px-4 py-2.5 text-sm text-indigo-900">
          {recheckMsg}
        </div>
      )}

      {editingProfile && company && (
        <Card className="border-indigo-200">
          <CardHeader>
            <CardTitle className="text-base">Edit Company Profile</CardTitle>
            <CardDescription>
              Updates are audited immediately via <code>PATCH /api/v1/companies/{companyId.slice(0, 8)}…</code>.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {profileErr && (
              <div className="mb-3 rounded-md border border-red-200 bg-red-50 px-3 py-2 text-xs text-red-800">
                {profileErr}
              </div>
            )}
            <form onSubmit={(e) => void handleSaveProfile(e)} className="grid grid-cols-1 md:grid-cols-2 gap-3 text-sm">
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">Legal Name</span>
                <Input
                  value={editDraft.legal_name}
                  onChange={(e) => setEditDraft((d) => ({ ...d, legal_name: e.target.value }))}
                  required
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">Trade Name</span>
                <Input
                  value={editDraft.trade_name}
                  onChange={(e) => setEditDraft((d) => ({ ...d, trade_name: e.target.value }))}
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">TAN (10-char)</span>
                <Input
                  value={editDraft.tan}
                  onChange={(e) => setEditDraft((d) => ({ ...d, tan: e.target.value.toUpperCase() }))}
                  placeholder="MUMA12345B"
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">CIN / LLPIN</span>
                <Input
                  value={editDraft.cin}
                  onChange={(e) => setEditDraft((d) => ({ ...d, cin: e.target.value.toUpperCase() }))}
                  placeholder="U72900MH2020PTC123456"
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">Contact Email</span>
                <Input
                  type="email"
                  value={editDraft.email}
                  onChange={(e) => setEditDraft((d) => ({ ...d, email: e.target.value }))}
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">Phone</span>
                <Input
                  value={editDraft.phone}
                  onChange={(e) => setEditDraft((d) => ({ ...d, phone: e.target.value }))}
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">Udyam Registration No</span>
                <Input
                  value={editDraft.udyam_number}
                  onChange={(e) => setEditDraft((d) => ({ ...d, udyam_number: e.target.value.toUpperCase() }))}
                  placeholder="UDYAM-MH-01-0001234"
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">IEC Code</span>
                <Input
                  value={editDraft.iec_code}
                  onChange={(e) => setEditDraft((d) => ({ ...d, iec_code: e.target.value.toUpperCase() }))}
                  placeholder="AAACN1234A"
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">DPIIT Recognition No</span>
                <Input
                  value={editDraft.dpiit_number}
                  onChange={(e) => setEditDraft((d) => ({ ...d, dpiit_number: e.target.value.toUpperCase() }))}
                  placeholder="DIPP12345"
                />
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">Accounting Software</span>
                <select
                  className="flex h-9 w-full rounded-md border border-slate-300 bg-white px-3 py-1 text-sm text-slate-900 shadow-xs focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-indigo-500"
                  value={editDraft.accounting_software}
                  onChange={(e) =>
                    setEditDraft((d) => ({
                      ...d,
                      accounting_software: e.target.value as CompanyProfile['accounting_software'],
                    }))
                  }
                >
                  <option value="tally">TallyPrime</option>
                  <option value="other">Other Accounting Software</option>
                  <option value="none">None / Spreadsheets</option>
                </select>
              </label>
              <label className="space-y-1">
                <span className="text-xs font-medium text-slate-700">Books Maintained Up To</span>
                <Input
                  type="date"
                  value={editDraft.books_maintained_upto}
                  onChange={(e) => setEditDraft((d) => ({ ...d, books_maintained_upto: e.target.value }))}
                />
              </label>
              <div className="md:col-span-2 flex justify-end gap-2 pt-2">
                <Button type="button" variant="ghost" size="sm" onClick={() => setEditingProfile(false)}>
                  Cancel
                </Button>
                <Button type="submit" size="sm" disabled={savingProfile}>
                  {savingProfile ? 'Saving...' : 'Save Profile Changes'}
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>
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

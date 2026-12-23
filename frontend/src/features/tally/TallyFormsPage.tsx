import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, DatabaseZap, Download, FileCode2, GitCompare, Layers, Play, RefreshCw, Send, Upload } from 'lucide-react';
import { onboardingApi } from '@/api/onboarding';
import { tallyApi } from '@/api/tally';
import { useAuth } from '@/features/auth/AuthContext';
import { formatINR } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

const PREPARABLE_FORM_CODES = new Set([
  'GSTR_1',
  'GSTR_3B',
  'PMT_06',
  'TDS_RES_Q',
  'TDS_SAL_Q',
  'TDS_NRI_Q',
  'TCS_Q',
  'EPF_ECR',
  'ESIC_CONTRIB',
  'ESIC_RETURN',
]);

export function TallyFormsPage() {
  const { session, financialYear } = useAuth();
  const queryClient = useQueryClient();

  const [selectedCompanyId, setSelectedCompanyId] = useState<string>('');
  const [tab, setTab] = useState<'sync' | 'forms' | 'reconcile' | 'pushes' | 'mappings'>('reconcile');
  const [connMode, setConnMode] = useState<'direct_lan' | 'cloud_connector' | 'file_export'>('direct_lan');
  const [tallyUrl, setTallyUrl] = useState('http://127.0.0.1:9000');
  const [tallyCompanyName, setTallyCompanyName] = useState('');
  const [issuedConnectorToken, setIssuedConnectorToken] = useState<string | null>(null);

  const [extSourceType, setExtSourceType] = useState('gstr2b');
  const [extPeriodKey, setExtPeriodKey] = useState('2026-04');
  const [selectedObligationId, setSelectedObligationId] = useState('');
  const [mappingFormCode, setMappingFormCode] = useState('GSTR_1');
  const [mappingNotes, setMappingNotes] = useState('');
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const companiesQ = useQuery({
    queryKey: ['companies', financialYear],
    queryFn: () => onboardingApi.listCompanies(financialYear),
  });
  const companies = companiesQ.data?.companies ?? [];
  const activeCompanyId = selectedCompanyId || companies[0]?.id || '';

  const calendarQ = useQuery({
    queryKey: ['calendar', activeCompanyId, financialYear],
    queryFn: () => onboardingApi.getCalendar(activeCompanyId, financialYear, false),
    enabled: Boolean(activeCompanyId),
  });
  const formsQ = useQuery({
    queryKey: ['tally-forms', activeCompanyId, financialYear],
    queryFn: () => tallyApi.listForms(activeCompanyId, financialYear),
    enabled: Boolean(activeCompanyId),
  });
  const findingsQ = useQuery({
    queryKey: ['findings', activeCompanyId, financialYear],
    queryFn: () => tallyApi.listFindings(activeCompanyId, financialYear),
    enabled: Boolean(activeCompanyId),
  });
  const ledgerQ = useQuery({
    queryKey: ['liability-ledger', activeCompanyId, financialYear],
    queryFn: () => tallyApi.getLiabilityLedger(activeCompanyId, financialYear),
    enabled: Boolean(activeCompanyId),
  });
  const pushesQ = useQuery({
    queryKey: ['tally-pushes', activeCompanyId, financialYear],
    queryFn: () => tallyApi.listPushes(activeCompanyId, financialYear),
    enabled: Boolean(activeCompanyId),
  });
  const mappingsQ = useQuery({
    queryKey: ['form-mappings'],
    queryFn: () => tallyApi.listMappings(),
  });

  const runAction = async (fn: () => Promise<string>) => {
    setErrorMsg(null);
    setStatusMsg(null);
    try {
      const msg = await fn();
      setStatusMsg(msg);
      await queryClient.invalidateQueries({ queryKey: ['tally-forms'] });
      await queryClient.invalidateQueries({ queryKey: ['findings'] });
      await queryClient.invalidateQueries({ queryKey: ['liability-ledger'] });
      await queryClient.invalidateQueries({ queryKey: ['tally-pushes'] });
      await queryClient.invalidateQueries({ queryKey: ['form-mappings'] });
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Action failed');
    }
  };

  const preparableObligations = (calendarQ.data?.obligations ?? []).filter((ob) => PREPARABLE_FORM_CODES.has(ob.form_code));
  const forms = formsQ.data?.forms ?? [];
  const findings = findingsQ.data?.findings ?? [];
  const ledger = ledgerQ.data?.ledger ?? [];
  const pushes = pushesQ.data?.pushes ?? [];
  const mappings = mappingsQ.data?.mappings ?? [];

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900">Tally Sync, Forms &amp; Reconciliation</h1>
          <p className="text-sm text-slate-500 mt-1">
            Spec 2 — Pull TallyPrime books (LAN, Web Connector, or backup file), ingest portal JSON/PDFs, prepare GSTR/TDS/EPF/ESIC returns, and push CA-approved adjustments.
          </p>
        </div>

        <div className="flex items-center gap-2">
          <select
            value={activeCompanyId}
            onChange={(e) => setSelectedCompanyId(e.target.value)}
            className="h-9 rounded-md border border-slate-300 bg-white px-3 text-sm"
          >
            {companies.length === 0 && <option value="">No companies onboarded</option>}
            {companies.map((c) => (
              <option key={c.id} value={c.id}>
                {c.legal_name} ({c.pan})
              </option>
            ))}
          </select>
          {activeCompanyId && (
            <Button
              size="sm"
              onClick={() =>
                void runAction(async () => {
                  const res = await tallyApi.runReconciliation(activeCompanyId, financialYear);
                  return `Reconciliation complete: ${res.open_findings.length} open finding(s), ${res.findings_closed} closed.`;
                })
              }
            >
              <Play className="h-3.5 w-3.5" />
              Run Reconciliation
            </Button>
          )}
        </div>
      </div>

      {statusMsg && (
        <div className="rounded-md border border-emerald-200 bg-emerald-50 px-4 py-2.5 text-sm text-emerald-800">{statusMsg}</div>
      )}
      {errorMsg && (
        <div className="rounded-md border border-red-200 bg-red-50 px-4 py-2.5 text-sm text-red-700">{errorMsg}</div>
      )}

      <div className="flex flex-wrap items-center gap-2 border-b border-slate-200 pb-2">
        <Button variant={tab === 'reconcile' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('reconcile')}>
          <AlertTriangle className="h-4 w-4" />
          Findings &amp; Liability ({findings.length})
        </Button>
        <Button variant={tab === 'forms' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('forms')}>
          <FileCode2 className="h-4 w-4" />
          Prepared Forms ({forms.length})
        </Button>
        <Button variant={tab === 'pushes' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('pushes')}>
          <Send className="h-4 w-4" />
          Tally Push Safeguards ({pushes.length})
        </Button>
        <Button variant={tab === 'sync' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('sync')}>
          <DatabaseZap className="h-4 w-4" />
          Tally Sync &amp; Portal Uploads
        </Button>
        <Button variant={tab === 'mappings' ? 'default' : 'ghost'} size="sm" onClick={() => setTab('mappings')}>
          <Layers className="h-4 w-4" />
          Field Mappings ({mappings.length})
        </Button>
      </div>

      {tab === 'sync' && activeCompanyId && (
        <div className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>TallyPrime Connection (Direct LAN / Web Connector / Backup File)</CardTitle>
              <CardDescription>
                Offline mode connects directly to TallyPrime (:9000) on LAN; Web mode uses the Windows Connector service over HTTPS.
              </CardDescription>
            </CardHeader>
            <CardContent className="space-y-4">
              <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
                <div>
                  <label className="text-xs font-medium text-slate-700">Connection Mode</label>
                  <select
                    value={connMode}
                    onChange={(e) => setConnMode(e.target.value as 'direct_lan' | 'cloud_connector' | 'file_export')}
                    className="flex h-9 w-full rounded-md border border-slate-300 bg-white px-2.5 text-sm"
                  >
                    <option value="direct_lan">Direct LAN (:9000)</option>
                    <option value="cloud_connector">Cloud Web Connector (Windows Service)</option>
                    <option value="file_export">Offline Backup File Upload Only</option>
                  </select>
                </div>
                <div>
                  <label className="text-xs font-medium text-slate-700">TallyPrime HTTP URL</label>
                  <Input value={tallyUrl} onChange={(e) => setTallyUrl(e.target.value)} placeholder="http://127.0.0.1:9000" disabled={connMode !== 'direct_lan'} />
                </div>
                <div>
                  <label className="text-xs font-medium text-slate-700">Exact Company Name in TallyPrime</label>
                  <Input
                    value={tallyCompanyName}
                    onChange={(e) => setTallyCompanyName(e.target.value)}
                    placeholder={companies.find((c) => c.id === activeCompanyId)?.legal_name ?? 'Company Name'}
                  />
                </div>
              </div>
              {issuedConnectorToken && (
                <div className="rounded-md border border-amber-300 bg-amber-50 p-3 text-xs text-amber-950 space-y-1">
                  <div className="font-semibold">Windows Tally Connector Token (copy now — shown once):</div>
                  <div className="font-mono break-all bg-white px-2 py-1 rounded border border-amber-200">{issuedConnectorToken}</div>
                </div>
              )}
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="outline"
                  onClick={() =>
                    void runAction(async () => {
                      const name = tallyCompanyName || companies.find((c) => c.id === activeCompanyId)?.legal_name || '';
                      const saved = await tallyApi.saveConnection(activeCompanyId, {
                        mode: connMode,
                        tally_host_url: connMode === 'direct_lan' ? tallyUrl : '',
                        tally_company_name: name,
                      });
                      setIssuedConnectorToken(saved.connector_token ?? null);
                      return `Tally connection saved (${connMode}).`;
                    })
                  }
                >
                  Save Connection
                </Button>
                <Button
                  onClick={() =>
                    void runAction(async () => {
                      const res = await tallyApi.sync(activeCompanyId, financialYear, 'full');
                      return `Full sync complete: ${res.ledgers_synced} ledgers, ${res.vouchers_upserted} vouchers (ALTERID ${res.to_alter_id}).`;
                    })
                  }
                >
                  <RefreshCw className="h-4 w-4" />
                  Run Full Sync
                </Button>
                <Button
                  variant="secondary"
                  onClick={() =>
                    void runAction(async () => {
                      const res = await tallyApi.sync(activeCompanyId, financialYear, 'incremental');
                      return `Incremental sync complete: ${res.vouchers_upserted} changed voucher(s) up to ALTERID ${res.to_alter_id}.`;
                    })
                  }
                >
                  Incremental Sync (ALTERID)
                </Button>
                <label className="inline-flex items-center gap-1.5 rounded-md border border-slate-300 bg-white px-3 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50 cursor-pointer">
                  <Upload className="h-4 w-4" />
                  Import Tally XML/JSON Backup
                  <input
                    type="file"
                    accept=".xml,.json"
                    className="hidden"
                    onChange={(e) => {
                      const file = e.target.files?.[0];
                      if (!file) return;
                      void runAction(async () => {
                        const res = await tallyApi.importBackup(activeCompanyId, financialYear, file);
                        return `Backup imported: ${res.ledgers_synced} ledgers, ${res.vouchers_upserted} vouchers.`;
                      });
                    }}
                  />
                </label>
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Portal &amp; External Filing Ingestion (JSON / PDF / OCR)</CardTitle>
              <CardDescription>
                Upload GSTR-2B, Filed GSTR-1, Form 168 / 26AS / AIS, or Annual Returns (Form 26/3CD, Form 66/29B, ITR-6) for deterministic reconciliation.
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-wrap items-end gap-3">
              <div>
                <label className="text-xs font-medium text-slate-700">Source Type</label>
                <select
                  value={extSourceType}
                  onChange={(e) => setExtSourceType(e.target.value)}
                  className="flex h-9 rounded-md border border-slate-300 bg-white px-2.5 text-sm"
                >
                  <option value="gstr2b">GSTR-2B (Portal JSON)</option>
                  <option value="filed_gstr1">Filed GSTR-1 (Portal JSON)</option>
                  <option value="form_168">Form 168 / 26AS (JSON or PDF)</option>
                  <option value="ais">AIS Statement (JSON or PDF)</option>
                  <option value="filed_tds">Filed TDS Return (JSON or PDF)</option>
                  <option value="form_26_3cd">Form 26 / 3CD Tax Audit (JSON or PDF)</option>
                  <option value="form_66_29b">Form 66 / 29B MAT Report (JSON or PDF)</option>
                  <option value="itr_6">ITR-6 Annual Return (JSON or PDF)</option>
                  <option value="salary_register">Monthly Salary Register (Excel .xlsx)</option>
                </select>
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Period Key</label>
                <Input value={extPeriodKey} onChange={(e) => setExtPeriodKey(e.target.value)} placeholder="2026-04 or FY2026-27" className="w-40" />
              </div>
              <label className="inline-flex items-center gap-1.5 rounded-md bg-indigo-600 px-3.5 py-2 text-sm font-medium text-white hover:bg-indigo-700 cursor-pointer">
                <Upload className="h-4 w-4" />
                Upload &amp; Parse File
                <input
                  type="file"
                  accept=".json,.pdf,.xlsx"
                  className="hidden"
                  onChange={(e) => {
                    const file = e.target.files?.[0];
                    if (!file) return;
                    void runAction(async () => {
                      const res = await tallyApi.ingestExternalFiling(activeCompanyId, financialYear, extSourceType, extPeriodKey, file);
                      return `Ingested ${res.ingested_records} normalized record(s) from ${res.source_type} (${res.period_key}).`;
                    });
                  }}
                />
              </label>
            </CardContent>
          </Card>
        </div>
      )}

      {tab === 'forms' && (
        <Card>
          <CardHeader className="flex flex-wrap flex-row items-center justify-between gap-3">
            <div>
              <CardTitle>Prepared Statutory Forms (FY {financialYear})</CardTitle>
              <CardDescription>Generate portal-ready JSON, FVU .txt, EPF ECR, or ESIC Excel with cell-level provenance.</CardDescription>
            </div>
            {activeCompanyId && preparableObligations.length > 0 && (
              <div className="flex items-center gap-2">
                <select
                  value={selectedObligationId || preparableObligations[0]?.id || ''}
                  onChange={(e) => setSelectedObligationId(e.target.value)}
                  className="h-8 rounded-md border border-slate-300 bg-white px-2 text-xs max-w-xs"
                >
                  {preparableObligations.map((ob) => (
                    <option key={ob.id} value={ob.id}>
                      {ob.form_label} ({ob.period_key})
                    </option>
                  ))}
                </select>
                <Button
                  size="sm"
                  onClick={() =>
                    void runAction(async () => {
                      const obId = selectedObligationId || preparableObligations[0]?.id;
                      const pf = await tallyApi.prepareForm(activeCompanyId, obId);
                      return `Prepared ${pf.form_label} (${pf.period_key}) Rev ${pf.revision} and queued for CA review.`;
                    })
                  }
                >
                  Prepare Form
                </Button>
              </div>
            )}
          </CardHeader>
          <CardContent className="space-y-3">
            {forms.length === 0 && <p className="text-sm text-slate-500">No forms prepared yet for this company and FY.</p>}
            {forms.map((f) => (
              <div key={f.id} className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-200 p-3.5 text-sm">
                <div className="space-y-1">
                  <div className="flex items-center gap-2">
                    <span className="font-semibold text-slate-900">
                      {f.form_label} ({f.period_key})
                    </span>
                    <Badge variant="outline">Rev {f.revision}</Badge>
                    <Badge variant={f.status === 'filed' || f.status === 'approved' ? 'low' : 'default'} className="capitalize">
                      {f.status.replace('_', ' ')}
                    </Badge>
                    {f.is_impacted && <Badge variant="high">Downstream Impacted</Badge>}
                    {f.fvu_validation_status === 'passed' && (
                      <Badge variant="low" className="gap-1">
                        <CheckCircle2 className="h-3 w-3" /> FVU Passed
                      </Badge>
                    )}
                  </div>
                  {f.is_impacted && <p className="text-xs text-red-700">{f.impact_reason}</p>}
                  {f.fvu_validation_report && <p className="text-xs text-slate-500">{f.fvu_validation_report}</p>}
                </div>
                <div className="flex items-center gap-2">
                  {f.form_code === 'GSTR_1' && (
                    <label className="inline-flex items-center gap-1.5 rounded-md border border-slate-300 bg-white px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 cursor-pointer">
                      <GitCompare className="h-3.5 w-3.5" />
                      Compare vs Tally JSON
                      <input
                        type="file"
                        accept=".json"
                        className="hidden"
                        onChange={(e) => {
                          const file = e.target.files?.[0];
                          if (!file) return;
                          void runAction(async () => {
                            const cmp = await tallyApi.compareTallyGSTR1(f.id, file);
                            return cmp.summary;
                          });
                        }}
                      />
                    </label>
                  )}
                  <a href={`/api/v1/forms/${f.id}/artifact`} target="_blank" rel="noreferrer">
                    <Button variant="outline" size="sm">
                      <Download className="h-3.5 w-3.5" />
                      Download Artifact
                    </Button>
                  </a>
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      {tab === 'mappings' && (
        <Card>
          <CardHeader>
            <CardTitle>Form Field Mappings (Masked LLM Proposal + CA Approval)</CardTitle>
            <CardDescription>
              Propose statutory form-field mappings when portal schemas change; every mapping remains Draft until approved by the Partner CA.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="flex flex-wrap items-end gap-2">
              <select
                value={mappingFormCode}
                onChange={(e) => setMappingFormCode(e.target.value)}
                className="h-9 rounded-md border border-slate-300 bg-white px-2.5 text-sm"
              >
                <option value="GSTR_1">GSTR-1</option>
                <option value="GSTR_3B">GSTR-3B</option>
                <option value="TDS_RES_Q">Form 140 / 26Q</option>
                <option value="EPF_ECR">EPF ECR</option>
                <option value="ESIC_RETURN">ESIC Return</option>
              </select>
              <Input
                className="flex-1 min-w-[240px]"
                value={mappingNotes}
                onChange={(e) => setMappingNotes(e.target.value)}
                placeholder="Describe portal schema update (e.g. Table 12 HSN B2B/B2C split)..."
              />
              <Button
                size="sm"
                onClick={() =>
                  void runAction(async () => {
                    const m = await tallyApi.proposeMapping(mappingFormCode, mappingNotes || 'Standard statutory mapping');
                    setMappingNotes('');
                    return `Proposed ${m.form_code} mapping v${m.version} (${m.proposed_by}).`;
                  })
                }
              >
                Propose Mapping (Masked LLM)
              </Button>
            </div>
            <div className="space-y-2">
              {mappings.length === 0 && <p className="text-sm text-slate-500">No custom form-field mapping versions proposed yet.</p>}
              {mappings.map((m) => (
                <div key={m.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-slate-200 p-3 text-sm">
                  <div>
                    <span className="font-semibold text-slate-900">{m.form_code} v{m.version}</span>{' '}
                    <Badge variant="outline">{m.proposed_by}</Badge>{' '}
                    <Badge variant={m.status === 'approved' ? 'low' : 'medium'} className="capitalize">{m.status}</Badge>
                  </div>
                  {session?.permissions.can_approve_form && m.status !== 'approved' && (
                    <Button
                      size="sm"
                      onClick={() =>
                        void runAction(async () => {
                          await tallyApi.approveMapping(m.id);
                          return `Approved ${m.form_code} mapping v${m.version}.`;
                        })
                      }
                    >
                      Approve Mapping (CA)
                    </Button>
                  )}
                </div>
              ))}
            </div>
          </CardContent>
        </Card>
      )}

      {tab === 'reconcile' && (
        <div className="space-y-4">
          <Card>
            <CardHeader>
              <CardTitle>Reconciliation Findings</CardTitle>
              <CardDescription>Deterministic differences across Books, Filed GSTR-1/3B, GSTR-2B, Form 168, and Liability Ledger.</CardDescription>
            </CardHeader>
            <CardContent className="space-y-2.5">
              {findings.length === 0 && <p className="text-sm text-slate-500">Zero findings — books and filings match.</p>}
              {findings.map((f) => (
                <div key={f.id} className="rounded-lg border border-slate-200 p-3.5 text-sm space-y-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <Badge variant={f.severity} className="uppercase">{f.severity}</Badge>
                      <span className="font-medium text-slate-900">{f.summary_text}</span>
                    </div>
                    <Badge variant={f.status.startsWith('closed') ? 'low' : 'secondary'}>{f.status}</Badge>
                  </div>
                  <div className="flex flex-wrap gap-6 text-xs text-slate-600 tabular-nums">
                    <span>{f.left_source_label}: <strong>{formatINR(f.left_value_paise)}</strong></span>
                    <span>{f.right_source_label}: <strong>{formatINR(f.right_value_paise)}</strong></span>
                    <span>Difference: <strong className="text-indigo-700">{formatINR(f.difference_paise)}</strong></span>
                  </div>
                </div>
              ))}
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Rolling Tax Liability Ledger</CardTitle>
              <CardDescription>Monthly due vs paid with automatic shortfall carry-forward and statutory interest.</CardDescription>
            </CardHeader>
            <CardContent>
              {ledger.length === 0 ? (
                <p className="text-sm text-slate-500">Run reconciliation after syncing Tally vouchers to populate the ledger.</p>
              ) : (
                <div className="overflow-x-auto">
                  <table className="w-full text-sm text-left tabular-nums">
                    <thead>
                      <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                        <th className="py-2 pr-3">Tax Head</th>
                        <th className="py-2 px-3">Period</th>
                        <th className="py-2 px-3 text-right">Opening Shortfall</th>
                        <th className="py-2 px-3 text-right">Current Due</th>
                        <th className="py-2 px-3 text-right">Total Expected</th>
                        <th className="py-2 px-3 text-right">Paid</th>
                        <th className="py-2 px-3 text-right">Closing Shortfall</th>
                        <th className="py-2 pl-3 text-right">Est. Interest</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100">
                      {ledger.map((r) => (
                        <tr key={`${r.tax_head}-${r.period_key}`}>
                          <td className="py-2 pr-3 font-medium">{r.tax_head}</td>
                          <td className="py-2 px-3">{r.period_key}</td>
                          <td className="py-2 px-3 text-right">{formatINR(r.opening_shortfall_paise)}</td>
                          <td className="py-2 px-3 text-right">{formatINR(r.current_due_paise)}</td>
                          <td className="py-2 px-3 text-right font-medium">{formatINR(r.total_expected_paise)}</td>
                          <td className="py-2 px-3 text-right text-emerald-700">{formatINR(r.paid_paise)}</td>
                          <td className="py-2 px-3 text-right font-semibold text-red-700">{formatINR(r.closing_outstanding_paise)}</td>
                          <td className="py-2 pl-3 text-right text-amber-700">{formatINR(r.interest_paise)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </CardContent>
          </Card>
        </div>
      )}

      {tab === 'pushes' && (
        <Card>
          <CardHeader>
            <CardTitle>5-Step Safeguarded Push to Tally</CardTitle>
            <CardDescription>Only the Partner CA may approve and push tagged vouchers; every push auto-verifies via post-push pull.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3">
            {pushes.length === 0 && <p className="text-sm text-slate-500">No pending or completed Tally push previews.</p>}
            {pushes.map((p) => (
              <div key={p.id} className="rounded-lg border border-slate-200 p-4 space-y-2 text-sm">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <span className="font-semibold text-slate-900">{p.push_type.replace('_', ' ')}</span>{' '}
                    <span className="font-mono text-xs text-indigo-700">{p.caapp_reference_tag}</span>
                  </div>
                  <div className="flex items-center gap-2">
                    <Badge variant={p.status === 'verified_closed' ? 'low' : p.status === 'failed_retryable' ? 'high' : 'medium'}>
                      {p.status}
                    </Badge>
                    {session?.permissions.can_approve_tally_push && (p.status === 'awaiting_ca_approval' || p.status === 'failed_retryable') && (
                      <Button
                        size="sm"
                        onClick={() =>
                          void runAction(async () => {
                            const done = await tallyApi.approveAndPush(p.id);
                            return `Tally push ${done.caapp_reference_tag} completed with status: ${done.status}`;
                          })
                        }
                      >
                        Approve &amp; Push to Tally
                      </Button>
                    )}
                  </div>
                </div>
                <p className="text-xs text-slate-600">{p.preview.narration}</p>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-xs tabular-nums bg-slate-50 rounded p-2.5">
                  {p.preview.lines.map((l, idx) => (
                    <div key={idx} className="flex justify-between">
                      <span>{l.is_debit ? 'Dr' : 'Cr'} {l.ledger_name}</span>
                      <strong>{formatINR(l.amount_paise)}</strong>
                    </div>
                  ))}
                </div>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
    </div>
  );
}

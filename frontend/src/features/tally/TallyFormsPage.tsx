import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, DatabaseZap, Download, FileCode2, Play, RefreshCw, Send } from 'lucide-react';
import { onboardingApi } from '@/api/onboarding';
import { tallyApi } from '@/api/tally';
import { useAuth } from '@/features/auth/AuthContext';
import { formatINR } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

export function TallyFormsPage() {
  const { session, financialYear } = useAuth();
  const queryClient = useQueryClient();

  const [selectedCompanyId, setSelectedCompanyId] = useState<string>('');
  const [tab, setTab] = useState<'sync' | 'forms' | 'reconcile' | 'pushes'>('reconcile');
  const [tallyUrl, setTallyUrl] = useState('http://127.0.0.1:9000');
  const [tallyCompanyName, setTallyCompanyName] = useState('');
  const [statusMsg, setStatusMsg] = useState<string | null>(null);
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const companiesQ = useQuery({
    queryKey: ['companies', financialYear],
    queryFn: () => onboardingApi.listCompanies(financialYear),
  });
  const companies = companiesQ.data?.companies ?? [];
  const activeCompanyId = selectedCompanyId || companies[0]?.id || '';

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
    } catch (err) {
      setErrorMsg(err instanceof Error ? err.message : 'Action failed');
    }
  };

  const forms = formsQ.data?.forms ?? [];
  const findings = findingsQ.data?.findings ?? [];
  const ledger = ledgerQ.data?.ledger ?? [];
  const pushes = pushesQ.data?.pushes ?? [];

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900">Tally Sync, Forms &amp; Reconciliation</h1>
          <p className="text-sm text-slate-500 mt-1">
            Spec 2 — Pull TallyPrime books, prepare GSTR/TDS/EPF returns, run deterministic reconciliation, and push CA-approved adjustments.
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

      <div className="flex items-center gap-2 border-b border-slate-200 pb-2">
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
          Tally Connection &amp; Sync
        </Button>
      </div>

      {tab === 'sync' && activeCompanyId && (
        <Card>
          <CardHeader>
            <CardTitle>TallyPrime HTTP XML Connection</CardTitle>
            <CardDescription>
              Offline mode connects directly to TallyPrime (:9000) on LAN; Web mode uses the Windows Connector service over HTTPS.
            </CardDescription>
          </CardHeader>
          <CardContent className="space-y-4">
            <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
              <div>
                <label className="text-xs font-medium text-slate-700">TallyPrime HTTP URL</label>
                <Input value={tallyUrl} onChange={(e) => setTallyUrl(e.target.value)} placeholder="http://127.0.0.1:9000" />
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
            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                onClick={() =>
                  void runAction(async () => {
                    const name = tallyCompanyName || companies.find((c) => c.id === activeCompanyId)?.legal_name || '';
                    await tallyApi.saveConnection(activeCompanyId, { mode: 'direct_lan', tally_host_url: tallyUrl, tally_company_name: name });
                    return 'TallyPrime connection saved.';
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
            </div>
          </CardContent>
        </Card>
      )}

      {tab === 'forms' && (
        <Card>
          <CardHeader>
            <CardTitle>Prepared Statutory Forms (FY {financialYear})</CardTitle>
            <CardDescription>Every cell records its deterministic formula and contributing Tally source vouchers.</CardDescription>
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
                <a href={`/api/v1/forms/${f.id}/artifact`} target="_blank" rel="noreferrer">
                  <Button variant="outline" size="sm">
                    <Download className="h-3.5 w-3.5" />
                    Download Artifact
                  </Button>
                </a>
              </div>
            ))}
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

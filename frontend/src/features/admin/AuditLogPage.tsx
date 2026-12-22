import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CalendarPlus, CheckCircle2, Lock, Scale, ShieldCheck } from 'lucide-react';
import { onboardingApi } from '@/api/onboarding';
import { reviewApi } from '@/api/review';
import { useAuth } from '@/features/auth/AuthContext';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

export function AuditLogPage() {
  const { session, financialYear } = useAuth();
  const queryClient = useQueryClient();
  const [tab, setTab] = useState<'audit' | 'rules' | 'extensions'>('audit');

  // Extension form state
  const [extFormCode, setExtFormCode] = useState('GSTR_1');
  const [extPeriodKey, setExtPeriodKey] = useState('2026-04');
  const [extDueDate, setExtDueDate] = useState('2026-05-15');
  const [extRef, setExtRef] = useState('CBIC Notification 2026');
  const [feedback, setFeedback] = useState<string | null>(null);

  // Threshold update state
  const [thKey, setThKey] = useState('tax_audit_turnover_paise');
  const [thValue, setThValue] = useState('1000000000');
  const [thRef, setThRef] = useState('Income-tax Act 2025');

  const role = session?.user?.role;
  const isCA = role === 'ca';
  const canEditRules = role === 'ca' || role === 'admin';

  const { data: auditData, isLoading: loadingAudit } = useQuery({
    queryKey: ['audit-logs'],
    queryFn: () => reviewApi.listAuditLogs(),
  });

  const { data: catalog, isLoading: loadingCatalog } = useQuery({
    queryKey: ['rule-catalog', financialYear],
    queryFn: () => onboardingApi.getRuleCatalog(financialYear),
  });

  const verifyMutation = useMutation({
    mutationFn: (ruleId: string) => onboardingApi.verifyRule(ruleId),
    onSuccess: () => {
      setFeedback('Applicability rule marked CA-verified.');
      void queryClient.invalidateQueries({ queryKey: ['rule-catalog', financialYear] });
      void queryClient.invalidateQueries({ queryKey: ['audit-logs'] });
    },
  });

  const extensionMutation = useMutation({
    mutationFn: () =>
      onboardingApi.createExtension({
        form_code: extFormCode,
        financial_year: financialYear,
        period_key: extPeriodKey,
        extended_due_date: extDueDate,
        notification_ref: extRef,
      }),
    onSuccess: (res) => {
      setFeedback(`Extension saved (${res.notification_ref}); ${res.obligations_updated} open obligation(s) updated.`);
      void queryClient.invalidateQueries({ queryKey: ['rule-catalog', financialYear] });
      void queryClient.invalidateQueries({ queryKey: ['audit-logs'] });
    },
  });

  const thresholdMutation = useMutation({
    mutationFn: () =>
      onboardingApi.upsertThreshold({
        financial_year: financialYear,
        threshold_key: thKey,
        value_int64: Number(thValue),
        unit: thKey.endsWith('_paise') ? 'paise' : 'count',
        statutory_ref: thRef,
      }),
    onSuccess: () => {
      setFeedback(`Statutory threshold "${thKey}" updated for FY ${financialYear}.`);
      void queryClient.invalidateQueries({ queryKey: ['rule-catalog', financialYear] });
      void queryClient.invalidateQueries({ queryKey: ['audit-logs'] });
    },
  });

  const logs = auditData?.items ?? [];
  const rules = catalog?.rules ?? [];
  const extensions = catalog?.extensions ?? [];
  const thresholds = Object.entries(catalog?.thresholds ?? {}).sort(([a], [b]) => a.localeCompare(b));

  return (
    <div className="space-y-6 max-w-6xl">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-900">Rules, Extensions &amp; Append-Only Audit Log</h1>
        <p className="text-sm text-slate-500 mt-1">
          Inspect and verify FY {financialYear} applicability rules, publish CBDT/CBIC due-date extensions, and audit every immutable action.
        </p>
      </div>

      <div className="flex flex-wrap gap-2 border-b border-slate-200 pb-2">
        <Button size="sm" variant={tab === 'audit' ? 'default' : 'outline'} onClick={() => setTab('audit')}>
          <Lock className="h-3.5 w-3.5 mr-1.5" /> Audit Trail ({logs.length})
        </Button>
        <Button size="sm" variant={tab === 'rules' ? 'default' : 'outline'} onClick={() => setTab('rules')}>
          <Scale className="h-3.5 w-3.5 mr-1.5" /> Applicability Rules ({rules.length})
        </Button>
        <Button size="sm" variant={tab === 'extensions' ? 'default' : 'outline'} onClick={() => setTab('extensions')}>
          <CalendarPlus className="h-3.5 w-3.5 mr-1.5" /> Thresholds &amp; Extensions ({extensions.length})
        </Button>
      </div>

      {feedback && (
        <div className="rounded-md border border-emerald-200 bg-emerald-50 px-4 py-2.5 text-sm text-emerald-800">{feedback}</div>
      )}

      {tab === 'audit' && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <Lock className="h-4 w-4 text-indigo-600" />
              Immutable Audit Trail ({logs.length} recent events)
            </CardTitle>
            <CardDescription>Protected by PostgreSQL BEFORE UPDATE OR DELETE trigger.</CardDescription>
          </CardHeader>
          <CardContent>
            {loadingAudit && <p className="text-sm text-slate-500">Loading audit log...</p>}
            {!loadingAudit && (
              <div className="overflow-x-auto">
                <table className="w-full text-xs text-left">
                  <thead>
                    <tr className="border-b border-slate-200 uppercase text-slate-500">
                      <th className="py-2 pr-3">Timestamp</th>
                      <th className="py-2 px-3">Role</th>
                      <th className="py-2 px-3">Action</th>
                      <th className="py-2 px-3">Entity</th>
                      <th className="py-2 pl-3">Reason</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100">
                    {logs.map((l) => {
                      const roleStr = typeof l.actor_role === 'string' ? l.actor_role : l.actor_role?.Valid ? l.actor_role.UserRole : 'system';
                      const reasonStr = typeof l.reason === 'string' ? l.reason : l.reason?.Valid ? l.reason.String : '—';
                      return (
                        <tr key={l.id}>
                          <td className="py-2 pr-3 font-mono text-slate-600">{String(l.occurred_at).slice(0, 19)}</td>
                          <td className="py-2 px-3"><Badge variant="outline" className="uppercase">{roleStr}</Badge></td>
                          <td className="py-2 px-3 font-medium text-slate-900">{l.action}</td>
                          <td className="py-2 px-3 text-slate-600">{l.entity_type}</td>
                          <td className="py-2 pl-3 text-slate-600">{reasonStr}</td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {tab === 'rules' && (
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ShieldCheck className="h-4 w-4 text-indigo-600" />
              Deterministic Applicability Rules Catalog (FY {financialYear})
            </CardTitle>
            <CardDescription>
              Evaluated in pure Go via expr-lang. Practicing CA can sign off each rule directly.
            </CardDescription>
          </CardHeader>
          <CardContent>
            {loadingCatalog && <p className="text-sm text-slate-500">Loading rule catalog...</p>}
            {!loadingCatalog && (
              <div className="overflow-x-auto">
                <table className="w-full text-xs text-left">
                  <thead>
                    <tr className="border-b border-slate-200 uppercase text-slate-500">
                      <th className="py-2 pr-3">Rule Code</th>
                      <th className="py-2 px-3">Form</th>
                      <th className="py-2 px-3">Expression</th>
                      <th className="py-2 px-3">CA Verification</th>
                      <th className="py-2 pl-3 text-right">Action</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100">
                    {rules.map((r) => (
                      <tr key={r.id}>
                        <td className="py-2 pr-3 font-mono font-medium text-slate-900">{r.rule_code}</td>
                        <td className="py-2 px-3"><Badge variant="secondary">{r.form_code}</Badge></td>
                        <td className="py-2 px-3 font-mono text-[11px] text-slate-600 max-w-md truncate" title={r.expr_condition}>
                          {r.expr_condition}
                        </td>
                        <td className="py-2 px-3">
                          {r.ca_verified_at ? (
                            <span className="inline-flex items-center gap-1 text-emerald-700 font-medium">
                              <CheckCircle2 className="h-3.5 w-3.5" /> Verified
                            </span>
                          ) : (
                            <Badge variant="outline">Pending CA Review</Badge>
                          )}
                        </td>
                        <td className="py-2 pl-3 text-right">
                          {isCA && !r.ca_verified_at && (
                            <Button
                              size="sm"
                              variant="outline"
                              disabled={verifyMutation.isPending}
                              onClick={() => verifyMutation.mutate(r.id)}
                            >
                              Verify Rule
                            </Button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </CardContent>
        </Card>
      )}

      {tab === 'extensions' && (
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-6">
          <Card>
            <CardHeader>
              <CardTitle>Publish Due-Date Extension</CardTitle>
              <CardDescription>Applies CBDT/CBIC/MCA extensions immediately to all open obligations for FY {financialYear}.</CardDescription>
            </CardHeader>
            <CardContent className="space-y-3 text-sm">
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="text-xs text-slate-600">Form Code</label>
                  <Input value={extFormCode} onChange={(e) => setExtFormCode(e.target.value)} />
                </div>
                <div>
                  <label className="text-xs text-slate-600">Period Key</label>
                  <Input value={extPeriodKey} onChange={(e) => setExtPeriodKey(e.target.value)} />
                </div>
                <div>
                  <label className="text-xs text-slate-600">Extended Due Date</label>
                  <Input type="date" value={extDueDate} onChange={(e) => setExtDueDate(e.target.value)} />
                </div>
                <div>
                  <label className="text-xs text-slate-600">Notification Reference</label>
                  <Input value={extRef} onChange={(e) => setExtRef(e.target.value)} />
                </div>
              </div>
              {canEditRules && (
                <Button size="sm" onClick={() => extensionMutation.mutate()} disabled={extensionMutation.isPending}>
                  Save Extension &amp; Recalculate Due Dates
                </Button>
              )}
              <div className="pt-3 border-t border-slate-200">
                <p className="text-xs font-semibold text-slate-700 mb-2">Active Extensions ({extensions.length})</p>
                {extensions.length === 0 ? (
                  <p className="text-xs text-slate-500">No extensions published for FY {financialYear}.</p>
                ) : (
                  <ul className="space-y-1.5 text-xs">
                    {extensions.map((ex, i) => (
                      <li key={i} className="flex justify-between rounded bg-slate-50 px-2.5 py-1.5">
                        <span className="font-medium">{ex.form_code} ({ex.period_key})</span>
                        <span className="text-slate-600">→ {String(ex.extended_due_date).slice(0, 10)} ({ex.notification_ref})</span>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </CardContent>
          </Card>

          <Card>
            <CardHeader>
              <CardTitle>Statutory Thresholds (FY {financialYear})</CardTitle>
              <CardDescription>Parameterized limits stored in PostgreSQL (never hardcoded in Go).</CardDescription>
            </CardHeader>
            <CardContent className="space-y-3 text-sm">
              {canEditRules && (
                <div className="grid grid-cols-3 gap-2">
                  <Input value={thKey} onChange={(e) => setThKey(e.target.value)} placeholder="threshold_key" />
                  <Input value={thValue} onChange={(e) => setThValue(e.target.value)} placeholder="value_int64" />
                  <Button size="sm" onClick={() => thresholdMutation.mutate()} disabled={thresholdMutation.isPending}>
                    Update
                  </Button>
                </div>
              )}
              <div className="max-h-72 overflow-y-auto border rounded-md divide-y divide-slate-100 text-xs">
                {thresholds.map(([k, v]) => (
                  <div key={k} className="flex items-center justify-between px-3 py-1.5">
                    <span className="font-mono text-slate-700">{k}</span>
                    <span className="font-mono font-semibold text-slate-900">{v.toLocaleString('en-IN')}</span>
                  </div>
                ))}
              </div>
              <input type="hidden" value={thRef} onChange={(e) => setThRef(e.target.value)} />
            </CardContent>
          </Card>
        </div>
      )}
    </div>
  );
}

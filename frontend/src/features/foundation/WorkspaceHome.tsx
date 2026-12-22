import { useState } from 'react';
import { CheckCircle2, Lock, ShieldCheck } from 'lucide-react';
import { useAuth } from '@/features/auth/AuthContext';
import { api } from '@/api/client';
import { formatINR, resolveFormLabel } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';

export function WorkspaceHome({ sectionTitle }: { sectionTitle: string }) {
  const { session, financialYear } = useAuth();
  const [authorityCheck, setAuthorityCheck] = useState<string | null>(null);

  if (!session) return null;

  const testCAAuthority = async () => {
    try {
      await api.verifyCAAuthority();
      setAuthorityCheck('Allowed (200 OK): Partner CA approval authority verified by server.');
    } catch (err) {
      setAuthorityCheck(`Blocked by server RBAC: ${err instanceof Error ? err.message : '403 Forbidden'}`);
    }
  };

  const tdsFormLabel = resolveFormLabel(financialYear, 'Form 26Q', 'Form 140');
  const taxAuditLabel = resolveFormLabel(financialYear, 'Form 3CA/3CB/3CD', 'Form 26');

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900">{sectionTitle}</h1>
          <p className="text-sm text-slate-500 mt-1">
            Phase 0 Shared Foundation is live — active Financial Year <strong>FY {financialYear}</strong> uses{' '}
            <span className="font-medium text-indigo-700">{tdsFormLabel}</span> and{' '}
            <span className="font-medium text-indigo-700">{taxAuditLabel}</span>.
          </p>
        </div>
        <Badge variant="outline" className="tabular-nums text-xs py-1 px-3">
          Sample Paise Formatting: {formatINR(123456789)}
        </Badge>
      </div>

      <div className="grid grid-cols-1 md:grid-cols-3 gap-4">
        <Card>
          <CardHeader>
            <CardTitle className="flex items-center gap-2">
              <ShieldCheck className="h-4 w-4 text-indigo-600" />
              Role &amp; Governance
            </CardTitle>
            <CardDescription>Server-enforced RBAC matrix from Spec 00-A</CardDescription>
          </CardHeader>
          <CardContent className="space-y-3 text-sm">
            <div className="flex justify-between">
              <span className="text-slate-500">Approve Forms &amp; Tally Push</span>
              <Badge variant={session.permissions.can_approve_form ? 'low' : 'secondary'}>
                {session.permissions.can_approve_form ? 'Permitted (CA)' : 'Restricted'}
              </Badge>
            </div>
            <div className="flex justify-between">
              <span className="text-slate-500">Review &amp; Ask Client</span>
              <Badge variant={session.permissions.can_review_and_query ? 'low' : 'secondary'}>
                {session.permissions.can_review_and_query ? 'Permitted' : 'Restricted'}
              </Badge>
            </div>
            <div className="flex justify-between">
              <span className="text-slate-500">User Management</span>
              <Badge variant={session.permissions.can_manage_users ? 'low' : 'secondary'}>
                {session.permissions.can_manage_users ? 'Admin' : 'Restricted'}
              </Badge>
            </div>
            <Button variant="outline" size="sm" className="w-full mt-2" onClick={() => void testCAAuthority()}>
              <Lock className="h-3.5 w-3.5" />
              Verify CA Approval Guard (API)
            </Button>
            {authorityCheck && (
              <p className="text-xs rounded-md bg-slate-100 p-2 text-slate-700" data-testid="rbac-result">
                {authorityCheck}
              </p>
            )}
          </CardContent>
        </Card>

        <Card className="md:col-span-2">
          <CardHeader>
            <CardTitle>Spec-Driven Module Readiness</CardTitle>
            <CardDescription>All 4 specs share this Go + PostgreSQL 17 + River + React shell</CardDescription>
          </CardHeader>
          <CardContent className="grid grid-cols-1 sm:grid-cols-2 gap-3 text-sm">
            {[
              { name: 'Shared Foundation', owner: 'Platform', status: 'Live', detail: 'PostgreSQL 17, River, Auth/RBAC, PII Masker, SSE, Tauri 2' },
              { name: 'Spec 1 — Onboarding & Rules', owner: 'Praveen Sharma', status: 'Spec Approved', detail: 'Branching questions, expr rules, calendar & backlog' },
              { name: 'Spec 2 — Tally & Reconcile', owner: 'Durganshu Mishra', status: 'Spec Approved', detail: 'Tally XML sync, GSTR/TDS/EPF prep, 5-step push' },
              { name: 'Spec 3 — CA Review & Risk', owner: 'Ganesh / Ayan', status: 'Spec Approved', detail: 'Risk queue, React Flow chain, Form View & audit log' },
              { name: 'Spec 4 — Reporting', owner: 'Praveen Sharma', status: 'Spec Approved', detail: 'ECharts dashboards, materialized views, Excel/PDF' },
            ].map((mod) => (
              <div key={mod.name} className="rounded-lg border border-slate-200 p-3 space-y-1">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-medium text-slate-900">{mod.name}</span>
                  <Badge variant={mod.status === 'Live' ? 'low' : 'default'}>
                    {mod.status === 'Live' && <CheckCircle2 className="h-3 w-3 mr-1" />}
                    {mod.status}
                  </Badge>
                </div>
                <p className="text-xs text-slate-500">{mod.detail}</p>
                <p className="text-[11px] text-slate-400">Owner: {mod.owner}</p>
              </div>
            ))}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

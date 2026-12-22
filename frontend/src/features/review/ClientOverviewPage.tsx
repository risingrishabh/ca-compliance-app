import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, ClipboardCheck, ShieldAlert } from 'lucide-react';
import { reviewApi } from '@/api/review';
import { useAuth } from '@/features/auth/AuthContext';
import { formatINR } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

export function ClientOverviewPage() {
  const { financialYear } = useAuth();
  const [search, setSearch] = useState('');
  const [tierFilter, setTierFilter] = useState<'all' | 'high' | 'medium' | 'low'>('all');

  const { data, isLoading } = useQuery({
    queryKey: ['review-overview', financialYear],
    queryFn: () => reviewApi.getOverview(financialYear),
  });

  const clients = (data?.clients ?? []).filter((c) => {
    if (tierFilter !== 'all' && c.risk_tier !== tierFilter) return false;
    if (search.trim()) {
      const q = search.toLowerCase();
      return c.legal_name.toLowerCase().includes(q) || c.pan.toLowerCase().includes(q);
    }
    return true;
  });

  const totalHigh = clients.reduce((acc, c) => acc + c.high_findings_count, 0);
  const totalOverdue = clients.reduce((acc, c) => acc + c.overdue_forms_count, 0);
  const totalExposure = clients.reduce((acc, c) => acc + c.total_exposure_paise, 0);

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900">CA Client Risk Overview</h1>
          <p className="text-sm text-slate-500 mt-1">
            Spec 3 — All client companies ranked by deterministic risk score for FY {financialYear}.
          </p>
        </div>
        <Link to="/review-queue">
          <Button>
            <ClipboardCheck className="h-4 w-4" />
            Open Review Queue
          </Button>
        </Link>
      </div>

      {/* KPI Strip */}
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Open High Risk Flags</CardDescription>
            <CardTitle className="text-2xl text-red-700 tabular-nums">{totalHigh}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Overdue / Backlog Forms</CardDescription>
            <CardTitle className="text-2xl text-amber-700 tabular-nums">{totalOverdue}</CardTitle>
          </CardHeader>
        </Card>
        <Card>
          <CardHeader className="pb-2">
            <CardDescription>Total High-Risk Exposure</CardDescription>
            <CardTitle className="text-2xl text-slate-900 tabular-nums">{formatINR(totalExposure)}</CardTitle>
          </CardHeader>
        </Card>
      </div>

      <Card>
        <CardHeader className="flex flex-col sm:flex-row sm:items-center sm:justify-between gap-3">
          <div>
            <CardTitle className="flex items-center gap-2">
              <ShieldAlert className="h-4 w-4 text-indigo-600" />
              Clients Ranked by Risk ({clients.length})
            </CardTitle>
            <CardDescription>Sorted highest risk first. Click any client to clear their review queue.</CardDescription>
          </div>
          <div className="flex items-center gap-2">
            <Input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Search name or PAN..."
              className="w-52"
            />
            <select
              value={tierFilter}
              onChange={(e) => setTierFilter(e.target.value as typeof tierFilter)}
              className="h-9 rounded-md border border-slate-300 bg-white px-2.5 text-sm"
            >
              <option value="all">All Risk Tiers</option>
              <option value="high">High Risk</option>
              <option value="medium">Medium Risk</option>
              <option value="low">Low Risk</option>
            </select>
          </div>
        </CardHeader>
        <CardContent>
          {isLoading && <p className="text-sm text-slate-500 py-6">Computing risk scores...</p>}
          {!isLoading && clients.length === 0 && (
            <div className="rounded-lg border border-dashed border-slate-300 p-8 text-center space-y-3">
              <p className="text-sm text-slate-600">No clients match the current filter.</p>
              <Link to="/companies/new">
                <Button variant="outline">Onboard a Client Company</Button>
              </Link>
            </div>
          )}

          {clients.length > 0 && (
            <div className="overflow-x-auto">
              <table className="w-full text-sm text-left">
                <thead>
                  <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                    <th className="py-2.5 pr-4">Client</th>
                    <th className="py-2.5 px-3">Risk Score</th>
                    <th className="py-2.5 px-3">Open Findings (H / M / L)</th>
                    <th className="py-2.5 px-3 text-right">Exposure</th>
                    <th className="py-2.5 px-3">Due / Overdue</th>
                    <th className="py-2.5 px-3">Assigned</th>
                    <th className="py-2.5 pl-3 text-right">Action</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100">
                  {clients.map((c) => (
                    <tr key={c.company_id} className="hover:bg-slate-50">
                      <td className="py-3 pr-4">
                        <div className="font-medium text-slate-900">{c.legal_name}</div>
                        <div className="text-xs text-slate-500 font-mono">
                          {c.pan} • {c.gstin_count} GSTIN(s)
                        </div>
                      </td>
                      <td className="py-3 px-3">
                        <Badge variant={c.risk_tier} className="tabular-nums font-bold">
                          {c.risk_score} ({c.risk_tier.toUpperCase()})
                        </Badge>
                      </td>
                      <td className="py-3 px-3 tabular-nums">
                        <span className="text-red-700 font-semibold">{c.high_findings_count}H</span> /{' '}
                        <span className="text-amber-700 font-semibold">{c.medium_findings_count}M</span> /{' '}
                        <span className="text-emerald-700">{c.low_findings_count}L</span>
                      </td>
                      <td className="py-3 px-3 text-right tabular-nums font-medium">{formatINR(c.total_exposure_paise)}</td>
                      <td className="py-3 px-3 text-xs space-x-1.5">
                        {c.overdue_forms_count > 0 ? (
                          <Badge variant="high" className="gap-1">
                            <AlertTriangle className="h-3 w-3" /> {c.overdue_forms_count} overdue
                          </Badge>
                        ) : (
                          <Badge variant="low" className="gap-1">
                            <CheckCircle2 className="h-3 w-3" /> 0 overdue
                          </Badge>
                        )}
                        {c.due_soon_forms_count > 0 && <Badge variant="secondary">{c.due_soon_forms_count} due 15d</Badge>}
                      </td>
                      <td className="py-3 px-3 text-xs text-slate-600">
                        <div>{c.assigned_trainee}</div>
                        <div className="text-slate-400">Mgr: {c.assigned_manager}</div>
                      </td>
                      <td className="py-3 pl-3 text-right space-x-2">
                        <Link to={`/review-queue?company_id=${c.company_id}`}>
                          <Button size="sm" variant="outline">
                            Review Queue
                          </Button>
                        </Link>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </CardContent>
      </Card>
    </div>
  );
}

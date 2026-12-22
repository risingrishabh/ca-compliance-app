import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { Building2, Plus, AlertTriangle, CheckCircle2 } from 'lucide-react';
import { onboardingApi } from '@/api/onboarding';
import { useAuth } from '@/features/auth/AuthContext';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';

export function CompaniesPage() {
  const { financialYear } = useAuth();
  const { data, isLoading, error } = useQuery({
    queryKey: ['companies', financialYear],
    queryFn: () => onboardingApi.listCompanies(financialYear),
  });

  const companies = data?.companies ?? [];

  return (
    <div className="space-y-6 max-w-6xl">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold tracking-tight text-slate-900">Companies &amp; Onboarding</h1>
          <p className="text-sm text-slate-500 mt-1">
            Spec 1 — Manage client statutory profiles, applicability decisions, FY {financialYear} calendars, and backlog.
          </p>
        </div>
        <Link to="/companies/new">
          <Button>
            <Plus className="h-4 w-4" />
            Onboard New Company
          </Button>
        </Link>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Building2 className="h-4 w-4 text-indigo-600" />
            Onboarded Client Companies ({companies.length})
          </CardTitle>
          <CardDescription>Click any company to inspect applicable forms, due-date backlog, and required documents.</CardDescription>
        </CardHeader>
        <CardContent>
          {isLoading && <p className="text-sm text-slate-500 py-6">Loading companies...</p>}
          {error && <p className="text-sm text-red-600 py-4">Error loading companies: {(error as Error).message}</p>}
          {!isLoading && companies.length === 0 && (
            <div className="rounded-lg border border-dashed border-slate-300 p-10 text-center space-y-3">
              <p className="text-sm text-slate-600">No companies onboarded yet for FY {financialYear}.</p>
              <Link to="/companies/new">
                <Button variant="outline">Start First Onboarding</Button>
              </Link>
            </div>
          )}

          {companies.length > 0 && (
            <div className="overflow-x-auto">
              <table className="w-full text-sm text-left">
                <thead>
                  <tr className="border-b border-slate-200 text-xs uppercase text-slate-500">
                    <th className="py-2.5 pr-4">Company</th>
                    <th className="py-2.5 px-3">PAN / Type</th>
                    <th className="py-2.5 px-3">Books</th>
                    <th className="py-2.5 px-3">GSTINs</th>
                    <th className="py-2.5 px-3">Applicable Forms</th>
                    <th className="py-2.5 px-3">Backlog</th>
                    <th className="py-2.5 pl-3 text-right">Action</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100">
                  {companies.map((c) => (
                    <tr key={c.id} className="hover:bg-slate-50">
                      <td className="py-3 pr-4">
                        <div className="font-medium text-slate-900">{c.legal_name}</div>
                        <div className="text-xs text-slate-500">Onboarded {c.onboarding_date}</div>
                      </td>
                      <td className="py-3 px-3">
                        <div className="font-mono text-xs">{c.pan}</div>
                        <div className="text-xs text-slate-500 uppercase">{c.entity_type.replace('_', ' ')}</div>
                      </td>
                      <td className="py-3 px-3">
                        <Badge variant={c.accounting_software === 'tally' ? 'default' : 'secondary'} className="uppercase">
                          {c.accounting_software}
                        </Badge>
                      </td>
                      <td className="py-3 px-3 tabular-nums">{c.gstin_count}</td>
                      <td className="py-3 px-3 tabular-nums font-medium">{c.applicable_forms_count}</td>
                      <td className="py-3 px-3">
                        {c.backlog_count > 0 ? (
                          <Badge variant="high" className="gap-1">
                            <AlertTriangle className="h-3 w-3" />
                            {c.backlog_count} backlog
                          </Badge>
                        ) : (
                          <Badge variant="low" className="gap-1">
                            <CheckCircle2 className="h-3 w-3" />
                            Clear
                          </Badge>
                        )}
                      </td>
                      <td className="py-3 pl-3 text-right">
                        <Link to={`/companies/${c.id}`}>
                          <Button variant="outline" size="sm">
                            Open Calendar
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

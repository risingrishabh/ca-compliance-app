import { useQuery } from '@tanstack/react-query';
import { Lock } from 'lucide-react';
import { reviewApi } from '@/api/review';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';

export function AuditLogPage() {
  const { data, isLoading } = useQuery({
    queryKey: ['audit-logs'],
    queryFn: () => reviewApi.listAuditLogs(),
  });

  const logs = data?.items ?? [];

  return (
    <div className="space-y-6 max-w-6xl">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-900">Rules &amp; Append-Only Audit Log</h1>
        <p className="text-sm text-slate-500 mt-1">
          Every login, onboarding decision, form approval, CA edit, and Tally push is recorded in an immutable PostgreSQL table.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <Lock className="h-4 w-4 text-indigo-600" />
            Immutable Audit Trail ({logs.length} recent events)
          </CardTitle>
          <CardDescription>Protected by PostgreSQL BEFORE UPDATE OR DELETE trigger.</CardDescription>
        </CardHeader>
        <CardContent>
          {isLoading && <p className="text-sm text-slate-500">Loading audit log...</p>}
          {!isLoading && (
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
    </div>
  );
}

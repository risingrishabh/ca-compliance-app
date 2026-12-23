import React from 'react';
import { NavLink } from 'react-router-dom';
import {
  BarChart3,
  Building2,
  ClipboardCheck,
  DatabaseZap,
  LayoutDashboard,
  LogOut,
  Radio,
  ShieldAlert,
  SlidersHorizontal,
} from 'lucide-react';
import { useAuth } from '@/features/auth/AuthContext';
import { useEventStream } from '@/api/useEventStream';
import { SUPPORTED_FINANCIAL_YEARS, type FinancialYear } from '@/lib/format';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

const navItems = [
  { to: '/', label: 'Client Overview', spec: 'Spec 3', icon: LayoutDashboard },
  { to: '/review-queue', label: 'Review Queue', spec: 'Spec 3', icon: ClipboardCheck },
  { to: '/companies', label: 'Companies & Onboarding', spec: 'Spec 1', icon: Building2 },
  { to: '/tally-forms', label: 'Tally & Forms', spec: 'Spec 2', icon: DatabaseZap },
  { to: '/reports', label: 'Reporting Dashboards', spec: 'Spec 4', icon: BarChart3 },
  { to: '/admin', label: 'Rules & Admin', spec: 'Shared', icon: SlidersHorizontal, roles: ['admin', 'ca'] },
];

export function AppShell({ children }: { children: React.ReactNode }) {
  const { session, financialYear, setFinancialYear, logout } = useAuth();
  const sseStatus = useEventStream(Boolean(session));
  const [lanHint, setLanHint] = React.useState<string | null>(null);

  React.useEffect(() => {
    const tauri = (window as unknown as { __TAURI_INTERNALS__?: { invoke?: (cmd: string) => Promise<string> } })
      .__TAURI_INTERNALS__;
    if (tauri?.invoke) {
      void tauri
        .invoke('get_lan_hint')
        .then((url) => {
          if (typeof url === 'string' && url) setLanHint(url);
        })
        .catch(() => {});
    }
  }, []);

  if (!session) return null;

  return (
    <div className="min-h-screen flex bg-slate-50 text-slate-900">
      <aside className="w-64 shrink-0 border-r border-slate-200 bg-slate-900 text-slate-100 flex flex-col">
        <div className="h-14 px-5 flex items-center gap-2.5 border-b border-slate-800">
          <ShieldAlert className="h-5 w-5 text-indigo-400" />
          <span className="font-semibold text-sm tracking-tight">CA Compliance App</span>
        </div>

        <nav className="flex-1 p-3 space-y-1">
          {navItems
            .filter((item) => !item.roles || item.roles.includes(session.user.role))
            .map((item) => {
              const Icon = item.icon;
              return (
                <NavLink
                  key={item.to}
                  to={item.to}
                  end={item.to === '/'}
                  className={({ isActive }) =>
                    cn(
                      'flex items-center justify-between rounded-lg px-3 py-2 text-sm transition-colors',
                      isActive
                        ? 'bg-indigo-600 text-white font-medium'
                        : 'text-slate-300 hover:bg-slate-800 hover:text-white',
                    )
                  }
                >
                  <span className="flex items-center gap-2.5">
                    <Icon className="h-4 w-4" />
                    {item.label}
                  </span>
                  <span className="text-[10px] uppercase tracking-wider opacity-70">{item.spec}</span>
                </NavLink>
              );
            })}
        </nav>

        <div className="p-4 border-t border-slate-800 text-xs text-slate-400 space-y-1">
          <div className="flex items-center justify-between">
            <span>Mode</span>
            <span className="font-medium text-slate-200 uppercase">{session.app_mode}</span>
          </div>
          <div className="flex items-center justify-between">
            <span>LLM Engine</span>
            <span className="font-medium text-slate-200 uppercase">{session.llm_provider}</span>
          </div>
          {lanHint && (
            <div className="pt-1 border-t border-slate-800">
              <div className="text-[10px] uppercase text-slate-500">Office LAN URL</div>
              <div className="font-mono text-[11px] text-indigo-300 truncate" title={lanHint}>
                {lanHint}
              </div>
            </div>
          )}
        </div>
      </aside>

      <div className="flex-1 flex flex-col min-w-0">
        <header className="h-14 border-b border-slate-200 bg-white px-6 flex items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <label htmlFor="fy-select" className="text-xs font-medium text-slate-500">
              Financial Year
            </label>
            <select
              id="fy-select"
              value={financialYear}
              onChange={(e) => setFinancialYear(e.target.value as FinancialYear)}
              className="h-8 rounded-md border border-slate-300 bg-white px-2.5 text-sm font-medium text-slate-800 focus:outline-none focus:ring-2 focus:ring-indigo-600"
            >
              {SUPPORTED_FINANCIAL_YEARS.map((fy) => (
                <option key={fy} value={fy}>
                  FY {fy} {fy === '2025-26' ? '(1961 Act Forms)' : '(2025 Act Forms)'}
                </option>
              ))}
            </select>

            <Badge variant={sseStatus === 'live' ? 'low' : 'medium'} className="gap-1.5">
              <Radio className="h-3 w-3" />
              {sseStatus === 'live' ? 'Live Queue Connected' : 'Reconnecting'}
            </Badge>
          </div>

          <div className="flex items-center gap-3">
            <div className="text-right">
              <div className="text-sm font-medium leading-tight">{session.user.full_name}</div>
              <div className="text-xs text-slate-500">{session.user.email}</div>
            </div>
            <Badge variant="default" className="uppercase">
              {session.user.role}
            </Badge>
            <Button variant="ghost" size="sm" onClick={() => void logout()} aria-label="Sign out">
              <LogOut className="h-4 w-4" />
            </Button>
          </div>
        </header>

        <main className="flex-1 p-6 overflow-y-auto">{children}</main>
      </div>
    </div>
  );
}

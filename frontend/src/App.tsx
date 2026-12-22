import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { AuthProvider, useAuth } from '@/features/auth/AuthContext';
import { LoginPage } from '@/features/auth/LoginPage';
import { AppShell } from '@/components/layout/AppShell';
import { WorkspaceHome } from '@/features/foundation/WorkspaceHome';
import { CompaniesPage } from '@/features/onboarding/CompaniesPage';
import { OnboardingWizard } from '@/features/onboarding/OnboardingWizard';
import { CompanyDetailPage } from '@/features/onboarding/CompanyDetailPage';
import { TallyFormsPage } from '@/features/tally/TallyFormsPage';
import { ClientOverviewPage } from '@/features/review/ClientOverviewPage';
import { ReviewQueuePage } from '@/features/review/ReviewQueuePage';
import { FormDetailPage } from '@/features/review/FormDetailPage';
import { AuditLogPage } from '@/features/admin/AuditLogPage';

const queryClient = new QueryClient();

function AppRoutes() {
  const { session, isLoading } = useAuth();

  if (isLoading) {
    return (
      <div className="min-h-screen flex items-center justify-center text-sm text-slate-500">
        Loading CA Compliance workspace...
      </div>
    );
  }

  if (!session) {
    return <LoginPage />;
  }

  return (
    <AppShell>
      <Routes>
        <Route path="/" element={<ClientOverviewPage />} />
        <Route path="/review-queue" element={<ReviewQueuePage />} />
        <Route path="/forms/:preparedFormId" element={<FormDetailPage />} />
        <Route path="/companies" element={<CompaniesPage />} />
        <Route path="/companies/new" element={<OnboardingWizard />} />
        <Route path="/companies/:companyId" element={<CompanyDetailPage />} />
        <Route path="/tally-forms" element={<TallyFormsPage />} />
        <Route path="/reports" element={<WorkspaceHome sectionTitle="Reporting Dashboards" />} />
        <Route path="/admin" element={<AuditLogPage />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </AppShell>
  );
}

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <AuthProvider>
        <BrowserRouter>
          <AppRoutes />
        </BrowserRouter>
      </AuthProvider>
    </QueryClientProvider>
  );
}

export default App;

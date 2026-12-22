import React, { createContext, useContext, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type SessionInfo } from '@/api/client';
import { type FinancialYear } from '@/lib/format';

interface AuthContextValue {
  session: SessionInfo | null;
  isLoading: boolean;
  financialYear: FinancialYear;
  setFinancialYear: (fy: FinancialYear) => void;
  login: (email: string, password: string) => Promise<void>;
  logout: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const queryClient = useQueryClient();
  const [financialYear, setFinancialYear] = useState<FinancialYear>('2026-27');

  const { data, isLoading } = useQuery({
    queryKey: ['auth', 'me'],
    queryFn: async () => {
      try {
        return await api.getMe();
      } catch {
        return null;
      }
    },
    retry: false,
    staleTime: 60_000,
  });

  const login = async (email: string, password: string) => {
    await api.login(email, password);
    await queryClient.invalidateQueries({ queryKey: ['auth', 'me'] });
  };

  const logout = async () => {
    await api.logout();
    queryClient.setQueryData(['auth', 'me'], null);
    queryClient.clear();
  };

  return (
    <AuthContext.Provider
      value={{
        session: data ?? null,
        isLoading,
        financialYear,
        setFinancialYear,
        login,
        logout,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) {
    throw new Error('useAuth must be used inside AuthProvider');
  }
  return ctx;
}

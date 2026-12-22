export type UserRole = 'admin' | 'ca' | 'manager' | 'trainee';

export interface Principal {
  user_id: string;
  email: string;
  full_name: string;
  role: UserRole;
}

export interface Permissions {
  can_approve_form: boolean;
  can_approve_tally_push: boolean;
  can_manage_users: boolean;
  can_review_and_query: boolean;
}

export interface SessionInfo {
  user: Principal;
  app_mode: 'offline' | 'web';
  llm_provider: string;
  permissions: Permissions;
}

export interface ApiProblem {
  type: string;
  title: string;
  status: number;
  detail: string;
  request_id?: string;
}

export class ApiError extends Error {
  status: number;
  problem?: ApiProblem;

  constructor(status: number, message: string, problem?: ApiProblem) {
    super(message);
    this.status = status;
    this.problem = problem;
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  });

  if (res.status === 204) {
    return undefined as T;
  }

  const contentType = res.headers.get('content-type') ?? '';
  const body = contentType.includes('json') ? await res.json() : await res.text();

  if (!res.ok) {
    const problem = typeof body === 'object' ? (body as ApiProblem) : undefined;
    throw new ApiError(res.status, problem?.detail ?? `Request failed (${res.status})`, problem);
  }
  return body as T;
}

export const api = {
  getMe: () => request<SessionInfo>('/api/v1/auth/me'),
  login: (email: string, password: string) =>
    request<{ token: string; user: Principal; app_mode: 'offline' | 'web'; llm_provider: string }>(
      '/api/v1/auth/login',
      {
        method: 'POST',
        body: JSON.stringify({ email, password }),
      },
    ),
  logout: () => request<void>('/api/v1/auth/logout', { method: 'POST' }),
  listUsers: () => request<{ users: Principal[] }>('/api/v1/users'),
  verifyCAAuthority: () =>
    request<{ approved_authority: boolean }>('/api/v1/ca/verify-approval-authority', {
      method: 'POST',
    }),
};

import type {
  AdminModelEntry,
  AdminOverviewResponse,
  APIToken,
  AuditLogEntry,
  CreateTokenPayload,
  InviteCode,
  PortalSettings,
  PublicInfo,
  RegistrationMode,
  Session,
  UpdateTokenPayload,
  UsageDailyPoint,
  UsageEvent,
  UsageModelPoint,
  UsageQueryParams,
  UsageSummaryResponse,
  User,
  UserRole,
  UserStatus,
} from './types';

export class ApiError extends Error {
  status: number;
  code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

const API_BASE = '/access/api/v1';

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const method = (init.method ?? 'GET').toUpperCase();
  const headers = new Headers(init.headers);

  if (method !== 'GET' && method !== 'HEAD') {
    headers.set('X-Access-Portal', '1');
    if (init.body !== undefined && !headers.has('Content-Type')) {
      headers.set('Content-Type', 'application/json');
    }
  }

  const res = await fetch(`${API_BASE}${path}`, {
    ...init,
    method,
    headers,
    credentials: 'same-origin',
  });

  const text = await res.text();
  let data: Record<string, unknown> = {};
  if (text) {
    try {
      data = JSON.parse(text) as Record<string, unknown>;
    } catch {
      data = {};
    }
  }

  if (!res.ok) {
    const code = typeof data.error === 'string' ? data.error : `http_${res.status}`;
    const message =
      typeof data.message === 'string' && data.message.trim() !== ''
        ? data.message
        : res.statusText || `Request failed (${res.status})`;
    throw new ApiError(res.status, code, message);
  }

  return data as T;
}

function buildQuery(params: Record<string, string | number | undefined>): string {
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== '' && v !== null) {
      sp.set(k, String(v));
    }
  }
  const q = sp.toString();
  return q ? `?${q}` : '';
}

export const api = {
  getPublicInfo(): Promise<PublicInfo> {
    return request<PublicInfo>('/public/info');
  },

  register(body: {
    username: string;
    email: string;
    password: string;
    invite_code?: string;
  }): Promise<{ user: User; api_token?: string }> {
    return request('/auth/register', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  login(body: {
    identifier: string;
    password: string;
  }): Promise<{ user: User; expires_at: string }> {
    return request('/auth/login', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  logout(): Promise<{ ok: boolean }> {
    return request('/auth/logout', { method: 'POST' });
  },

  logoutAll(): Promise<{ ok: boolean }> {
    return request('/auth/logout-all', { method: 'POST' });
  },

  getMe(): Promise<{ user: User }> {
    return request('/me');
  },

  patchMe(body: { display_name?: string }): Promise<{ user: User }> {
    return request('/me', {
      method: 'PATCH',
      body: JSON.stringify(body),
    });
  },

  changePassword(body: {
    current_password: string;
    new_password: string;
  }): Promise<{ ok: boolean }> {
    return request('/me/password', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  listMySessions(): Promise<{ sessions: Session[]; total: number }> {
    return request('/me/sessions');
  },

  listTokens(): Promise<{ tokens: APIToken[]; total: number }> {
    return request('/tokens');
  },

  createToken(body: CreateTokenPayload): Promise<{ token: APIToken; raw_token: string }> {
    return request('/tokens', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  rotateToken(id: string): Promise<{ token: APIToken; raw_token: string }> {
    return request(`/tokens/${encodeURIComponent(id)}/rotate`, {
      method: 'POST',
    });
  },

  updateToken(id: string, body: UpdateTokenPayload): Promise<{ token: APIToken }> {
    return request(`/tokens/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    });
  },

  deleteToken(id: string): Promise<{ ok: boolean }> {
    return request(`/tokens/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  getUsageSummary(params: UsageQueryParams = {}): Promise<UsageSummaryResponse> {
    return request(`/usage/summary${buildQuery({ ...params })}`);
  },

  getUsageSeries(params: UsageQueryParams = {}): Promise<{ series: UsageDailyPoint[] }> {
    return request(`/usage/series${buildQuery({ ...params })}`);
  },

  getUsageModels(params: UsageQueryParams = {}): Promise<{ models: UsageModelPoint[] }> {
    return request(`/usage/models${buildQuery({ ...params })}`);
  },

  getUsageEvents(
    params: UsageQueryParams = {},
  ): Promise<{ events: UsageEvent[]; total: number; limit: number; offset: number }> {
    return request(`/usage/events${buildQuery({ ...params })}`);
  },

  getUserExportUrl(format: 'csv' | 'json', params: UsageQueryParams = {}): string {
    return `${API_BASE}/usage/export${buildQuery({ format, ...params })}`;
  },

  // Admin endpoints
  adminGetOverview(): Promise<AdminOverviewResponse> {
    return request('/admin/overview');
  },

  adminGetUsageSeries(
    period?: string,
    userId?: string,
    tokenId?: string,
  ): Promise<{ series: UsageDailyPoint[] }> {
    return request(
      `/admin/usage/series${buildQuery({ period, user_id: userId, token_id: tokenId })}`,
    );
  },

  adminGetUsageModels(
    period?: string,
    userId?: string,
    tokenId?: string,
  ): Promise<{ models: UsageModelPoint[] }> {
    return request(
      `/admin/usage/models${buildQuery({ period, user_id: userId, token_id: tokenId })}`,
    );
  },

  adminGetModels(): Promise<{ models: AdminModelEntry[]; total?: number }> {
    return request('/admin/models');
  },

  adminListUsers(params: {
    limit?: number;
    offset?: number;
  } = {}): Promise<{ users: User[]; total: number; limit: number; offset: number }> {
    return request(`/admin/users${buildQuery(params)}`);
  },

  adminCreateUser(body: {
    username: string;
    email: string;
    password: string;
    role?: UserRole;
    status?: UserStatus;
    max_tokens?: number;
    daily_token_limit?: number;
    weekly_token_limit?: number;
    monthly_token_limit?: number;
  }): Promise<{ user: User }> {
    return request('/admin/users', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  adminUpdateUser(
    id: string,
    body: {
      role?: UserRole;
      status?: UserStatus;
      max_tokens?: number;
      daily_token_limit?: number;
      weekly_token_limit?: number;
      monthly_token_limit?: number;
      allowed_models?: string[];
    },
  ): Promise<{ user: User }> {
    return request(`/admin/users/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    });
  },

  adminDeleteUser(id: string): Promise<{ ok: boolean }> {
    return request(`/admin/users/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  adminListTokens(params: {
    user_id?: string;
    limit?: number;
    offset?: number;
  } = {}): Promise<{ tokens: APIToken[]; total: number; limit: number; offset: number }> {
    return request(`/admin/tokens${buildQuery(params)}`);
  },

  adminCreateUserToken(
    userId: string,
    body: CreateTokenPayload,
  ): Promise<{ token: APIToken; raw_token: string }> {
    return request(`/admin/users/${encodeURIComponent(userId)}/tokens`, {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  adminUpdateToken(id: string, body: UpdateTokenPayload): Promise<{ token: APIToken }> {
    return request(`/admin/tokens/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(body),
    });
  },

  adminRotateToken(id: string): Promise<{ token: APIToken; raw_token: string }> {
    return request(`/admin/tokens/${encodeURIComponent(id)}/rotate`, {
      method: 'POST',
    });
  },

  adminDeleteToken(id: string): Promise<{ ok: boolean }> {
    return request(`/admin/tokens/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    });
  },

  adminListInvites(params: {
    limit?: number;
    offset?: number;
  } = {}): Promise<{ invites: InviteCode[]; total: number; limit: number; offset: number }> {
    return request(`/admin/invites${buildQuery(params)}`);
  },

  adminCreateInvite(body: {
    max_uses: number;
    expires_at?: string | null;
    note?: string;
  }): Promise<{ invite: InviteCode }> {
    return request('/admin/invites', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  },

  adminDeleteInvite(codeOrId: string): Promise<{ ok: boolean }> {
    return request(`/admin/invites/${encodeURIComponent(codeOrId)}`, {
      method: 'DELETE',
    });
  },

  adminGetSettings(): Promise<{ settings: PortalSettings }> {
    return request('/admin/settings');
  },

  adminUpdateSettings(body: {
    registration_mode?: RegistrationMode;
    default_user_max_tokens?: number;
    default_daily_token_limit?: number;
    timezone?: string;
  }): Promise<{ settings: PortalSettings }> {
    return request('/admin/settings', {
      method: 'PATCH',
      body: JSON.stringify(body),
    });
  },

  adminListAuditLogs(params: {
    limit?: number;
    offset?: number;
  } = {}): Promise<{
    audit_logs: AuditLogEntry[];
    total: number;
    limit: number;
    offset: number;
  }> {
    return request(`/admin/audit-logs${buildQuery(params)}`);
  },

  getAdminExportUrl(format: 'csv' | 'json', params: UsageQueryParams = {}): string {
    return `${API_BASE}/admin/usage/export${buildQuery({ format, ...params })}`;
  },
};

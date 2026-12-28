export type UserRole = 'admin' | 'member';
export type UserStatus = 'active' | 'pending' | 'suspended';
export type RegistrationMode = 'open' | 'approval_required' | 'invite_only';

export interface User {
  id: string;
  username: string;
  display_name?: string;
  email: string;
  role: UserRole;
  status: UserStatus;
  max_tokens: number;
  daily_token_limit: number;
  weekly_token_limit: number;
  monthly_token_limit: number;
  allowed_models: string[] | null;
  created_at: string;
  updated_at: string;
}

export interface APIToken {
  id: string;
  user_id: string;
  name: string;
  token_prefix: string;
  disabled: boolean;
  revoked_at?: string | null;
  expires_at?: string | null;
  daily_token_limit: number;
  weekly_token_limit: number;
  monthly_token_limit: number;
  daily_request_limit: number;
  rpm_limit: number;
  allowed_models: string[] | null;
  allowed_ips: string[] | null;
  last_used_at?: string | null;
  created_at: string;
  updated_at: string;
}

export interface Session {
  id: string;
  user_id: string;
  user_agent: string;
  ip_address: string;
  expires_at: string;
  created_at: string;
}

export interface InviteCode {
  id: string;
  code: string;
  created_by: string;
  max_uses: number;
  used_count: number;
  expires_at?: string | null;
  disabled: boolean;
  note: string;
  created_at: string;
}

export interface PortalSettings {
  registration_mode: RegistrationMode;
  default_user_max_tokens: number;
  default_daily_token_limit: number;
  timezone?: string;
  updated_at: string;
}

export interface PublicInfo {
  registration_mode: RegistrationMode;
  default_user_max_tokens: number;
  default_daily_token_limit: number;
  base_url: string;
  timezone: string;
  has_users?: boolean;
}

export interface UsageTotals {
  requests: number;
  failed_requests: number;
  input_tokens: number;
  output_tokens: number;
  reasoning_tokens: number;
  cached_tokens: number;
  total_tokens: number;
  uncached_input_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
  non_reasoning_output_tokens?: number;
  unclassified_tokens?: number;
}

export interface UsageDailyPoint extends UsageTotals {
  date: string;
}

export interface UsageModelPoint extends UsageTotals {
  model: string;
}

export interface UsageEvent {
  request_id: string;
  trace_id: string;
  token_id: string;
  user_id: string;
  provider: string;
  executor_type: string;
  model: string;
  alias: string;
  stream: boolean;
  failed: boolean;
  status_code: number;
  input_tokens: number;
  output_tokens: number;
  reasoning_tokens: number;
  cached_tokens: number;
  cache_read_tokens: number;
  cache_creation_tokens: number;
  total_tokens: number;
  latency_ms: number;
  ttft_ms: number;
  requested_at: string;
  local_date: string;
}

export interface UsageSummaryResponse {
  today: UsageTotals;
  week: UsageTotals;
  month: UsageTotals;
}

export interface AdminOverviewResponse {
  users_total: number;
  tokens_total: number;
  settings: PortalSettings;
  usage: UsageSummaryResponse;
}

export interface AdminModelEntry {
  id: string;
  type: string;
  owned_by: string;
  display_name?: string;
}

export interface AuditLogEntry {
  id: string;
  actor_id: string;
  actor_name: string;
  action: string;
  target_type: string;
  target_id: string;
  ip_address: string;
  detail?: string;
  created_at: string;
}

export interface CreateTokenPayload {
  name: string;
  expires_at?: string | null;
  daily_token_limit?: number;
  weekly_token_limit?: number;
  monthly_token_limit?: number;
  daily_request_limit?: number;
  rpm_limit?: number;
  allowed_models?: string[];
  allowed_ips?: string[];
}

export interface UpdateTokenPayload {
  name?: string;
  disabled?: boolean;
  revoked?: boolean;
  expires_at?: string | null;
  clear_expires_at?: boolean;
  daily_token_limit?: number;
  weekly_token_limit?: number;
  monthly_token_limit?: number;
  daily_request_limit?: number;
  rpm_limit?: number;
  allowed_models?: string[];
  allowed_ips?: string[];
}

export interface UsageQueryParams {
  user_id?: string;
  token_id?: string;
  model?: string;
  from?: string;
  to?: string;
  tz?: string;
  limit?: number;
  offset?: number;
}

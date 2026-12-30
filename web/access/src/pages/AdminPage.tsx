import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Check,
  Copy,
  Download,
  KeyRound,
  Plus,
  RefreshCw,
  Search,
  Settings,
  ShieldBan,
  Ticket,
  Trash2,
  UserPlus,
  Users,
  X,
} from 'lucide-react';
import { api, ApiError } from '../api';
import { useAuth } from '../auth';
import { UsageCharts } from '../components/UsageCharts';
import { useI18n } from '../i18n';
import type {
  AdminModelEntry,
  AdminOverviewResponse,
  APIToken,
  AuditLogEntry,
  InviteCode,
  PortalSettings,
  RegistrationMode,
  UsageDailyPoint,
  UsageModelPoint,
  User,
  UserRole,
  UserStatus,
} from '../types';
import { formatCompact, formatDateTime, formatNumber, getTokenStatus, type SeriesPeriod } from '../utils/format';

type AdminTab = 'overview' | 'users' | 'invites' | 'settings' | 'audit';

export function AdminPage() {
  const { setOneTimeToken, publicInfo } = useAuth();
  const { t } = useI18n();
  const [tab, setTab] = useState<AdminTab>('overview');
  const [error, setError] = useState<string | null>(null);

  // Overview state
  const [overview, setOverview] = useState<AdminOverviewResponse | null>(null);
  const [series, setSeries] = useState<UsageDailyPoint[]>([]);
  const [models, setModels] = useState<UsageModelPoint[]>([]);
  const [period, setPeriod] = useState<SeriesPeriod>('daily');

  // Users & Tokens state
  const [users, setUsers] = useState<User[]>([]);
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [adminModels, setAdminModels] = useState<AdminModelEntry[]>([]);
  const [userSearch, setUserSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | UserStatus>('all');
  const [roleFilter, setRoleFilter] = useState<'all' | UserRole>('all');

  // Modals
  const [showCreateUser, setShowCreateUser] = useState(false);
  const [editingUser, setEditingUser] = useState<User | null>(null);
  const [editingToken, setEditingToken] = useState<APIToken | null>(null);
  const [creatingTokenForUser, setCreatingTokenForUser] = useState<User | null>(null);

  // Invites
  const [invites, setInvites] = useState<InviteCode[]>([]);
  const [inviteMaxUses, setInviteMaxUses] = useState('1');
  const [inviteExpires, setInviteExpires] = useState('');
  const [inviteNote, setInviteNote] = useState('');
  const [copiedCode, setCopiedCode] = useState<string | null>(null);

  // Settings
  const [settings, setSettings] = useState<PortalSettings | null>(null);
  const [regMode, setRegMode] = useState<RegistrationMode>('open');
  const [defMaxTokens, setDefMaxTokens] = useState('3');
  const [defDailyLimit, setDefDailyLimit] = useState('0');
  const [timezonePref, setTimezonePref] = useState(publicInfo?.timezone || 'Asia/Ho_Chi_Minh');
  const [settingsSaved, setSettingsSaved] = useState(false);

  // Audit logs
  const [auditLogs, setAuditLogs] = useState<AuditLogEntry[]>([]);
  const [auditTotal, setAuditTotal] = useState(0);
  const [auditOffset, setAuditOffset] = useState(0);

  const loadAll = useCallback(async () => {
    try {
      const [ov, ser, mod, usrRes, tokRes, modList, invRes, setRes, audRes] = await Promise.all([
        api.adminGetOverview(),
        api.adminGetUsageSeries(),
        api.adminGetUsageModels(),
        api.adminListUsers({ limit: 200, offset: 0 }),
        api.adminListTokens({ limit: 200, offset: 0 }),
        api.adminGetModels(),
        api.adminListInvites({ limit: 100, offset: 0 }),
        api.adminGetSettings(),
        api.adminListAuditLogs({ limit: 50, offset: auditOffset }),
      ]);
      setOverview(ov);
      setSeries(ser.series);
      setModels(mod.models);
      setUsers(usrRes.users);
      setTokens(tokRes.tokens);
      setAdminModels(modList.models);
      setInvites(invRes.invites);
      setSettings(setRes.settings);
      setRegMode(setRes.settings.registration_mode);
      setDefMaxTokens(String(setRes.settings.default_user_max_tokens));
      setDefDailyLimit(String(setRes.settings.default_daily_token_limit));
      if (setRes.settings.timezone) {
        setTimezonePref(setRes.settings.timezone);
      }
      setAuditLogs(audRes.audit_logs);
      setAuditTotal(audRes.total);
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  }, [auditOffset]);

  useEffect(() => {
    loadAll();
  }, [loadAll]);

  const filteredUsers = useMemo(() => {
    const q = userSearch.trim().toLowerCase();
    return users.filter((u) => {
      if (statusFilter !== 'all' && u.status !== statusFilter) return false;
      if (roleFilter !== 'all' && u.role !== roleFilter) return false;
      if (q && !u.username.toLowerCase().includes(q) && !u.email.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [users, userSearch, statusFilter, roleFilter]);

  const tokensByUser = useMemo(() => {
    const map = new Map<string, APIToken[]>();
    for (const tok of tokens) {
      const list = map.get(tok.user_id) ?? [];
      list.push(tok);
      map.set(tok.user_id, list);
    }
    return map;
  }, [tokens]);

  const handleQuickStatus = async (u: User, status: UserStatus) => {
    setError(null);
    try {
      await api.adminUpdateUser(u.id, { status });
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleDeleteUser = async (u: User) => {
    if (!window.confirm(t('confirmDelete'))) return;
    setError(null);
    try {
      await api.adminDeleteUser(u.id);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleRotateToken = async (tok: APIToken) => {
    if (!window.confirm(t('confirmRotate'))) return;
    setError(null);
    try {
      const res = await api.adminRotateToken(tok.id);
      setOneTimeToken(res.raw_token);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleDeleteToken = async (tok: APIToken) => {
    if (!window.confirm(t('confirmDelete'))) return;
    setError(null);
    try {
      await api.adminDeleteToken(tok.id);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleCreateInvite = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    try {
      await api.adminCreateInvite({
        max_uses: Number(inviteMaxUses) || 1,
        expires_at: inviteExpires ? new Date(inviteExpires).toISOString() : undefined,
        note: inviteNote.trim(),
      });
      setInviteNote('');
      setInviteExpires('');
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleDeleteInvite = async (inv: InviteCode) => {
    if (!window.confirm(t('confirmDelete'))) return;
    setError(null);
    try {
      await api.adminDeleteInvite(inv.id);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleSaveSettings = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    setSettingsSaved(false);
    try {
      await api.adminUpdateSettings({
        registration_mode: regMode,
        default_user_max_tokens: Number(defMaxTokens) || 1,
        default_daily_token_limit: Number(defDailyLimit) || 0,
        timezone: timezonePref,
      });
      setSettingsSaved(true);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const tabs: { id: AdminTab; label: string }[] = [
    { id: 'overview', label: t('adminOverview') },
    { id: 'users', label: t('adminUsersTokens') },
    { id: 'invites', label: t('adminInvites') },
    { id: 'settings', label: t('adminSettings') },
    { id: 'audit', label: t('adminAuditExport') },
  ];

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t('navAdmin')}</h1>
        <div className="flex flex-wrap gap-1 rounded-xl border border-slate-200 bg-white p-1 dark:border-slate-800 dark:bg-slate-900">
          {tabs.map((item) => (
            <button
              key={item.id}
              type="button"
              onClick={() => setTab(item.id)}
              className={`rounded-lg px-3 py-1.5 text-xs font-semibold transition-colors ${
                tab === item.id
                  ? 'bg-indigo-600 text-white'
                  : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-white'
              }`}
            >
              {item.label}
            </button>
          ))}
        </div>
      </div>

      {error && (
        <div className="rounded-xl border border-rose-200 bg-rose-50 px-4 py-3 text-xs font-medium text-rose-700 dark:border-rose-900/60 dark:bg-rose-950/40 dark:text-rose-300">
          {error}
        </div>
      )}

      {tab === 'overview' && (
        <div className="space-y-6">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
              <div className="flex items-center justify-between text-xs text-slate-500">
                <span>{t('totalUsers')}</span>
                <Users className="h-4 w-4 text-indigo-500" />
              </div>
              <div className="mt-2 text-2xl font-bold">{formatNumber(overview?.users_total)}</div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
              <div className="flex items-center justify-between text-xs text-slate-500">
                <span>{t('totalTokensCount')}</span>
                <KeyRound className="h-4 w-4 text-emerald-500" />
              </div>
              <div className="mt-2 text-2xl font-bold">{formatNumber(overview?.tokens_total)}</div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
              <div className="text-xs text-slate-500">{t('todayTokens')}</div>
              <div className="mt-2 text-2xl font-bold">
                {formatCompact(overview?.usage.today.total_tokens)}
              </div>
              <div className="mt-0.5 text-xs text-slate-500">
                {formatNumber(overview?.usage.today.requests)} requests
              </div>
            </div>
            <div className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
              <div className="text-xs text-slate-500">{t('monthTokens')}</div>
              <div className="mt-2 text-2xl font-bold">
                {formatCompact(overview?.usage.month.total_tokens)}
              </div>
              <div className="mt-0.5 text-xs text-slate-500">
                {formatNumber(overview?.usage.month.requests)} requests
              </div>
            </div>
          </div>

          <UsageCharts series={series} period={period} onPeriodChange={setPeriod} />

          <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
            <div className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
              <h2 className="mb-3 text-sm font-semibold">Users Leaderboard / Accounts</h2>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-slate-500 dark:border-slate-800">
                      <th className="py-2 pr-3">User</th>
                      <th className="py-2 pr-3">Role</th>
                      <th className="py-2 pr-3">Status</th>
                      <th className="py-2">Tokens</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800/60">
                    {users.slice(0, 10).map((u) => (
                      <tr key={u.id}>
                        <td className="py-2 pr-3 font-medium">{u.username}</td>
                        <td className="py-2 pr-3 uppercase text-slate-500">{u.role}</td>
                        <td className="py-2 pr-3">{u.status}</td>
                        <td className="py-2">{(tokensByUser.get(u.id) ?? []).length}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>

            <div className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
              <h2 className="mb-3 text-sm font-semibold">{t('modelBreakdown')}</h2>
              <div className="overflow-x-auto">
                <table className="w-full text-left text-xs">
                  <thead>
                    <tr className="border-b border-slate-200 text-slate-500 dark:border-slate-800">
                      <th className="py-2 pr-3">{t('modelCol')}</th>
                      <th className="py-2 pr-3">{t('requestsCol')}</th>
                      <th className="py-2">{t('totalCol')}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800/60">
                    {models.length === 0 ? (
                      <tr>
                        <td colSpan={3} className="py-4 text-center text-slate-400">
                          {t('noData')}
                        </td>
                      </tr>
                    ) : (
                      models.slice(0, 10).map((m) => (
                        <tr key={m.model}>
                          <td className="py-2 pr-3 font-mono">{m.model}</td>
                          <td className="py-2 pr-3">{formatNumber(m.requests)}</td>
                          <td className="py-2 font-semibold">{formatCompact(m.total_tokens)}</td>
                        </tr>
                      ))
                    )}
                  </tbody>
                </table>
              </div>
            </div>
          </div>
        </div>
      )}

      {tab === 'users' && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative">
                <Search className="absolute top-2.5 left-3 h-3.5 w-3.5 text-slate-400" />
                <input
                  type="text"
                  value={userSearch}
                  onChange={(e) => setUserSearch(e.target.value)}
                  placeholder={t('searchUsers')}
                  className="rounded-xl border border-slate-200 bg-white py-2 pr-3 pl-8 text-xs dark:border-slate-700 dark:bg-slate-950"
                />
              </div>
              <select
                value={statusFilter}
                onChange={(e) => setStatusFilter(e.target.value as 'all' | UserStatus)}
                className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
              >
                <option value="all">Status: {t('statusAll')}</option>
                <option value="active">{t('statusActive')}</option>
                <option value="pending">{t('statusPending')}</option>
                <option value="suspended">{t('statusSuspended')}</option>
              </select>
              <select
                value={roleFilter}
                onChange={(e) => setRoleFilter(e.target.value as 'all' | UserRole)}
                className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
              >
                <option value="all">Role: {t('statusAll')}</option>
                <option value="admin">Admin</option>
                <option value="member">Member</option>
              </select>
            </div>

            <button
              type="button"
              onClick={() => setShowCreateUser(true)}
              className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 py-2 text-xs font-semibold text-white hover:bg-indigo-700"
            >
              <UserPlus className="h-3.5 w-3.5" />
              {t('createUser')}
            </button>
          </div>

          <div className="space-y-3">
            {filteredUsers.map((u) => {
              const userTokens = tokensByUser.get(u.id) ?? [];
              return (
                <div
                  key={u.id}
                  className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900"
                >
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                      <div className="flex items-center gap-2">
                        <span className="font-semibold text-slate-900 dark:text-white">
                          {u.username}
                        </span>
                        <span className="rounded bg-indigo-50 px-1.5 py-0.5 text-[10px] font-semibold uppercase text-indigo-700 dark:bg-indigo-950 dark:text-indigo-300">
                          {u.role}
                        </span>
                        <span
                          className={`rounded px-1.5 py-0.5 text-[10px] font-semibold uppercase ${
                            u.status === 'active'
                              ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300'
                              : u.status === 'pending'
                                ? 'bg-amber-50 text-amber-700 dark:bg-amber-950 dark:text-amber-300'
                                : 'bg-rose-50 text-rose-700 dark:bg-rose-950 dark:text-rose-300'
                          }`}
                        >
                          {u.status}
                        </span>
                      </div>
                      <div className="mt-0.5 text-xs text-slate-500">{u.email}</div>
                      <div className="mt-1 text-[11px] text-slate-400">
                        Max tokens: {u.max_tokens} | Daily limit:{' '}
                        {u.daily_token_limit > 0 ? formatCompact(u.daily_token_limit) : '∞'}
                      </div>
                    </div>

                    <div className="flex flex-wrap gap-1.5">
                      {u.status === 'pending' && (
                        <button
                          type="button"
                          onClick={() => handleQuickStatus(u, 'active')}
                          className="rounded-lg bg-emerald-600 px-2.5 py-1 text-xs font-medium text-white hover:bg-emerald-700"
                        >
                          {t('approve')}
                        </button>
                      )}
                      {u.status === 'active' ? (
                        <button
                          type="button"
                          onClick={() => handleQuickStatus(u, 'suspended')}
                          className="rounded-lg border border-amber-200 px-2.5 py-1 text-xs font-medium text-amber-700 hover:bg-amber-50 dark:border-amber-900 dark:text-amber-300"
                        >
                          {t('suspend')}
                        </button>
                      ) : (
                        <button
                          type="button"
                          onClick={() => handleQuickStatus(u, 'active')}
                          className="rounded-lg border border-emerald-200 px-2.5 py-1 text-xs font-medium text-emerald-700 hover:bg-emerald-50 dark:border-emerald-900 dark:text-emerald-300"
                        >
                          {t('activate')}
                        </button>
                      )}
                      <button
                        type="button"
                        onClick={() => setEditingUser(u)}
                        className="rounded-lg border border-slate-200 px-2.5 py-1 text-xs font-medium hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
                      >
                        {t('edit')}
                      </button>
                      <button
                        type="button"
                        onClick={() => setCreatingTokenForUser(u)}
                        className="inline-flex items-center gap-1 rounded-lg border border-indigo-200 px-2.5 py-1 text-xs font-medium text-indigo-700 hover:bg-indigo-50 dark:border-indigo-900 dark:text-indigo-300"
                      >
                        <Plus className="h-3 w-3" /> Token
                      </button>
                      <button
                        type="button"
                        onClick={() => handleDeleteUser(u)}
                        className="rounded-lg border border-rose-200 px-2.5 py-1 text-xs font-medium text-rose-600 hover:bg-rose-50 dark:border-rose-900 dark:text-rose-400"
                      >
                        {t('delete')}
                      </button>
                    </div>
                  </div>

                  {userTokens.length > 0 && (
                    <div className="mt-4 space-y-2 border-t border-slate-100 pt-3 dark:border-slate-800">
                      {userTokens.map((tok) => {
                        const st = getTokenStatus(tok);
                        return (
                          <div
                            key={tok.id}
                            className="flex flex-wrap items-center justify-between gap-2 rounded-xl bg-slate-50 px-3 py-2 text-xs dark:bg-slate-950"
                          >
                            <div>
                              <span className="font-semibold">{tok.name}</span>{' '}
                              <code className="text-slate-500">{tok.token_prefix}…</code>{' '}
                              <span className="ml-1 rounded bg-slate-200 px-1.5 py-0.5 text-[10px] uppercase dark:bg-slate-800">
                                {st}
                              </span>
                              <div className="mt-0.5 text-[11px] text-slate-500">
                                Daily: {tok.daily_token_limit > 0 ? formatCompact(tok.daily_token_limit) : '∞'} |
                                RPM: {tok.rpm_limit > 0 ? tok.rpm_limit : '∞'} | Models:{' '}
                                {tok.allowed_models?.length ? tok.allowed_models.join(', ') : 'All'}
                              </div>
                            </div>
                            <div className="flex flex-wrap gap-1.5">
                              <button
                                type="button"
                                onClick={() => setEditingToken(tok)}
                                className="rounded-lg border border-slate-200 bg-white px-2 py-1 font-medium hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-900"
                              >
                                {t('edit')}
                              </button>
                              <button
                                type="button"
                                onClick={() => handleRotateToken(tok)}
                                className="inline-flex items-center gap-1 rounded-lg border border-slate-200 bg-white px-2 py-1 font-medium hover:bg-slate-100 dark:border-slate-700 dark:bg-slate-900"
                              >
                                <RefreshCw className="h-3 w-3" />
                                {t('rotate')}
                              </button>
                              <button
                                type="button"
                                onClick={() => handleDeleteToken(tok)}
                                className="inline-flex items-center gap-1 rounded-lg border border-rose-200 bg-white px-2 py-1 font-medium text-rose-600 hover:bg-rose-50 dark:border-rose-900 dark:bg-slate-900"
                              >
                                <Trash2 className="h-3 w-3" />
                              </button>
                            </div>
                          </div>
                        );
                      })}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}

      {tab === 'invites' && (
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-3">
          <form
            onSubmit={handleCreateInvite}
            className="space-y-4 rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900"
          >
            <div className="flex items-center gap-2">
              <Ticket className="h-4 w-4 text-indigo-500" />
              <h2 className="text-sm font-semibold">{t('createInvite')}</h2>
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium">{t('maxUses')}</label>
              <input
                type="number"
                min={1}
                value={inviteMaxUses}
                onChange={(e) => setInviteMaxUses(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium">{t('expiresAt')}</label>
              <input
                type="datetime-local"
                value={inviteExpires}
                onChange={(e) => setInviteExpires(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block text-xs font-medium">{t('note')}</label>
              <input
                type="text"
                value={inviteNote}
                onChange={(e) => setInviteNote(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <button
              type="submit"
              className="w-full rounded-xl bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-700"
            >
              {t('createInvite')}
            </button>
          </form>

          <div className="rounded-2xl border border-slate-200 bg-white p-5 lg:col-span-2 dark:border-slate-800 dark:bg-slate-900">
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500 dark:border-slate-800">
                    <th className="py-2 pr-3">Code</th>
                    <th className="py-2 pr-3">Usage</th>
                    <th className="py-2 pr-3">{t('expiresAt')}</th>
                    <th className="py-2 pr-3">{t('note')}</th>
                    <th className="py-2">Actions</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800/60">
                  {invites.length === 0 ? (
                    <tr>
                      <td colSpan={5} className="py-6 text-center text-slate-400">
                        {t('noData')}
                      </td>
                    </tr>
                  ) : (
                    invites.map((inv) => (
                      <tr key={inv.id}>
                        <td className="py-2.5 pr-3 font-mono font-semibold">{inv.code}</td>
                        <td className="py-2.5 pr-3">
                          {inv.used_count} / {inv.max_uses}
                        </td>
                        <td className="py-2.5 pr-3 text-slate-500">
                          {formatDateTime(inv.expires_at)}
                        </td>
                        <td className="py-2.5 pr-3 text-slate-500">{inv.note || '—'}</td>
                        <td className="flex items-center gap-2 py-2.5">
                          <button
                            type="button"
                            onClick={async () => {
                              await navigator.clipboard.writeText(inv.code);
                              setCopiedCode(inv.id);
                              setTimeout(() => setCopiedCode(null), 1500);
                            }}
                            className="rounded border border-slate-200 p-1 hover:bg-slate-50 dark:border-slate-700"
                          >
                            {copiedCode === inv.id ? (
                              <Check className="h-3.5 w-3.5 text-emerald-500" />
                            ) : (
                              <Copy className="h-3.5 w-3.5" />
                            )}
                          </button>
                          <button
                            type="button"
                            onClick={() => handleDeleteInvite(inv)}
                            className="rounded border border-rose-200 p-1 text-rose-600 hover:bg-rose-50 dark:border-rose-900"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </div>
        </div>
      )}

      {tab === 'settings' && (
        <form
          onSubmit={handleSaveSettings}
          className="max-w-xl space-y-4 rounded-2xl border border-slate-200 bg-white p-6 dark:border-slate-800 dark:bg-slate-900"
        >
          <div className="flex items-center gap-2">
            <Settings className="h-4 w-4 text-indigo-500" />
            <h2 className="text-sm font-semibold">{t('portalSettingsTitle')}</h2>
          </div>

          {settingsSaved && (
            <div className="rounded-xl bg-emerald-50 px-3 py-2 text-xs font-medium text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300">
              {t('profileUpdated')}
            </div>
          )}

          <div>
            <label className="mb-1 block text-xs font-medium">{t('registrationModeLabel')}</label>
            <select
              value={regMode}
              onChange={(e) => setRegMode(e.target.value as RegistrationMode)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
            >
              <option value="open">{t('regModeOpen')}</option>
              <option value="approval_required">{t('regModeApproval')}</option>
              <option value="invite_only">{t('regModeInvite')}</option>
            </select>
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium">{t('defaultMaxTokensLabel')}</label>
            <input
              type="number"
              min={1}
              value={defMaxTokens}
              onChange={(e) => setDefMaxTokens(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium">{t('defaultDailyLimitLabel')}</label>
            <input
              type="number"
              min={0}
              value={defDailyLimit}
              onChange={(e) => setDefDailyLimit(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
            />
          </div>

          <div>
            <label className="mb-1 block text-xs font-medium">{t('timezoneLabel')}</label>
            <select
              value={timezonePref}
              onChange={(e) => setTimezonePref(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
            >
              <option value="Asia/Ho_Chi_Minh">Asia/Ho_Chi_Minh</option>
              <option value="UTC">UTC</option>
              <option value="Asia/Tokyo">Asia/Tokyo</option>
              <option value="America/New_York">America/New_York</option>
              <option value="Europe/London">Europe/London</option>
            </select>
          </div>

          {settings && (
            <div className="text-[11px] text-slate-400">
              Updated: {formatDateTime(settings.updated_at)}
            </div>
          )}

          <button
            type="submit"
            className="rounded-xl bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-700"
          >
            {t('save')}
          </button>
        </form>
      )}

      {tab === 'audit' && (
        <div className="space-y-6">
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
            <h2 className="text-sm font-semibold">{t('globalExportTitle')}</h2>
            <div className="flex items-center gap-2">
              <a
                href={api.getAdminExportUrl('csv')}
                className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 px-3 py-2 text-xs font-semibold hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
              >
                <Download className="h-3.5 w-3.5" />
                {t('exportCsv')}
              </a>
              <a
                href={api.getAdminExportUrl('json')}
                className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 px-3 py-2 text-xs font-semibold hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
              >
                <Download className="h-3.5 w-3.5" />
                {t('exportJson')}
              </a>
            </div>
          </div>

          <div className="rounded-2xl border border-slate-200 bg-white p-5 dark:border-slate-800 dark:bg-slate-900">
            <h2 className="mb-4 text-sm font-semibold">{t('auditLogsTitle')}</h2>
            <div className="overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b border-slate-200 text-slate-500 dark:border-slate-800">
                    <th className="py-2 pr-3">Time</th>
                    <th className="py-2 pr-3">Actor</th>
                    <th className="py-2 pr-3">Action</th>
                    <th className="py-2 pr-3">Target</th>
                    <th className="py-2 pr-3">IP</th>
                    <th className="py-2">Detail</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800/60">
                  {auditLogs.length === 0 ? (
                    <tr>
                      <td colSpan={6} className="py-6 text-center text-slate-400">
                        {t('noData')}
                      </td>
                    </tr>
                  ) : (
                    auditLogs.map((log) => (
                      <tr key={log.id}>
                        <td className="whitespace-nowrap py-2 pr-3 text-slate-500">
                          {formatDateTime(log.created_at)}
                        </td>
                        <td className="py-2 pr-3 font-medium">{log.actor_name || log.actor_id}</td>
                        <td className="py-2 pr-3 font-mono text-indigo-600 dark:text-indigo-400">
                          {log.action}
                        </td>
                        <td className="py-2 pr-3">
                          {log.target_type}:{log.target_id}
                        </td>
                        <td className="py-2 pr-3 text-slate-500">{log.ip_address || '—'}</td>
                        <td className="py-2 text-slate-500">{log.detail || '—'}</td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
            <div className="mt-4 flex items-center justify-between text-xs text-slate-500">
              <span>Total: {auditTotal}</span>
              <div className="flex gap-2">
                <button
                  type="button"
                  disabled={auditOffset === 0}
                  onClick={() => setAuditOffset(Math.max(0, auditOffset - 50))}
                  className="rounded-lg border border-slate-200 px-3 py-1 disabled:opacity-40 dark:border-slate-700"
                >
                  {t('prevPage')}
                </button>
                <button
                  type="button"
                  disabled={auditOffset + 50 >= auditTotal}
                  onClick={() => setAuditOffset(auditOffset + 50)}
                  className="rounded-lg border border-slate-200 px-3 py-1 disabled:opacity-40 dark:border-slate-700"
                >
                  {t('nextPage')}
                </button>
              </div>
            </div>
          </div>
        </div>
      )}

      {showCreateUser && (
        <CreateUserModal
          onClose={() => setShowCreateUser(false)}
          onSaved={async () => {
            setShowCreateUser(false);
            await loadAll();
          }}
        />
      )}

      {editingUser && (
        <EditUserModal
          user={editingUser}
          onClose={() => setEditingUser(null)}
          onSaved={async () => {
            setEditingUser(null);
            await loadAll();
          }}
        />
      )}

      {editingToken && (
        <TokenPolicyModal
          token={editingToken}
          availableModels={adminModels}
          onClose={() => setEditingToken(null)}
          onSaved={async () => {
            setEditingToken(null);
            await loadAll();
          }}
          onRotated={(raw) => setOneTimeToken(raw)}
        />
      )}

      {creatingTokenForUser && (
        <AdminCreateTokenModal
          user={creatingTokenForUser}
          availableModels={adminModels}
          onClose={() => setCreatingTokenForUser(null)}
          onCreated={async (raw) => {
            setCreatingTokenForUser(null);
            setOneTimeToken(raw);
            await loadAll();
          }}
        />
      )}
    </div>
  );
}

function CreateUserModal({
  onClose,
  onSaved,
}: {
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const { t } = useI18n();
  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<UserRole>('member');
  const [status, setStatus] = useState<UserStatus>('active');
  const [maxTokens, setMaxTokens] = useState('3');
  const [dailyLimit, setDailyLimit] = useState('0');
  const [err, setErr] = useState<string | null>(null);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      await api.adminCreateUser({
        username: username.trim(),
        email: email.trim(),
        password,
        role,
        status,
        max_tokens: Number(maxTokens) || 3,
        daily_token_limit: Number(dailyLimit) || 0,
      });
      await onSaved();
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : 'Error');
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-xs">
      <div className="w-full max-w-md rounded-2xl border border-slate-200 bg-white p-6 shadow-xl dark:border-slate-800 dark:bg-slate-900">
        <div className="mb-4 flex items-center justify-between">
          <h3 className="text-base font-semibold">{t('createUser')}</h3>
          <button type="button" onClick={onClose}>
            <X className="h-5 w-5 text-slate-400" />
          </button>
        </div>
        {err && <div className="mb-3 rounded-lg bg-rose-50 p-2 text-xs text-rose-600">{err}</div>}
        <form onSubmit={submit} className="space-y-3 text-xs">
          <input
            required
            placeholder={t('username')}
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
          />
          <input
            required
            type="email"
            placeholder={t('email')}
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
          />
          <input
            required
            type="password"
            placeholder={t('password')}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
          />
          <div className="grid grid-cols-2 gap-2">
            <select
              value={role}
              onChange={(e) => setRole(e.target.value as UserRole)}
              className="rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            >
              <option value="member">member</option>
              <option value="admin">admin</option>
            </select>
            <select
              value={status}
              onChange={(e) => setStatus(e.target.value as UserStatus)}
              className="rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            >
              <option value="active">active</option>
              <option value="pending">pending</option>
              <option value="suspended">suspended</option>
            </select>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <input
              type="number"
              min={1}
              value={maxTokens}
              onChange={(e) => setMaxTokens(e.target.value)}
              placeholder="Max tokens"
              className="rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            />
            <input
              type="number"
              min={0}
              value={dailyLimit}
              onChange={(e) => setDailyLimit(e.target.value)}
              placeholder="Daily token limit"
              className="rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            />
          </div>
          <div className="flex justify-end gap-2 pt-2">
            <button type="button" onClick={onClose} className="rounded-xl border px-3 py-2">
              {t('cancel')}
            </button>
            <button type="submit" className="rounded-xl bg-indigo-600 px-4 py-2 text-white">
              {t('save')}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

function EditUserModal({
  user,
  onClose,
  onSaved,
}: {
  user: User;
  onClose: () => void;
  onSaved: () => Promise<void>;
}) {
  const { t } = useI18n();
  const [role, setRole] = useState<UserRole>(user.role);
  const [status, setStatus] = useState<UserStatus>(user.status);
  const [maxTokens, setMaxTokens] = useState(String(user.max_tokens));
  const [dailyLimit, setDailyLimit] = useState(String(user.daily_token_limit));
  const [weeklyLimit, setWeeklyLimit] = useState(String(user.weekly_token_limit));
  const [monthlyLimit, setMonthlyLimit] = useState(String(user.monthly_token_limit));
  const [modelsText, setModelsText] = useState((user.allowed_models ?? []).join(', '));
  const [err, setErr] = useState<string | null>(null);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      await api.adminUpdateUser(user.id, {
        role,
        status,
        max_tokens: Number(maxTokens) || 1,
        daily_token_limit: Number(dailyLimit) || 0,
        weekly_token_limit: Number(weeklyLimit) || 0,
        monthly_token_limit: Number(monthlyLimit) || 0,
        allowed_models: modelsText
          .split(',')
          .map((m) => m.trim())
          .filter(Boolean),
      });
      await onSaved();
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : 'Error');
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-xs">
      <div className="w-full max-w-md rounded-2xl border border-slate-200 bg-white p-6 shadow-xl dark:border-slate-800 dark:bg-slate-900">
        <div className="mb-4 flex items-center justify-between">
          <h3 className="text-base font-semibold">
            {t('editUser')}: {user.username}
          </h3>
          <button type="button" onClick={onClose}>
            <X className="h-5 w-5 text-slate-400" />
          </button>
        </div>
        {err && <div className="mb-3 rounded-lg bg-rose-50 p-2 text-xs text-rose-600">{err}</div>}
        <form onSubmit={submit} className="space-y-3 text-xs">
          <div className="grid grid-cols-2 gap-2">
            <div>
              <label className="mb-1 block font-medium">Role</label>
              <select
                value={role}
                onChange={(e) => setRole(e.target.value as UserRole)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              >
                <option value="member">member</option>
                <option value="admin">admin</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block font-medium">Status</label>
              <select
                value={status}
                onChange={(e) => setStatus(e.target.value as UserStatus)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              >
                <option value="active">active</option>
                <option value="pending">pending</option>
                <option value="suspended">suspended</option>
              </select>
            </div>
          </div>
          <div>
            <label className="mb-1 block font-medium">Max Tokens</label>
            <input
              type="number"
              min={1}
              value={maxTokens}
              onChange={(e) => setMaxTokens(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            />
          </div>
          <div className="grid grid-cols-3 gap-2">
            <div>
              <label className="mb-1 block font-medium">Daily Limit</label>
              <input
                type="number"
                min={0}
                value={dailyLimit}
                onChange={(e) => setDailyLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium">Weekly Limit</label>
              <input
                type="number"
                min={0}
                value={weeklyLimit}
                onChange={(e) => setWeeklyLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium">Monthly Limit</label>
              <input
                type="number"
                min={0}
                value={monthlyLimit}
                onChange={(e) => setMonthlyLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
          </div>
          <div>
            <label className="mb-1 block font-medium">{t('allowedModels')}</label>
            <input
              type="text"
              value={modelsText}
              onChange={(e) => setModelsText(e.target.value)}
              placeholder="gpt-*, claude-sonnet-*"
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 font-mono dark:border-slate-700 dark:bg-slate-950"
            />
          </div>
          <div className="flex justify-end gap-2 pt-2">
            <button type="button" onClick={onClose} className="rounded-xl border px-3 py-2">
              {t('cancel')}
            </button>
            <button type="submit" className="rounded-xl bg-indigo-600 px-4 py-2 text-white">
              {t('save')}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

function toLocalDateTimeInput(iso: string | null | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function TokenPolicyModal({
  token,
  availableModels,
  onClose,
  onSaved,
  onRotated,
}: {
  token: APIToken;
  availableModels: AdminModelEntry[];
  onClose: () => void;
  onSaved: () => Promise<void>;
  onRotated: (raw: string) => void;
}) {
  const { t } = useI18n();
  const [name, setName] = useState(token.name);
  const [disabled, setDisabled] = useState(token.disabled);
  const [dailyLimit, setDailyLimit] = useState(String(token.daily_token_limit));
  const [weeklyLimit, setWeeklyLimit] = useState(String(token.weekly_token_limit));
  const [monthlyLimit, setMonthlyLimit] = useState(String(token.monthly_token_limit));
  const [dailyReqLimit, setDailyReqLimit] = useState(String(token.daily_request_limit));
  const [rpmLimit, setRpmLimit] = useState(String(token.rpm_limit));
  const [modelsText, setModelsText] = useState((token.allowed_models ?? []).join(', '));
  const [ipsText, setIpsText] = useState((token.allowed_ips ?? []).join(', '));
  const [expiresAt, setExpiresAt] = useState(() => toLocalDateTimeInput(token.expires_at));
  const [err, setErr] = useState<string | null>(null);

  const addModelSuggestion = (modelId: string) => {
    const current = modelsText
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    if (!current.includes(modelId)) {
      setModelsText([...current, modelId].join(', '));
    }
  };

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      await api.adminUpdateToken(token.id, {
        name: name.trim(),
        disabled,
        daily_token_limit: Number(dailyLimit) || 0,
        weekly_token_limit: Number(weeklyLimit) || 0,
        monthly_token_limit: Number(monthlyLimit) || 0,
        daily_request_limit: Number(dailyReqLimit) || 0,
        rpm_limit: Number(rpmLimit) || 0,
        allowed_models: modelsText
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        allowed_ips: ipsText
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        expires_at: expiresAt ? new Date(expiresAt).toISOString() : undefined,
        clear_expires_at: !expiresAt,
      });
      await onSaved();
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : 'Error');
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-xs">
      <div className="max-h-[90vh] w-full max-w-xl overflow-y-auto rounded-2xl border border-slate-200 bg-white p-6 shadow-xl dark:border-slate-800 dark:bg-slate-900">
        <div className="mb-4 flex items-center justify-between">
          <h3 className="text-base font-semibold">{t('editTokenPolicy')}</h3>
          <button type="button" onClick={onClose}>
            <X className="h-5 w-5 text-slate-400" />
          </button>
        </div>
        {err && <div className="mb-3 rounded-lg bg-rose-50 p-2 text-xs text-rose-600">{err}</div>}
        <form onSubmit={submit} className="space-y-3 text-xs">
          <div className="flex items-center gap-3">
            <div className="flex-1">
              <label className="mb-1 block font-medium">{t('tokenName')}</label>
              <input
                required
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <label className="mt-5 flex items-center gap-2 font-medium">
              <input
                type="checkbox"
                checked={disabled}
                onChange={(e) => setDisabled(e.target.checked)}
              />
              {t('statusDisabled')}
            </label>
          </div>

          <div className="grid grid-cols-3 gap-2">
            <div>
              <label className="mb-1 block font-medium">Daily Tokens</label>
              <input
                type="number"
                min={0}
                value={dailyLimit}
                onChange={(e) => setDailyLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium">Weekly Tokens</label>
              <input
                type="number"
                min={0}
                value={weeklyLimit}
                onChange={(e) => setWeeklyLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium">Monthly Tokens</label>
              <input
                type="number"
                min={0}
                value={monthlyLimit}
                onChange={(e) => setMonthlyLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
          </div>

          <div className="grid grid-cols-3 gap-2">
            <div>
              <label className="mb-1 block font-medium">Daily Requests</label>
              <input
                type="number"
                min={0}
                value={dailyReqLimit}
                onChange={(e) => setDailyReqLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium">RPM Limit</label>
              <input
                type="number"
                min={0}
                value={rpmLimit}
                onChange={(e) => setRpmLimit(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
            <div>
              <label className="mb-1 block font-medium">{t('expiresAt')}</label>
              <input
                type="datetime-local"
                value={expiresAt}
                onChange={(e) => setExpiresAt(e.target.value)}
                className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
              />
            </div>
          </div>

          <div>
            <label className="mb-1 block font-medium">{t('allowedModels')}</label>
            <input
              value={modelsText}
              onChange={(e) => setModelsText(e.target.value)}
              list="admin-model-suggestions"
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            />
            <datalist id="admin-model-suggestions">
              {availableModels.map((m) => (
                <option key={m.id} value={m.id} />
              ))}
            </datalist>
            {availableModels.length > 0 && (
              <div className="mt-1.5 flex max-h-20 flex-wrap gap-1 overflow-y-auto">
                {availableModels.slice(0, 12).map((m) => (
                  <button
                    key={m.id}
                    type="button"
                    onClick={() => addModelSuggestion(m.id)}
                    className="rounded-md bg-slate-100 px-2 py-0.5 text-[10px] hover:bg-indigo-100 dark:bg-slate-800 dark:hover:bg-indigo-950"
                  >
                    + {m.id}
                  </button>
                ))}
              </div>
            )}
          </div>

          <div>
            <label className="mb-1 block font-medium">{t('allowedIPs')}</label>
            <input
              value={ipsText}
              onChange={(e) => setIpsText(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            />
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 pt-3">
            <div className="flex gap-2">
              <button
                type="button"
                onClick={async () => {
                  const res = await api.adminRotateToken(token.id);
                  onRotated(res.raw_token);
                  await onSaved();
                }}
                className="inline-flex items-center gap-1 rounded-xl border border-slate-200 px-3 py-2 font-medium dark:border-slate-700"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t('rotate')}
              </button>
              <button
                type="button"
                onClick={async () => {
                  await api.adminUpdateToken(token.id, { revoked: true });
                  await onSaved();
                }}
                className="inline-flex items-center gap-1 rounded-xl border border-amber-200 px-3 py-2 font-medium text-amber-700 dark:border-amber-900"
              >
                <ShieldBan className="h-3.5 w-3.5" />
                {t('revoke')}
              </button>
            </div>
            <div className="flex gap-2">
              <button type="button" onClick={onClose} className="rounded-xl border px-3 py-2">
                {t('cancel')}
              </button>
              <button type="submit" className="rounded-xl bg-indigo-600 px-4 py-2 text-white">
                {t('save')}
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>
  );
}

function AdminCreateTokenModal({
  user,
  availableModels,
  onClose,
  onCreated,
}: {
  user: User;
  availableModels: AdminModelEntry[];
  onClose: () => void;
  onCreated: (raw: string) => Promise<void>;
}) {
  const { t } = useI18n();
  const [name, setName] = useState('default');
  const [dailyLimit, setDailyLimit] = useState('0');
  const [rpmLimit, setRpmLimit] = useState('0');
  const [modelsText, setModelsText] = useState('');
  const [err, setErr] = useState<string | null>(null);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setErr(null);
    try {
      const res = await api.adminCreateUserToken(user.id, {
        name: name.trim(),
        daily_token_limit: Number(dailyLimit) || 0,
        rpm_limit: Number(rpmLimit) || 0,
        allowed_models: modelsText
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
      });
      await onCreated(res.raw_token);
    } catch (error) {
      setErr(error instanceof ApiError ? error.message : 'Error');
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-xs">
      <div className="w-full max-w-md rounded-2xl border border-slate-200 bg-white p-6 shadow-xl dark:border-slate-800 dark:bg-slate-900">
        <div className="mb-4 flex items-center justify-between">
          <h3 className="text-base font-semibold">
            {t('createTokenForUser')}: {user.username}
          </h3>
          <button type="button" onClick={onClose}>
            <X className="h-5 w-5 text-slate-400" />
          </button>
        </div>
        {err && <div className="mb-3 rounded-lg bg-rose-50 p-2 text-xs text-rose-600">{err}</div>}
        <form onSubmit={submit} className="space-y-3 text-xs">
          <input
            required
            placeholder={t('tokenName')}
            value={name}
            onChange={(e) => setName(e.target.value)}
            className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
          />
          <div className="grid grid-cols-2 gap-2">
            <input
              type="number"
              min={0}
              value={dailyLimit}
              onChange={(e) => setDailyLimit(e.target.value)}
              placeholder="Daily limit"
              className="rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            />
            <input
              type="number"
              min={0}
              value={rpmLimit}
              onChange={(e) => setRpmLimit(e.target.value)}
              placeholder="RPM limit"
              className="rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
            />
          </div>
          <input
            value={modelsText}
            onChange={(e) => setModelsText(e.target.value)}
            list="admin-create-model-suggestions"
            placeholder={t('allowedModels')}
            className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 dark:border-slate-700 dark:bg-slate-950"
          />
          <datalist id="admin-create-model-suggestions">
            {availableModels.map((m) => (
              <option key={m.id} value={m.id} />
            ))}
          </datalist>
          <div className="flex justify-end gap-2 pt-2">
            <button type="button" onClick={onClose} className="rounded-xl border px-3 py-2">
              {t('cancel')}
            </button>
            <button type="submit" className="rounded-xl bg-indigo-600 px-4 py-2 text-white">
              {t('save')}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}

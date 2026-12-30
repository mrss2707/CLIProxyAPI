import React, { useCallback, useEffect, useState } from 'react';
import { KeyRound, Plus, Power, RefreshCw, ShieldBan, Trash2, X } from 'lucide-react';
import { api, ApiError } from '../api';
import { useAuth } from '../auth';
import { useI18n } from '../i18n';
import type { APIToken } from '../types';
import { formatCompact, formatDateTime, getTokenStatus } from '../utils/format';

export function TokensPage() {
  const { user, setOneTimeToken } = useAuth();
  const { t } = useI18n();
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [showCreate, setShowCreate] = useState(false);

  const [name, setName] = useState('');
  const [dailyLimit, setDailyLimit] = useState('0');
  const [rpmLimit, setRpmLimit] = useState('0');
  const [expiresAt, setExpiresAt] = useState('');
  const [allowedModels, setAllowedModels] = useState('');
  const [allowedIPs, setAllowedIPs] = useState('');

  const loadTokens = useCallback(async () => {
    try {
      const res = await api.listTokens();
      setTokens(res.tokens);
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadTokens();
  }, [loadTokens]);

  const nonRevokedCount = tokens.filter((tok) => getTokenStatus(tok) !== 'revoked').length;
  const canCreate = user ? nonRevokedCount < (user.max_tokens || 1) : false;

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    setError(null);
    try {
      const res = await api.createToken({
        name: name.trim(),
        daily_token_limit: Number(dailyLimit) || 0,
        rpm_limit: Number(rpmLimit) || 0,
        expires_at: expiresAt ? new Date(expiresAt).toISOString() : undefined,
        allowed_models: allowedModels
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
        allowed_ips: allowedIPs
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean),
      });
      setOneTimeToken(res.raw_token);
      setShowCreate(false);
      setName('');
      setDailyLimit('0');
      setRpmLimit('0');
      setExpiresAt('');
      setAllowedModels('');
      setAllowedIPs('');
      await loadTokens();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleRotate = async (id: string) => {
    if (!window.confirm(t('confirmRotate'))) return;
    setError(null);
    try {
      const res = await api.rotateToken(id);
      setOneTimeToken(res.raw_token);
      await loadTokens();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleToggleDisable = async (tok: APIToken) => {
    setError(null);
    try {
      await api.updateToken(tok.id, { disabled: !tok.disabled });
      await loadTokens();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleRevoke = async (id: string) => {
    if (!window.confirm(t('confirmRevoke'))) return;
    setError(null);
    try {
      await api.updateToken(id, { revoked: true });
      await loadTokens();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  const handleDelete = async (id: string) => {
    if (!window.confirm(t('confirmDelete'))) return;
    setError(null);
    try {
      await api.deleteToken(id);
      await loadTokens();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t('navTokens')}</h1>
          {user && (
            <p className="text-xs text-slate-500 dark:text-slate-400">
              {nonRevokedCount} / {user.max_tokens} tokens
            </p>
          )}
        </div>

        <button
          type="button"
          disabled={!canCreate}
          onClick={() => setShowCreate(true)}
          title={!canCreate ? t('maxTokensReached') : ''}
          className="inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-700 disabled:cursor-not-allowed disabled:opacity-50"
        >
          <Plus className="h-4 w-4" />
          {t('createToken')}
        </button>
      </div>

      {error && (
        <div className="rounded-xl border border-rose-200 bg-rose-50 px-4 py-3 text-xs font-medium text-rose-700 dark:border-rose-900/60 dark:bg-rose-950/40 dark:text-rose-300">
          {error}
        </div>
      )}

      {loading ? (
        <div className="py-12 text-center text-sm text-slate-400">...</div>
      ) : tokens.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-slate-300 bg-white p-10 text-center text-sm text-slate-500 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-400">
          {t('noData')}
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          {tokens.map((tok) => {
            const st = getTokenStatus(tok);
            const badgeClass =
              st === 'active'
                ? 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300'
                : st === 'disabled'
                  ? 'bg-amber-50 text-amber-700 dark:bg-amber-950/60 dark:text-amber-300'
                  : 'bg-rose-50 text-rose-700 dark:bg-rose-950/60 dark:text-rose-300';
            const statusText =
              st === 'active'
                ? t('statusActive')
                : st === 'disabled'
                  ? t('statusDisabled')
                  : st === 'revoked'
                    ? t('statusRevoked')
                    : t('statusExpired');

            return (
              <div
                key={tok.id}
                className="flex flex-col justify-between rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900"
              >
                <div>
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2.5">
                      <div className="flex h-9 w-9 items-center justify-center rounded-xl bg-indigo-50 text-indigo-600 dark:bg-indigo-950/60 dark:text-indigo-400">
                        <KeyRound className="h-4 w-4" />
                      </div>
                      <div>
                        <div className="font-semibold text-slate-900 dark:text-white">{tok.name}</div>
                        <code className="text-xs text-slate-500 dark:text-slate-400">
                          {tok.token_prefix}••••••••
                        </code>
                      </div>
                    </div>
                    <span className={`rounded-lg px-2 py-0.5 text-[11px] font-semibold ${badgeClass}`}>
                      {statusText}
                    </span>
                  </div>

                  <div className="mt-4 grid grid-cols-2 gap-2 text-xs text-slate-600 dark:text-slate-400">
                    <div>
                      Daily: {tok.daily_token_limit > 0 ? formatCompact(tok.daily_token_limit) : '∞'}
                    </div>
                    <div>RPM: {tok.rpm_limit > 0 ? tok.rpm_limit : '∞'}</div>
                    <div>
                      Models:{' '}
                      {tok.allowed_models && tok.allowed_models.length > 0
                        ? tok.allowed_models.join(', ')
                        : 'All'}
                    </div>
                    <div>
                      IPs:{' '}
                      {tok.allowed_ips && tok.allowed_ips.length > 0
                        ? tok.allowed_ips.join(', ')
                        : 'Any'}
                    </div>
                    <div className="col-span-2">
                      {t('expiresAt')}: {formatDateTime(tok.expires_at)}
                    </div>
                  </div>
                </div>

                <div className="mt-4 flex flex-wrap gap-2 border-t border-slate-100 pt-3 dark:border-slate-800">
                  {st !== 'revoked' && (
                    <>
                      <button
                        type="button"
                        onClick={() => handleRotate(tok.id)}
                        className="inline-flex items-center gap-1 rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
                      >
                        <RefreshCw className="h-3.5 w-3.5" />
                        {t('rotate')}
                      </button>
                      <button
                        type="button"
                        onClick={() => handleToggleDisable(tok)}
                        className="inline-flex items-center gap-1 rounded-lg border border-slate-200 px-2.5 py-1.5 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
                      >
                        <Power className="h-3.5 w-3.5" />
                        {tok.disabled ? t('enable') : t('disable')}
                      </button>
                      <button
                        type="button"
                        onClick={() => handleRevoke(tok.id)}
                        className="inline-flex items-center gap-1 rounded-lg border border-amber-200 px-2.5 py-1.5 text-xs font-medium text-amber-700 hover:bg-amber-50 dark:border-amber-900/60 dark:text-amber-300 dark:hover:bg-amber-950/40"
                      >
                        <ShieldBan className="h-3.5 w-3.5" />
                        {t('revoke')}
                      </button>
                    </>
                  )}
                  <button
                    type="button"
                    onClick={() => handleDelete(tok.id)}
                    className="inline-flex items-center gap-1 rounded-lg border border-rose-200 px-2.5 py-1.5 text-xs font-medium text-rose-600 hover:bg-rose-50 dark:border-rose-900/60 dark:text-rose-400 dark:hover:bg-rose-950/40"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {t('delete')}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}

      {showCreate && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/60 p-4 backdrop-blur-xs">
          <div className="w-full max-w-lg rounded-2xl border border-slate-200 bg-white p-6 shadow-xl dark:border-slate-800 dark:bg-slate-900">
            <div className="mb-4 flex items-center justify-between">
              <h2 className="text-lg font-semibold text-slate-900 dark:text-white">
                {t('createToken')}
              </h2>
              <button
                type="button"
                onClick={() => setShowCreate(false)}
                className="rounded-lg p-1 text-slate-400 hover:bg-slate-100 dark:hover:bg-slate-800"
              >
                <X className="h-5 w-5" />
              </button>
            </div>
            <form onSubmit={handleCreate} className="space-y-3.5">
              <div>
                <label className="mb-1 block text-xs font-medium">{t('tokenName')}</label>
                <input
                  type="text"
                  required
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
                />
              </div>
              <div className="grid grid-cols-2 gap-3">
                <div>
                  <label className="mb-1 block text-xs font-medium">{t('dailyTokenLimit')}</label>
                  <input
                    type="number"
                    min={0}
                    value={dailyLimit}
                    onChange={(e) => setDailyLimit(e.target.value)}
                    className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-medium">{t('rpmLimit')}</label>
                  <input
                    type="number"
                    min={0}
                    value={rpmLimit}
                    onChange={(e) => setRpmLimit(e.target.value)}
                    className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
                  />
                </div>
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium">{t('expiresAt')}</label>
                <input
                  type="datetime-local"
                  value={expiresAt}
                  onChange={(e) => setExpiresAt(e.target.value)}
                  className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium">{t('allowedModels')}</label>
                <input
                  type="text"
                  value={allowedModels}
                  onChange={(e) => setAllowedModels(e.target.value)}
                  placeholder="gpt-4o, claude-3-5-sonnet"
                  className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-medium">{t('allowedIPs')}</label>
                <input
                  type="text"
                  value={allowedIPs}
                  onChange={(e) => setAllowedIPs(e.target.value)}
                  placeholder="10.0.0.0/8, 192.168.1.10"
                  className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
                />
              </div>
              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={() => setShowCreate(false)}
                  className="rounded-xl border border-slate-200 px-4 py-2 text-xs font-semibold dark:border-slate-700"
                >
                  {t('cancel')}
                </button>
                <button
                  type="submit"
                  className="rounded-xl bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-700"
                >
                  {t('save')}
                </button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}

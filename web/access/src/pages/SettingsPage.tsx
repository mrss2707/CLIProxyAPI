import React, { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { LogOut, ShieldCheck } from 'lucide-react';
import { api, ApiError } from '../api';
import { useAuth } from '../auth';
import { useI18n } from '../i18n';
import type { Session } from '../types';
import { formatDateTime, utf8ByteLength } from '../utils/format';

export function SettingsPage() {
  const { user, setUser } = useAuth();
  const { t } = useI18n();
  const navigate = useNavigate();

  const [displayName, setDisplayName] = useState(user?.display_name || user?.username || '');
  const [profileMsg, setProfileMsg] = useState<string | null>(null);
  const [profileErr, setProfileErr] = useState<string | null>(null);

  useEffect(() => {
    setDisplayName(user?.display_name || user?.username || '');
  }, [user?.display_name, user?.username]);

  const [currentPassword, setCurrentPassword] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [pwMsg, setPwMsg] = useState<string | null>(null);
  const [pwErr, setPwErr] = useState<string | null>(null);

  const [sessions, setSessions] = useState<Session[]>([]);

  useEffect(() => {
    api.listMySessions().then((r) => setSessions(r.sessions)).catch(() => {});
  }, []);

  const handleSaveProfile = async (e: React.FormEvent) => {
    e.preventDefault();
    setProfileMsg(null);
    setProfileErr(null);
    try {
      const res = await api.patchMe({ display_name: displayName.trim() });
      setUser(res.user);
      setProfileMsg(t('profileUpdated'));
    } catch (err) {
      setProfileErr(err instanceof ApiError ? err.message : 'Error');
    }
  };

  const handleChangePassword = async (e: React.FormEvent) => {
    e.preventDefault();
    setPwMsg(null);
    setPwErr(null);
    const byteLen = utf8ByteLength(newPassword);
    if (byteLen < 8 || byteLen > 72) {
      setPwErr('Password must be 8–72 bytes');
      return;
    }
    try {
      await api.changePassword({
        current_password: currentPassword,
        new_password: newPassword,
      });
      setCurrentPassword('');
      setNewPassword('');
      setPwMsg(t('passwordUpdated'));
    } catch (err) {
      setPwErr(err instanceof ApiError ? err.message : 'Error');
    }
  };

  const handleLogoutAll = async () => {
    await api.logoutAll();
    setUser(null);
    navigate('/login');
  };

  return (
    <div className="space-y-6">
      <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t('accountSettings')}</h1>

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <form
          onSubmit={handleSaveProfile}
          className="space-y-4 rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900"
        >
          <h2 className="text-sm font-semibold text-slate-900 dark:text-white">
            {t('accountSettings')}
          </h2>
          {profileMsg && (
            <div className="rounded-xl bg-emerald-50 px-3 py-2 text-xs font-medium text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300">
              {profileMsg}
            </div>
          )}
          {profileErr && (
            <div className="rounded-xl bg-rose-50 px-3 py-2 text-xs font-medium text-rose-700 dark:bg-rose-950/50 dark:text-rose-300">
              {profileErr}
            </div>
          )}
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-500">
              {t('displayName')}
            </label>
            <input
              type="text"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-500">{t('email')}</label>
            <input
              type="text"
              disabled
              value={user?.email ?? ''}
              className="w-full rounded-xl border border-slate-200 bg-slate-50 px-3 py-2 text-sm text-slate-500 dark:border-slate-800 dark:bg-slate-950/60"
            />
          </div>
          <button
            type="submit"
            className="rounded-xl bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-700"
          >
            {t('save')}
          </button>
        </form>

        <form
          onSubmit={handleChangePassword}
          className="space-y-4 rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900"
        >
          <h2 className="text-sm font-semibold text-slate-900 dark:text-white">
            {t('changePassword')}
          </h2>
          {pwMsg && (
            <div className="rounded-xl bg-emerald-50 px-3 py-2 text-xs font-medium text-emerald-700 dark:bg-emerald-950/50 dark:text-emerald-300">
              {pwMsg}
            </div>
          )}
          {pwErr && (
            <div className="rounded-xl bg-rose-50 px-3 py-2 text-xs font-medium text-rose-700 dark:bg-rose-950/50 dark:text-rose-300">
              {pwErr}
            </div>
          )}
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-500">
              {t('currentPassword')}
            </label>
            <input
              type="password"
              required
              value={currentPassword}
              onChange={(e) => setCurrentPassword(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
            />
          </div>
          <div>
            <label className="mb-1 block text-xs font-medium text-slate-500">
              {t('newPassword')}
            </label>
            <input
              type="password"
              required
              value={newPassword}
              onChange={(e) => setNewPassword(e.target.value)}
              className="w-full rounded-xl border border-slate-200 bg-white px-3 py-2 text-sm dark:border-slate-700 dark:bg-slate-950"
            />
          </div>
          <button
            type="submit"
            className="rounded-xl bg-indigo-600 px-4 py-2 text-xs font-semibold text-white hover:bg-indigo-700"
          >
            {t('changePassword')}
          </button>
        </form>
      </div>

      <div className="rounded-2xl border border-slate-200 bg-white p-6 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <ShieldCheck className="h-4 w-4 text-indigo-500" />
            <h2 className="text-sm font-semibold text-slate-900 dark:text-white">
              {t('activeSessions')}
            </h2>
          </div>
          <button
            type="button"
            onClick={handleLogoutAll}
            className="inline-flex items-center gap-1.5 rounded-xl border border-rose-200 px-3 py-1.5 text-xs font-semibold text-rose-600 hover:bg-rose-50 dark:border-rose-900/60 dark:text-rose-400 dark:hover:bg-rose-950/40"
          >
            <LogOut className="h-3.5 w-3.5" />
            {t('logoutAll')}
          </button>
        </div>

        <div className="space-y-2 text-xs">
          {sessions.length === 0 ? (
            <p className="text-slate-400">{t('noData')}</p>
          ) : (
            sessions.map((s) => (
              <div
                key={s.id}
                className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-slate-100 bg-slate-50 px-4 py-3 dark:border-slate-800 dark:bg-slate-950"
              >
                <div>
                  <div className="font-medium text-slate-900 dark:text-white">
                    {s.ip_address || 'Unknown IP'}
                  </div>
                  <div className="max-w-xl truncate text-slate-500">{s.user_agent || '—'}</div>
                </div>
                <div className="text-slate-500">
                  {t('expiresAt')}: {formatDateTime(s.expires_at)}
                </div>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}

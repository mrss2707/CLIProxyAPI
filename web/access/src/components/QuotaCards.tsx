import { Calendar, CalendarDays, CalendarRange, Gauge, Zap } from 'lucide-react';
import { useI18n } from '../i18n';
import type { APIToken, UsageSummaryResponse, User } from '../types';
import { formatCompact, formatNumber } from '../utils/format';

interface QuotaCardsProps {
  user: User;
  summary: UsageSummaryResponse | null;
  tokens: APIToken[];
}

function ProgressBar({ used, limit }: { used: number; limit: number }) {
  if (!limit || limit <= 0) {
    return (
      <div className="mt-3 h-1.5 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800">
        <div className="h-full w-1/5 rounded-full bg-indigo-500/40" />
      </div>
    );
  }
  const pct = Math.min(100, Math.round((used / limit) * 100));
  const color =
    pct >= 90 ? 'bg-rose-500' : pct >= 70 ? 'bg-amber-500' : 'bg-indigo-600 dark:bg-indigo-500';
  return (
    <div className="mt-3">
      <div className="h-1.5 w-full overflow-hidden rounded-full bg-slate-100 dark:bg-slate-800">
        <div className={`h-full rounded-full transition-all ${color}`} style={{ width: `${pct}%` }} />
      </div>
      <div className="mt-1 flex justify-between text-[11px] text-slate-500 dark:text-slate-400">
        <span>{pct}%</span>
        <span>
          {formatCompact(used)} / {formatCompact(limit)}
        </span>
      </div>
    </div>
  );
}

export function QuotaCards({ user, summary, tokens }: QuotaCardsProps) {
  const { t } = useI18n();

  const todayTokens = summary?.today.total_tokens ?? 0;
  const weekTokens = summary?.week.total_tokens ?? 0;
  const monthTokens = summary?.month.total_tokens ?? 0;
  const todayReqs = summary?.today.requests ?? 0;
  const todayFailed = summary?.today.failed_requests ?? 0;

  const activeTokens = tokens.filter((tok) => !tok.disabled && !tok.revoked_at);
  const maxRpm = activeTokens.reduce((acc, tok) => Math.max(acc, tok.rpm_limit || 0), 0);
  const maxDailyReq = activeTokens.reduce(
    (acc, tok) => Math.max(acc, tok.daily_request_limit || 0),
    0,
  );

  return (
    <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center justify-between">
          <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
            {t('todayTokens')}
          </span>
          <Calendar className="h-4 w-4 text-indigo-500" />
        </div>
        <div className="mt-2 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
          {formatCompact(todayTokens)}
        </div>
        <div className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
          {user.daily_token_limit > 0
            ? `${t('userAggregateLimit')}: ${formatNumber(user.daily_token_limit)}`
            : t('unlimited')}
        </div>
        <ProgressBar used={todayTokens} limit={user.daily_token_limit} />
      </div>

      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center justify-between">
          <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
            {t('weekTokens')}
          </span>
          <CalendarDays className="h-4 w-4 text-emerald-500" />
        </div>
        <div className="mt-2 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
          {formatCompact(weekTokens)}
        </div>
        <div className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
          {user.weekly_token_limit > 0
            ? `${t('userAggregateLimit')}: ${formatNumber(user.weekly_token_limit)}`
            : t('unlimited')}
        </div>
        <ProgressBar used={weekTokens} limit={user.weekly_token_limit} />
      </div>

      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center justify-between">
          <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
            {t('monthTokens')}
          </span>
          <CalendarRange className="h-4 w-4 text-violet-500" />
        </div>
        <div className="mt-2 text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
          {formatCompact(monthTokens)}
        </div>
        <div className="mt-0.5 text-xs text-slate-500 dark:text-slate-400">
          {user.monthly_token_limit > 0
            ? `${t('userAggregateLimit')}: ${formatNumber(user.monthly_token_limit)}`
            : t('unlimited')}
        </div>
        <ProgressBar used={monthTokens} limit={user.monthly_token_limit} />
      </div>

      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center justify-between">
          <span className="text-xs font-medium text-slate-500 dark:text-slate-400">
            {t('todayRequests')}
          </span>
          <Zap className="h-4 w-4 text-amber-500" />
        </div>
        <div className="mt-2 flex items-baseline gap-2">
          <span className="text-2xl font-bold tracking-tight text-slate-900 dark:text-white">
            {formatNumber(todayReqs)}
          </span>
          {todayFailed > 0 && (
            <span className="text-xs font-medium text-rose-500">
              ({formatNumber(todayFailed)} {t('failed')})
            </span>
          )}
        </div>
        <div className="mt-2 flex flex-wrap gap-1.5">
          <span className="inline-flex items-center gap-1 rounded-md bg-slate-100 px-2 py-0.5 text-[11px] font-medium text-slate-700 dark:bg-slate-800 dark:text-slate-300">
            <Gauge className="h-3 w-3" />
            {t('rpmLimit')}: {maxRpm > 0 ? maxRpm : t('unlimited')}
          </span>
          {maxDailyReq > 0 && (
            <span className="rounded-md bg-indigo-50 px-2 py-0.5 text-[11px] font-medium text-indigo-700 dark:bg-indigo-950/60 dark:text-indigo-300">
              Max/day: {formatNumber(maxDailyReq)}
            </span>
          )}
        </div>
      </div>
    </div>
  );
}

import { useEffect, useState } from 'react';
import { Download } from 'lucide-react';
import { api } from '../api';
import { useAuth } from '../auth';
import { QuickStartCard } from '../components/QuickStartCard';
import { QuotaCards } from '../components/QuotaCards';
import { UsageCharts } from '../components/UsageCharts';
import { useI18n } from '../i18n';
import type { APIToken, UsageDailyPoint, UsageModelPoint, UsageSummaryResponse } from '../types';
import { formatNumber, type SeriesPeriod } from '../utils/format';

export function DashboardPage() {
  const { user, publicInfo } = useAuth();
  const { t } = useI18n();
  const [summary, setSummary] = useState<UsageSummaryResponse | null>(null);
  const [series, setSeries] = useState<UsageDailyPoint[]>([]);
  const [models, setModels] = useState<UsageModelPoint[]>([]);
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [period, setPeriod] = useState<SeriesPeriod>('daily');

  useEffect(() => {
    let active = true;
    (async () => {
      try {
        const [sumRes, serRes, modRes, tokRes] = await Promise.all([
          api.getUsageSummary(),
          api.getUsageSeries(),
          api.getUsageModels(),
          api.listTokens(),
        ]);
        if (!active) return;
        setSummary(sumRes);
        setSeries(serRes.series);
        setModels(modRes.models);
        setTokens(tokRes.tokens);
      } catch {
        // Ignore transient errors on initial load
      }
    })();
    return () => {
      active = false;
    };
  }, []);

  if (!user) return null;

  const baseUrl = publicInfo?.base_url || window.location.origin;

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t('navDashboard')}</h1>
        <div className="flex items-center gap-2">
          <a
            href={api.getUserExportUrl('csv')}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            <Download className="h-3.5 w-3.5" />
            {t('exportCsv')}
          </a>
          <a
            href={api.getUserExportUrl('json')}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-200 dark:hover:bg-slate-800"
          >
            <Download className="h-3.5 w-3.5" />
            {t('exportJson')}
          </a>
        </div>
      </div>

      <QuotaCards user={user} summary={summary} tokens={tokens} />

      <QuickStartCard baseUrl={baseUrl} />

      <UsageCharts series={series} period={period} onPeriodChange={setPeriod} />

      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <h2 className="mb-4 text-sm font-semibold text-slate-900 dark:text-white">
          {t('modelBreakdown')}
        </h2>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead>
              <tr className="border-b border-slate-200 text-slate-500 dark:border-slate-800 dark:text-slate-400">
                <th className="py-2.5 pr-4 font-semibold">{t('modelCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('requestsCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('failedCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('inputCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('outputCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('cachedCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('reasoningCol')}</th>
                <th className="py-2.5 font-semibold">{t('totalCol')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800/60">
              {models.length === 0 ? (
                <tr>
                  <td colSpan={8} className="py-6 text-center text-slate-400">
                    {t('noData')}
                  </td>
                </tr>
              ) : (
                models.map((m) => (
                  <tr key={m.model} className="hover:bg-slate-50/60 dark:hover:bg-slate-800/40">
                    <td className="py-2.5 pr-4 font-mono font-medium text-slate-900 dark:text-slate-100">
                      {m.model}
                    </td>
                    <td className="py-2.5 pr-4">{formatNumber(m.requests)}</td>
                    <td className="py-2.5 pr-4 text-rose-500">{formatNumber(m.failed_requests)}</td>
                    <td className="py-2.5 pr-4">{formatNumber(m.input_tokens)}</td>
                    <td className="py-2.5 pr-4">{formatNumber(m.output_tokens)}</td>
                    <td className="py-2.5 pr-4">{formatNumber(m.cached_tokens)}</td>
                    <td className="py-2.5 pr-4">{formatNumber(m.reasoning_tokens)}</td>
                    <td className="py-2.5 font-semibold text-indigo-600 dark:text-indigo-400">
                      {formatNumber(m.total_tokens)}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

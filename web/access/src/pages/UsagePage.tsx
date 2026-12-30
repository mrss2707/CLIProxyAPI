import { useCallback, useEffect, useState } from 'react';
import { Download } from 'lucide-react';
import { api } from '../api';
import { UsageCharts } from '../components/UsageCharts';
import { useI18n } from '../i18n';
import type { APIToken, UsageDailyPoint, UsageModelPoint } from '../types';
import { formatNumber, type SeriesPeriod } from '../utils/format';

export function UsagePage() {
  const { t } = useI18n();
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [tokenId, setTokenId] = useState('');
  const [fromDate, setFromDate] = useState('');
  const [toDate, setToDate] = useState('');
  const [period, setPeriod] = useState<SeriesPeriod>('daily');
  const [series, setSeries] = useState<UsageDailyPoint[]>([]);
  const [models, setModels] = useState<UsageModelPoint[]>([]);

  useEffect(() => {
    api.listTokens().then((r) => setTokens(r.tokens)).catch(() => {});
  }, []);

  const fetchUsage = useCallback(async () => {
    const params = {
      token_id: tokenId || undefined,
      from: fromDate || undefined,
      to: toDate || undefined,
    };
    const [serRes, modRes] = await Promise.all([
      api.getUsageSeries(params),
      api.getUsageModels(params),
    ]);
    setSeries(serRes.series);
    setModels(modRes.models);
  }, [tokenId, fromDate, toDate]);

  useEffect(() => {
    fetchUsage().catch(() => {});
  }, [fetchUsage]);

  const exportParams = {
    token_id: tokenId || undefined,
    from: fromDate || undefined,
    to: toDate || undefined,
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t('navUsage')}</h1>
        <div className="flex items-center gap-2">
          <a
            href={api.getUserExportUrl('csv', exportParams)}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-200"
          >
            <Download className="h-3.5 w-3.5" />
            {t('exportCsv')}
          </a>
          <a
            href={api.getUserExportUrl('json', exportParams)}
            className="inline-flex items-center gap-1.5 rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs font-semibold text-slate-700 hover:bg-slate-50 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-200"
          >
            <Download className="h-3.5 w-3.5" />
            {t('exportJson')}
          </a>
        </div>
      </div>

      <div className="flex flex-wrap items-end gap-3 rounded-2xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">Token</label>
          <select
            value={tokenId}
            onChange={(e) => setTokenId(e.target.value)}
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          >
            <option value="">{t('allTokens')}</option>
            {tokens.map((tok) => (
              <option key={tok.id} value={tok.id}>
                {tok.name} ({tok.token_prefix}…)
              </option>
            ))}
          </select>
        </div>
        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">{t('fromDate')}</label>
          <input
            type="date"
            value={fromDate}
            onChange={(e) => setFromDate(e.target.value)}
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          />
        </div>
        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">{t('toDate')}</label>
          <input
            type="date"
            value={toDate}
            onChange={(e) => setToDate(e.target.value)}
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          />
        </div>
      </div>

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
                  <tr key={m.model}>
                    <td className="py-2.5 pr-4 font-mono font-medium">{m.model}</td>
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

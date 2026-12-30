import {
  Area,
  AreaChart,
  Bar,
  BarChart,
  CartesianGrid,
  Legend,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import { useI18n } from '../i18n';
import type { UsageDailyPoint } from '../types';
import { aggregateSeries, formatCompact, type SeriesPeriod } from '../utils/format';

interface UsageChartsProps {
  series: UsageDailyPoint[];
  period: SeriesPeriod;
  onPeriodChange: (p: SeriesPeriod) => void;
}

export function UsageCharts({ series, period, onPeriodChange }: UsageChartsProps) {
  const { t } = useI18n();
  const data = aggregateSeries(series, period);

  const periods: { id: SeriesPeriod; label: string }[] = [
    { id: 'daily', label: t('periodDaily') },
    { id: 'weekly', label: t('periodWeekly') },
    { id: 'monthly', label: t('periodMonthly') },
  ];

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="inline-flex rounded-xl border border-slate-200 bg-white p-1 dark:border-slate-800 dark:bg-slate-900">
          {periods.map((p) => (
            <button
              key={p.id}
              type="button"
              onClick={() => onPeriodChange(p.id)}
              className={`rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                period === p.id
                  ? 'bg-indigo-600 text-white'
                  : 'text-slate-600 hover:text-slate-900 dark:text-slate-400 dark:hover:text-white'
              }`}
            >
              {p.label}
            </button>
          ))}
        </div>
      </div>

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
          <h3 className="mb-4 text-sm font-semibold text-slate-900 dark:text-white">
            {t('tokenConsumptionChart')}
          </h3>
          {data.length === 0 ? (
            <div className="flex h-64 items-center justify-center text-sm text-slate-400">
              {t('noData')}
            </div>
          ) : (
            <div className="h-64 w-full">
              <ResponsiveContainer width="100%" height="100%">
                <BarChart data={data}>
                  <CartesianGrid strokeDasharray="3 3" stroke="#334155" opacity={0.18} />
                  <XAxis dataKey="label" tick={{ fontSize: 11 }} />
                  <YAxis tickFormatter={(v) => formatCompact(Number(v))} tick={{ fontSize: 11 }} />
                  <Tooltip
                    formatter={(value) => formatCompact(Number(value))}
                    contentStyle={{
                      backgroundColor: '#0f172a',
                      borderColor: '#1e293b',
                      borderRadius: '0.75rem',
                      color: '#f8fafc',
                      fontSize: '12px',
                    }}
                  />
                  <Legend wrapperStyle={{ fontSize: '11px' }} />
                  <Bar
                    dataKey="uncached_input_tokens"
                    name={t('bucketUncachedInput')}
                    stackId="tokens"
                    fill="#6366f1"
                  />
                  <Bar
                    dataKey="cache_read_tokens"
                    name={t('bucketCacheRead')}
                    stackId="tokens"
                    fill="#06b6d4"
                  />
                  <Bar
                    dataKey="cache_write_tokens"
                    name={t('bucketCacheWrite')}
                    stackId="tokens"
                    fill="#0ea5e9"
                  />
                  <Bar
                    dataKey="non_reasoning_output_tokens"
                    name={t('bucketNonReasoningOutput')}
                    stackId="tokens"
                    fill="#10b981"
                  />
                  <Bar
                    dataKey="reasoning_tokens"
                    name={t('bucketReasoning')}
                    stackId="tokens"
                    fill="#f59e0b"
                  />
                  <Bar
                    dataKey="unclassified_tokens"
                    name={t('bucketUnclassified')}
                    stackId="tokens"
                    fill="#94a3b8"
                  />
                </BarChart>
              </ResponsiveContainer>
            </div>
          )}
        </div>

        <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
          <h3 className="mb-4 text-sm font-semibold text-slate-900 dark:text-white">
            {t('requestTrendChart')}
          </h3>
          {data.length === 0 ? (
            <div className="flex h-64 items-center justify-center text-sm text-slate-400">
              {t('noData')}
            </div>
          ) : (
            <div className="h-64 w-full">
              <ResponsiveContainer width="100%" height="100%">
                <AreaChart data={data}>
                  <CartesianGrid strokeDasharray="3 3" stroke="#334155" opacity={0.18} />
                  <XAxis dataKey="label" tick={{ fontSize: 11 }} />
                  <YAxis tickFormatter={(v) => formatCompact(Number(v))} tick={{ fontSize: 11 }} />
                  <Tooltip
                    contentStyle={{
                      backgroundColor: '#0f172a',
                      borderColor: '#1e293b',
                      borderRadius: '0.75rem',
                      color: '#f8fafc',
                      fontSize: '12px',
                    }}
                  />
                  <Legend wrapperStyle={{ fontSize: '11px' }} />
                  <Area
                    type="monotone"
                    dataKey="requests"
                    name={t('requestsLabel')}
                    stroke="#6366f1"
                    fill="#6366f1"
                    fillOpacity={0.2}
                  />
                  <Area
                    type="monotone"
                    dataKey="failed_requests"
                    name={t('failedRequestsLabel')}
                    stroke="#f43f5e"
                    fill="#f43f5e"
                    fillOpacity={0.25}
                  />
                </AreaChart>
              </ResponsiveContainer>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

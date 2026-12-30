import { useCallback, useEffect, useState } from 'react';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { api } from '../api';
import { useI18n } from '../i18n';
import type { APIToken, UsageEvent } from '../types';
import { formatDateTime, formatNumber } from '../utils/format';

const PAGE_SIZE = 25;

export function LogsPage() {
  const { t } = useI18n();
  const [tokens, setTokens] = useState<APIToken[]>([]);
  const [events, setEvents] = useState<UsageEvent[]>([]);
  const [total, setTotal] = useState(0);
  const [offset, setOffset] = useState(0);

  const [tokenId, setTokenId] = useState('');
  const [model, setModel] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'success' | 'failed'>('all');
  const [fromDate, setFromDate] = useState('');
  const [toDate, setToDate] = useState('');

  useEffect(() => {
    api.listTokens().then((r) => setTokens(r.tokens)).catch(() => {});
  }, []);

  const loadEvents = useCallback(async () => {
    const res = await api.getUsageEvents({
      token_id: tokenId || undefined,
      model: model.trim() || undefined,
      from: fromDate || undefined,
      to: toDate || undefined,
      limit: PAGE_SIZE,
      offset,
    });
    setEvents(res.events);
    setTotal(res.total);
  }, [tokenId, model, fromDate, toDate, offset]);

  useEffect(() => {
    loadEvents().catch(() => {});
  }, [loadEvents]);

  const filteredEvents = events.filter((ev) => {
    if (statusFilter === 'success') return !ev.failed;
    if (statusFilter === 'failed') return ev.failed;
    return true;
  });

  return (
    <div className="space-y-6">
      <h1 className="text-xl font-bold text-slate-900 dark:text-white">{t('navLogs')}</h1>

      <div className="flex flex-wrap items-end gap-3 rounded-2xl border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">Token</label>
          <select
            value={tokenId}
            onChange={(e) => {
              setOffset(0);
              setTokenId(e.target.value);
            }}
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          >
            <option value="">{t('allTokens')}</option>
            {tokens.map((tok) => (
              <option key={tok.id} value={tok.id}>
                {tok.name}
              </option>
            ))}
          </select>
        </div>

        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">{t('modelCol')}</label>
          <input
            type="text"
            value={model}
            onChange={(e) => {
              setOffset(0);
              setModel(e.target.value);
            }}
            placeholder="gpt-4o..."
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          />
        </div>

        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">{t('filterStatus')}</label>
          <select
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value as 'all' | 'success' | 'failed')}
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          >
            <option value="all">{t('statusAll')}</option>
            <option value="success">{t('statusSuccess')}</option>
            <option value="failed">{t('failed')}</option>
          </select>
        </div>

        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">{t('fromDate')}</label>
          <input
            type="date"
            value={fromDate}
            onChange={(e) => {
              setOffset(0);
              setFromDate(e.target.value);
            }}
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          />
        </div>

        <div>
          <label className="mb-1 block text-xs font-medium text-slate-500">{t('toDate')}</label>
          <input
            type="date"
            value={toDate}
            onChange={(e) => {
              setOffset(0);
              setToDate(e.target.value);
            }}
            className="rounded-xl border border-slate-200 bg-white px-3 py-2 text-xs dark:border-slate-700 dark:bg-slate-950"
          />
        </div>
      </div>

      <div className="rounded-2xl border border-slate-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900">
        <div className="overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead>
              <tr className="border-b border-slate-200 text-slate-500 dark:border-slate-800 dark:text-slate-400">
                <th className="py-2.5 pr-4 font-semibold">Time</th>
                <th className="py-2.5 pr-4 font-semibold">{t('modelCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">Provider</th>
                <th className="py-2.5 pr-4 font-semibold">Status</th>
                <th className="py-2.5 pr-4 font-semibold">{t('inputCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('outputCol')}</th>
                <th className="py-2.5 pr-4 font-semibold">{t('totalCol')}</th>
                <th className="py-2.5 font-semibold">Latency</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800/60">
              {filteredEvents.length === 0 ? (
                <tr>
                  <td colSpan={8} className="py-6 text-center text-slate-400">
                    {t('noData')}
                  </td>
                </tr>
              ) : (
                filteredEvents.map((ev) => (
                  <tr key={ev.request_id} className="hover:bg-slate-50/60 dark:hover:bg-slate-800/40">
                    <td className="whitespace-nowrap py-2.5 pr-4 text-slate-500">
                      {formatDateTime(ev.requested_at)}
                    </td>
                    <td className="py-2.5 pr-4 font-mono font-medium">{ev.model}</td>
                    <td className="py-2.5 pr-4 text-slate-500">{ev.provider || '—'}</td>
                    <td className="py-2.5 pr-4">
                      <span
                        className={`rounded-md px-2 py-0.5 text-[11px] font-semibold ${
                          ev.failed
                            ? 'bg-rose-50 text-rose-700 dark:bg-rose-950/60 dark:text-rose-300'
                            : 'bg-emerald-50 text-emerald-700 dark:bg-emerald-950/60 dark:text-emerald-300'
                        }`}
                      >
                        {ev.status_code || (ev.failed ? 'ERR' : 'OK')}
                      </span>
                    </td>
                    <td className="py-2.5 pr-4">{formatNumber(ev.input_tokens)}</td>
                    <td className="py-2.5 pr-4">{formatNumber(ev.output_tokens)}</td>
                    <td className="py-2.5 pr-4 font-semibold">{formatNumber(ev.total_tokens)}</td>
                    <td className="py-2.5 text-slate-500">{ev.latency_ms} ms</td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>

        <div className="mt-4 flex items-center justify-between border-t border-slate-100 pt-3 text-xs text-slate-500 dark:border-slate-800">
          <span>
            {total > 0
              ? `${offset + 1}–${Math.min(offset + PAGE_SIZE, total)} / ${total}`
              : '0 / 0'}
          </span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              disabled={offset === 0}
              onClick={() => setOffset(Math.max(0, offset - PAGE_SIZE))}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-200 px-2.5 py-1.5 font-medium disabled:opacity-40 dark:border-slate-700"
            >
              <ChevronLeft className="h-3.5 w-3.5" />
              {t('prevPage')}
            </button>
            <button
              type="button"
              disabled={offset + PAGE_SIZE >= total}
              onClick={() => setOffset(offset + PAGE_SIZE)}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-200 px-2.5 py-1.5 font-medium disabled:opacity-40 dark:border-slate-700"
            >
              {t('nextPage')}
              <ChevronRight className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      </div>
    </div>
  );
}

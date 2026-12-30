import type { APIToken, UsageDailyPoint } from '../types';

export function formatNumber(n: number | undefined | null): string {
  const val = Number(n ?? 0);
  if (!Number.isFinite(val)) return '0';
  return val.toLocaleString('en-US');
}

export function formatCompact(n: number | undefined | null): string {
  const val = Number(n ?? 0);
  if (!Number.isFinite(val)) return '0';
  if (val >= 1_000_000_000) return `${(val / 1_000_000_000).toFixed(2)}B`;
  if (val >= 1_000_000) return `${(val / 1_000_000).toFixed(2)}M`;
  if (val >= 1_000) return `${(val / 1_000).toFixed(1)}K`;
  return String(val);
}

export function formatDateTime(iso: string | null | undefined): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

export function getTokenStatus(tok: APIToken): 'revoked' | 'expired' | 'disabled' | 'active' {
  if (tok.revoked_at) return 'revoked';
  if (tok.expires_at && new Date(tok.expires_at).getTime() <= Date.now()) return 'expired';
  if (tok.disabled) return 'disabled';
  return 'active';
}

export interface ChartBucketPoint {
  label: string;
  requests: number;
  failed_requests: number;
  uncached_input_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  non_reasoning_output_tokens: number;
  reasoning_tokens: number;
  unclassified_tokens: number;
  total_tokens: number;
}

function toExclusiveBuckets(p: UsageDailyPoint): Omit<ChartBucketPoint, 'label'> {
  const cachedFallback = Math.max(0, Math.min(p.cached_tokens, p.input_tokens));
  const uncachedInput = Math.max(
    0,
    p.uncached_input_tokens ?? Math.max(0, p.input_tokens - cachedFallback),
  );
  const cacheRead = Math.max(0, p.cache_read_tokens ?? cachedFallback);
  const cacheWrite = Math.max(0, p.cache_write_tokens ?? 0);
  const reasoningFallback = Math.max(0, Math.min(p.reasoning_tokens, p.output_tokens));
  const reasoning = Math.max(0, p.reasoning_tokens ?? reasoningFallback);
  const nonReasoningOutput = Math.max(
    0,
    p.non_reasoning_output_tokens ?? Math.max(0, p.output_tokens - reasoningFallback),
  );
  const classified = uncachedInput + cacheRead + cacheWrite + nonReasoningOutput + reasoning;
  const unclassified = Math.max(0, p.unclassified_tokens ?? Math.max(0, p.total_tokens - classified));

  return {
    requests: p.requests,
    failed_requests: p.failed_requests,
    uncached_input_tokens: uncachedInput,
    cache_read_tokens: cacheRead,
    cache_write_tokens: cacheWrite,
    non_reasoning_output_tokens: nonReasoningOutput,
    reasoning_tokens: reasoning,
    unclassified_tokens: unclassified,
    total_tokens: p.total_tokens,
  };
}

function getIsoWeekKey(dateStr: string): string {
  const parts = dateStr.split('-').map(Number);
  if (parts.length !== 3 || parts.some(Number.isNaN)) return dateStr;
  const d = new Date(Date.UTC(parts[0], parts[1] - 1, parts[2]));
  const dayNum = d.getUTCDay() || 7;
  d.setUTCDate(d.getUTCDate() + 4 - dayNum);
  const yearStart = new Date(Date.UTC(d.getUTCFullYear(), 0, 1));
  const weekNo = Math.ceil(((d.getTime() - yearStart.getTime()) / 86400000 + 1) / 7);
  return `${d.getUTCFullYear()}-W${String(weekNo).padStart(2, '0')}`;
}

export type SeriesPeriod = 'daily' | 'weekly' | 'monthly';

export function aggregateSeries(
  series: UsageDailyPoint[],
  period: SeriesPeriod,
): ChartBucketPoint[] {
  const sorted = [...series].sort((a, b) => a.date.localeCompare(b.date));

  if (period === 'daily') {
    return sorted.slice(-30).map((p) => ({
      label: p.date,
      ...toExclusiveBuckets(p),
    }));
  }

  const grouped = new Map<string, ChartBucketPoint>();
  for (const p of sorted) {
    const key = period === 'weekly' ? getIsoWeekKey(p.date) : p.date.slice(0, 7);
    const b = toExclusiveBuckets(p);
    const existing = grouped.get(key);
    if (!existing) {
      grouped.set(key, { label: key, ...b });
    } else {
      existing.requests += b.requests;
      existing.failed_requests += b.failed_requests;
      existing.uncached_input_tokens += b.uncached_input_tokens;
      existing.cache_read_tokens += b.cache_read_tokens;
      existing.cache_write_tokens += b.cache_write_tokens;
      existing.non_reasoning_output_tokens += b.non_reasoning_output_tokens;
      existing.reasoning_tokens += b.reasoning_tokens;
      existing.unclassified_tokens += b.unclassified_tokens;
      existing.total_tokens += b.total_tokens;
    }
  }

  return Array.from(grouped.values()).slice(-12);
}

export function utf8ByteLength(str: string): number {
  return new TextEncoder().encode(str).length;
}

import type { CurrencyCode, LocaleCode, PeriodPreset } from '@/types/api'

export interface ToolMeta {
  id: string
  label: string
  color: string
  darkColor: string
}

export const ALL_TOOLS: ToolMeta[] = [
  { id: 'claudecode', label: 'Claude Code', color: '#171717', darkColor: '#EDEDED' },
  { id: 'codex', label: 'Codex CLI', color: '#0070F3', darkColor: '#3291FF' },
  { id: 'gemini', label: 'Gemini CLI', color: '#45A557', darkColor: '#45A557' },
  { id: 'opencode', label: 'OpenCode', color: '#F5A623', darkColor: '#F5A623' },
  { id: 'antigravity', label: 'Antigravity', color: '#6E56CF', darkColor: '#8B75F8' },
  { id: 'minimaxcode', label: 'MiniMax Code', color: '#0D9488', darkColor: '#2DD4BF' },
  { id: 'cline', label: 'Cline', color: '#525252', darkColor: '#A1A1A1' },
  { id: 'roocode', label: 'Roo Code', color: '#737373', darkColor: '#8F8F8F' },
  { id: 'cursor', label: 'Cursor', color: '#D97706', darkColor: '#F59E0B' },
  { id: 'copilot', label: 'Copilot Chat', color: '#8F8F8F', darkColor: '#666666' },
]

export const TOOL_MAP: Record<string, ToolMeta> = Object.fromEntries(ALL_TOOLS.map((t) => [t.id, t]))

export const SERIES_PALETTE_LIGHT = ['#171717', '#0070F3', '#45A557', '#F5A623', '#6E56CF', '#8F8F8F']
export const SERIES_PALETTE_DARK = ['#EDEDED', '#3291FF', '#45A557', '#F5A623', '#8B75F8', '#666666']

export function toolLabel(tool: string): string {
  return TOOL_MAP[tool]?.label ?? tool
}

export function formatCost(
  usd: number,
  currency: CurrencyCode = 'USD',
  cnyRate = 7.25,
  withTilde = false,
): string {
  const rate = currency === 'CNY' && cnyRate > 0 ? cnyRate : 1
  const val = (Number.isFinite(usd) ? usd : 0) * rate
  const sym = currency === 'CNY' ? '¥' : '$'
  let body: string
  if (val > 0 && val < 0.01) {
    body = val.toFixed(4)
  } else {
    body = val.toFixed(2)
  }
  return `${sym}${body}${withTilde ? '~' : ''}`
}

export function formatTokens(n: number): string {
  const v = Number.isFinite(n) ? Math.max(0, n) : 0
  if (v >= 1_000_000_000) return `${(v / 1_000_000_000).toFixed(2)}B`
  if (v >= 1_000_000) return `${(v / 1_000_000).toFixed(2)}M`
  if (v >= 1_000) return `${(v / 1_000).toFixed(1)}K`
  return String(Math.round(v))
}

export function formatDelta(pct: number): string {
  if (!Number.isFinite(pct) || Math.abs(pct) < 0.05) return '0%'
  const sign = pct > 0 ? '+' : ''
  return `${sign}${pct.toFixed(1)}%`
}

export function formatDuration(sec: number): string {
  const s = Math.max(0, Math.round(sec))
  const h = Math.floor(s / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (h > 0) return `${h}h ${m}m`
  if (m > 0) return `${m}m`
  return '<1m'
}

export function formatShortTime(ms: number, locale: LocaleCode): string {
  if (!ms) return '—'
  const d = new Date(ms)
  const now = new Date()
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate()
  if (sameDay) {
    return d.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit', hour12: false })
  }
  return `${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')} ${String(
    d.getHours(),
  ).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

export function formatFullTime(ms: number, locale: LocaleCode): string {
  if (!ms) return '—'
  return new Date(ms).toLocaleString(locale, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

export function formatRelativeTime(ms: number, locale: LocaleCode): string {
  if (!ms) return '—'
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000))
  if (diffSec < 60) return locale === 'zh-CN' ? '刚刚' : 'just now'
  const mins = Math.floor(diffSec / 60)
  if (mins < 60) return locale === 'zh-CN' ? `${mins} 分钟前` : `${mins}m ago`
  const hrs = Math.floor(mins / 60)
  if (hrs < 24) return locale === 'zh-CN' ? `${hrs} 小时前` : `${hrs}h ago`
  const days = Math.floor(hrs / 24)
  return locale === 'zh-CN' ? `${days} 天前` : `${days}d ago`
}

export function toLocalDayKey(d: Date): string {
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

export function computePeriodRange(
  period: PeriodPreset,
  customDay?: string | null,
  now = new Date(),
): { fromMS: number; toMS: number; granularity: 'hour' | 'day' | 'month'; labelKey: string } {
  if (customDay && /^\d{4}-\d{2}-\d{2}$/.test(customDay)) {
    const [y, m, d] = customDay.split('-').map(Number)
    const start = new Date(y, m - 1, d, 0, 0, 0, 0)
    const end = new Date(y, m - 1, d, 23, 59, 59, 999)
    return {
      fromMS: start.getTime(),
      toMS: end.getTime(),
      granularity: 'hour',
      labelKey: customDay,
    }
  }

  const endOfToday = now.getTime()
  const startOfToday = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 0, 0, 0, 0)

  switch (period) {
    case 'today':
      return {
        fromMS: startOfToday.getTime(),
        toMS: endOfToday,
        granularity: 'hour',
        labelKey: 'filter.today',
      }
    case '7d': {
      const start = new Date(startOfToday)
      start.setDate(start.getDate() - 6)
      return {
        fromMS: start.getTime(),
        toMS: endOfToday,
        granularity: 'day',
        labelKey: 'filter.days7',
      }
    }
    case 'year': {
      const start = new Date(now.getFullYear(), 0, 1, 0, 0, 0, 0)
      return {
        fromMS: start.getTime(),
        toMS: endOfToday,
        granularity: 'month',
        labelKey: 'filter.year',
      }
    }
    case 'all':
      return {
        fromMS: 0,
        toMS: endOfToday,
        granularity: 'month',
        labelKey: 'filter.all',
      }
    case '30d':
    default: {
      const start = new Date(startOfToday)
      start.setDate(start.getDate() - 29)
      return {
        fromMS: start.getTime(),
        toMS: endOfToday,
        granularity: 'day',
        labelKey: 'filter.days30',
      }
    }
  }
}

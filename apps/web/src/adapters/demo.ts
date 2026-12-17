import type {
  BudgetRule,
  CollectorConfigUpdate,
  CollectorStatus,
  CurrencyCode,
  DeviceSummary,
  HealthResponse,
  HeatmapDay,
  HeatmapResponse,
  ModelSummary,
  OverviewResponse,
  PricingOverride,
  PricingRate,
  PricingResponse,
  SessionDetailResponse,
  SessionsQuery,
  SessionsResponse,
  SessionSummary,
  SSEEventPayload,
  SyncConfig,
  SyncStatusResponse,
  SyncTestResult,
  SyncTriggerResult,
  TimeseriesPoint,
  TimeseriesQuery,
  TraySummary,
  UsageEvent,
  UsageQuery,
  WindowBlock,
  WindowResponse,
} from '@/types/api'
import { toLocalDayKey } from '@/utils/format'
import type { DataAdapter } from './types'

interface DemoSeed {
  devices: DeviceSummary[]
  events: UsageEvent[]
  collectors: CollectorStatus[]
  rates: PricingRate[]
  overrides: PricingOverride[]
  budgets: BudgetRule[]
  syncConfig: SyncConfig
  cnyRate: number
  currency: CurrencyCode
}

function buildDemoSeed(): DemoSeed {
  const now = Date.now()
  const hour = 3600_000
  const day = 24 * hour

  const devices: DeviceSummary[] = [
    {
      device_id: 'dev-win-workstation',
      device_name: 'win-workstation',
      os: 'windows',
      arch: 'amd64',
      is_local: true,
      last_seen_ms: now - 12 * 60_000,
      last_synced_ms: now - 4 * 60_000,
      event_count: 0,
      tool_count: 4,
      total_tokens: 0,
      cost_usd: 0,
    },
    {
      device_id: 'dev-mbp-m3',
      device_name: 'macbook-pro',
      os: 'darwin',
      arch: 'arm64',
      is_local: false,
      last_seen_ms: now - 3 * hour,
      last_synced_ms: now - 18 * 60_000,
      event_count: 0,
      tool_count: 3,
      total_tokens: 0,
      cost_usd: 0,
    },
    {
      device_id: 'dev-wsl-box',
      device_name: 'wsl-dev',
      os: 'linux',
      arch: 'amd64',
      is_local: false,
      last_seen_ms: now - 26 * hour,
      last_synced_ms: now - 45 * 60_000,
      event_count: 0,
      tool_count: 2,
      total_tokens: 0,
      cost_usd: 0,
    },
  ]

  const specs: Array<{
    device: string
    tool: string
    model: string
    provider: string
    project: string
    inTok: number
    outTok: number
    crTok: number
    cwTok: number
    rsTok: number
    cost: number
    est?: boolean
  }> = [
    {
      device: 'dev-win-workstation',
      tool: 'antigravity',
      model: 'gemini-3-pro',
      provider: 'google',
      project: 'usagesc-system',
      inTok: 42_000,
      outTok: 8_400,
      crTok: 210_000,
      cwTok: 0,
      rsTok: 3_200,
      cost: 0.31,
    },
    {
      device: 'dev-win-workstation',
      tool: 'minimaxcode',
      model: 'minimax-m2.5',
      provider: 'minimax',
      project: 'usagesc-system',
      inTok: 55_000,
      outTok: 11_000,
      crTok: 180_000,
      cwTok: 14_000,
      rsTok: 0,
      cost: 0.041,
    },
    {
      device: 'dev-mbp-m3',
      tool: 'claudecode',
      model: 'claude-sonnet-4-5',
      provider: 'anthropic',
      project: 'edge-router',
      inTok: 28_000,
      outTok: 6_200,
      crTok: 310_000,
      cwTok: 24_000,
      rsTok: 0,
      cost: 0.36,
    },
    {
      device: 'dev-win-workstation',
      tool: 'codex',
      model: 'gpt-5-codex',
      provider: 'openai',
      project: 'usagesc-system',
      inTok: 34_000,
      outTok: 9_100,
      crTok: 140_000,
      cwTok: 0,
      rsTok: 4_500,
      cost: 0.2,
    },
    {
      device: 'dev-wsl-box',
      tool: 'opencode',
      model: 'deepseek-r1',
      provider: 'deepseek',
      project: 'log-indexer',
      inTok: 48_000,
      outTok: 12_400,
      crTok: 95_000,
      cwTok: 0,
      rsTok: 8_200,
      cost: 0.085,
    },
    {
      device: 'dev-mbp-m3',
      tool: 'cursor',
      model: 'cursor-auto',
      provider: 'cursor',
      project: 'design-kit',
      inTok: 18_000,
      outTok: 3_900,
      crTok: 0,
      cwTok: 0,
      rsTok: 0,
      cost: 0.05,
      est: true,
    },
  ]

  const events: UsageEvent[] = []
  let seq = 1
  for (let d = 55; d >= 0; d--) {
    const count = d === 0 ? 5 : d % 7 === 0 ? 1 : (d % 4) + 1
    for (let i = 0; i < count; i++) {
      const sp = specs[(d + i) % specs.length]
      const ts = d === 0 ? now - (i * 42 + 12) * 60_000 : now - d * day - (i * 2 + 1) * hour
      const dt = new Date(ts)
      const factor = 0.7 + ((d * 3 + i) % 7) * 0.14
      const inT = Math.round(sp.inTok * factor)
      const outT = Math.round(sp.outTok * factor)
      const crT = Math.round(sp.crTok * factor)
      const cwT = Math.round(sp.cwTok * factor)
      const rsT = Math.round(sp.rsTok * factor)
      const cost = Number((sp.cost * factor).toFixed(4))
      const sessIdx = Math.floor(d / 2) * 3 + (i % 2)

      events.push({
        id: seq++,
        device_id: sp.device,
        tool: sp.tool,
        external_id: `demo-${d}-${i}`,
        timestamp_ms: ts,
        month_key: `${dt.getUTCFullYear()}-${String(dt.getUTCMonth() + 1).padStart(2, '0')}`,
        day_key: toLocalDayKey(dt),
        session_id_hash: `demo${sp.tool.slice(0, 3)}${String(sessIdx).padStart(4, '0')}a8f`,
        project_tag: sp.project,
        model: sp.model,
        provider: sp.provider,
        input_tokens: inT,
        output_tokens: outT,
        cache_read_tokens: crT,
        cache_write_tokens: cwT,
        reasoning_tokens: rsT,
        computed_cost_usd: cost,
        is_estimated: Boolean(sp.est),
        estimation_method: sp.est ? 'char_heuristic_v1' : '',
        updated_at_ms: ts,
      })
    }
  }

  for (const dev of devices) {
    const mine = events.filter((e) => e.device_id === dev.device_id)
    dev.event_count = mine.length
    dev.total_tokens = mine.reduce((acc, e) => acc + eventTokens(e), 0)
    dev.cost_usd = mine.reduce((acc, e) => acc + e.computed_cost_usd, 0)
  }

  const collectors: CollectorStatus[] = [
    { tool: 'claudecode', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 24, last_scan_ms: now - 25_000, last_duration_ms: 4, events_ingested: 42 },
    { tool: 'codex', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 18, last_scan_ms: now - 25_000, last_duration_ms: 3, events_ingested: 28 },
    { tool: 'gemini', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 6, last_scan_ms: now - 25_000, last_duration_ms: 1, events_ingested: 12 },
    { tool: 'opencode', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 1, last_scan_ms: now - 25_000, last_duration_ms: 2, events_ingested: 19 },
    { tool: 'antigravity', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 4, last_scan_ms: now - 25_000, last_duration_ms: 6, events_ingested: 36 },
    { tool: 'minimaxcode', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 14, last_scan_ms: now - 25_000, last_duration_ms: 5, events_ingested: 31 },
    { tool: 'cline', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 0, last_scan_ms: now - 25_000, last_duration_ms: 0, events_ingested: 0 },
    { tool: 'roocode', enabled: true, allow_estimation: false, supports_estimation: false, file_count: 0, last_scan_ms: now - 25_000, last_duration_ms: 0, events_ingested: 0 },
    { tool: 'cursor', enabled: true, allow_estimation: true, supports_estimation: true, file_count: 3, last_scan_ms: now - 25_000, last_duration_ms: 4, events_ingested: 15 },
    { tool: 'copilot', enabled: true, allow_estimation: true, supports_estimation: true, file_count: 0, last_scan_ms: now - 25_000, last_duration_ms: 1, events_ingested: 0 },
  ]

  const rates: PricingRate[] = [
    { model_pattern: 'claude-sonnet-4-5', provider: 'anthropic', input_per_1m: 3.0, output_per_1m: 15.0, cache_read_per_1m: 0.3, cache_write_per_1m: 3.75, reasoning_per_1m: 15.0, source: 'builtin', updated_at_ms: now },
    { model_pattern: 'gemini-3-pro', provider: 'google', input_per_1m: 2.0, output_per_1m: 12.0, cache_read_per_1m: 0.5, cache_write_per_1m: 2.0, reasoning_per_1m: 12.0, source: 'builtin', updated_at_ms: now },
    { model_pattern: 'gpt-5-codex', provider: 'openai', input_per_1m: 1.25, output_per_1m: 10.0, cache_read_per_1m: 0.125, cache_write_per_1m: 1.25, reasoning_per_1m: 10.0, source: 'builtin', updated_at_ms: now },
    { model_pattern: 'minimax-m2.5', provider: 'minimax', input_per_1m: 0.3, output_per_1m: 1.2, cache_read_per_1m: 0.03, cache_write_per_1m: 0.375, reasoning_per_1m: 1.2, source: 'builtin', updated_at_ms: now },
    { model_pattern: 'deepseek-r1', provider: 'deepseek', input_per_1m: 0.55, output_per_1m: 2.19, cache_read_per_1m: 0.14, cache_write_per_1m: 0.55, reasoning_per_1m: 2.19, source: 'builtin', updated_at_ms: now },
  ]

  return {
    devices,
    events,
    collectors,
    rates,
    overrides: [{ id: 1, tool: 'opencode', model_pattern: 'deepseek-*', multiplier: 0.5, priority: 10 }],
    budgets: [{ id: 1, name: 'Daily spend cap', period: 'daily', scope_tool: '*', metric: 'cost_usd', limit_value: 25, warn_percent: 80, enabled: true }],
    syncConfig: { provider: 'github', endpoint: 'https://api.github.com', repo: 'demo/usagesc-sync', branch: 'main', root_path: 'usagesc', sync_interval_min: 15, sync_on_startup: true, e2ee_enabled: true },
    cnyRate: 7.25,
    currency: 'USD',
  }
}

function eventTokens(e: UsageEvent): number {
  return e.input_tokens + e.output_tokens + e.cache_read_tokens + e.cache_write_tokens + e.reasoning_tokens
}

export class DemoAdapter implements DataAdapter {
  readonly mode = 'demo' as const
  private seed: DemoSeed
  private pricingUpdatedAtMS = Date.now() - 300_000

  constructor() {
    this.seed = buildDemoSeed()
  }

  private filterEvents(q: UsageQuery): UsageEvent[] {
    return this.seed.events.filter((e) => {
      if (q.from && e.timestamp_ms < q.from) return false
      if (q.to && e.timestamp_ms > q.to) return false
      if (q.device && q.device !== 'all' && e.device_id !== q.device) return false
      if (q.tool && q.tool !== 'all' && e.tool !== q.tool) return false
      if (q.include_est === false && e.is_estimated) return false
      return true
    })
  }

  async health(): Promise<HealthResponse> {
    return { ok: true, version: '0.1.0-demo', uptime_sec: 3600 }
  }

  async getTraySummary(currency?: string): Promise<TraySummary> {
    const now = new Date()
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime()
    const todayEvents = this.filterEvents({ from: start, to: Date.now(), include_est: true })
    const win = await this.getWindow(5, 'all', true)
    const cur = (currency as CurrencyCode) || this.seed.currency
    const rate = cur === 'CNY' ? this.seed.cnyRate : 1
    const cost = todayEvents.reduce((s, e) => s + e.computed_cost_usd, 0)
    const inT = todayEvents.reduce((s, e) => s + e.input_tokens, 0)
    const crT = todayEvents.reduce((s, e) => s + e.cache_read_tokens, 0)
    const cacheHit = inT + crT > 0 ? Math.round((crT / (inT + crT)) * 1000) / 10 : 0
    return {
      today_cost_usd: cost,
      today_cost_display: cost * rate,
      today_tokens: todayEvents.reduce((s, e) => s + eventTokens(e), 0),
      today_cache_hit_rate: cacheHit,
      currency: cur,
      has_estimated: todayEvents.some((e) => e.is_estimated),
      active_window: win.active,
      sync_provider: this.seed.syncConfig.provider,
      last_synced_ms: Date.now() - 240_000,
      sync_status: 'ok',
    }
  }

  async getOverview(query: UsageQuery): Promise<OverviewResponse> {
    const evs = this.filterEvents(query)
    const cur = query.currency || this.seed.currency
    const rate = cur === 'CNY' ? this.seed.cnyRate : 1
    let totalCost = 0
    let inT = 0
    let outT = 0
    let crT = 0
    let cwT = 0
    let rsT = 0
    let estCnt = 0
    const sess = new Set<string>()
    for (const e of evs) {
      totalCost += e.computed_cost_usd
      inT += e.input_tokens
      outT += e.output_tokens
      crT += e.cache_read_tokens
      cwT += e.cache_write_tokens
      rsT += e.reasoning_tokens
      if (e.is_estimated) estCnt++
      sess.add(e.session_id_hash)
    }
    const totalTok = inT + outT + crT + cwT + rsT
    const cacheHit = inT + crT > 0 ? Math.round((crT / (inT + crT)) * 1000) / 10 : 0
    const cacheSaved = (crT / 1_000_000) * 2.25
    const win = await this.getWindow(5, query.tool, query.include_est)

    let prevCost = 0
    let prevTok = 0
    if (query.from && query.from > 0 && query.to && query.to > query.from) {
      const span = query.to - query.from + 1
      const prev = this.filterEvents({ ...query, from: query.from - span, to: query.from - 1 })
      prevCost = prev.reduce((s, e) => s + e.computed_cost_usd, 0)
      prevTok = prev.reduce((s, e) => s + eventTokens(e), 0)
    }

    return {
      from_ms: query.from ?? 0,
      to_ms: query.to ?? Date.now(),
      currency: cur,
      currency_rate: rate,
      total_cost_usd: totalCost,
      total_cost_display: totalCost * rate,
      prev_cost_usd: prevCost,
      cost_delta_pct: prevCost > 0 ? Math.round(((totalCost - prevCost) / prevCost) * 1000) / 10 : 0,
      total_tokens: totalTok,
      input_tokens: inT,
      output_tokens: outT,
      cache_read_tokens: crT,
      cache_write_tokens: cwT,
      reasoning_tokens: rsT,
      tokens_delta_pct: prevTok > 0 ? Math.round(((totalTok - prevTok) / prevTok) * 1000) / 10 : 0,
      cache_hit_rate: cacheHit,
      cache_saved_usd: cacheSaved,
      exact_ratio: evs.length > 0 ? (evs.length - estCnt) / evs.length : 1,
      has_estimated: estCnt > 0,
      event_count: evs.length,
      session_count: sess.size,
      active_window: win.active,
    }
  }

  async getTimeseries(query: TimeseriesQuery): Promise<TimeseriesPoint[]> {
    const evs = this.filterEvents(query)
    const map = new Map<string, TimeseriesPoint>()
    for (const e of evs) {
      const d = new Date(e.timestamp_ms)
      let bucket = e.day_key
      if (query.granularity === 'hour') {
        bucket = `${e.day_key} ${String(d.getHours()).padStart(2, '0')}:00`
      } else if (query.granularity === 'month') {
        bucket = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`
      }
      const grp =
        query.group_by === 'model' ? e.model : query.group_by === 'device' ? e.device_id : e.tool
      const key = `${bucket}__${grp}`
      const cur = map.get(key) ?? {
        bucket,
        group: grp,
        cost_usd: 0,
        total_tokens: 0,
        input_tokens: 0,
        output_tokens: 0,
        cache_read_tokens: 0,
        cache_write_tokens: 0,
        reasoning_tokens: 0,
        has_estimated: false,
      }
      cur.cost_usd += e.computed_cost_usd
      cur.input_tokens += e.input_tokens
      cur.output_tokens += e.output_tokens
      cur.cache_read_tokens += e.cache_read_tokens
      cur.cache_write_tokens += e.cache_write_tokens
      cur.reasoning_tokens += e.reasoning_tokens
      cur.total_tokens += eventTokens(e)
      cur.has_estimated = cur.has_estimated || e.is_estimated
      map.set(key, cur)
    }
    return [...map.values()].sort((a, b) => a.bucket.localeCompare(b.bucket))
  }

  async getHeatmap(year: number, query: UsageQuery): Promise<HeatmapResponse> {
    const start = new Date(year, 0, 1, 0, 0, 0, 0)
    const end = new Date(year + 1, 0, 1, 0, 0, 0, 0).getTime() - 1
    const evs = this.filterEvents({ ...query, from: start.getTime(), to: end })
    const dayTotals = new Map<string, HeatmapDay>()
    for (const e of evs) {
      const cur = dayTotals.get(e.day_key) ?? {
        day_key: e.day_key,
        cost_usd: 0,
        total_tokens: 0,
        event_count: 0,
        level: 0,
        has_estimated: false,
      }
      cur.cost_usd += e.computed_cost_usd
      cur.total_tokens += eventTokens(e)
      cur.event_count += 1
      cur.has_estimated = cur.has_estimated || e.is_estimated
      dayTotals.set(e.day_key, cur)
    }
    const nonZero = [...dayTotals.values()].map((d) => d.total_tokens).sort((a, b) => a - b)
    const q1 = nonZero[Math.floor(nonZero.length / 4)] ?? 0
    const q2 = nonZero[Math.floor(nonZero.length / 2)] ?? 0
    const q3 = nonZero[Math.floor((nonZero.length * 3) / 4)] ?? 0

    const days: HeatmapDay[] = []
    let active = 0
    let longest = 0
    let streak = 0
    for (let cur = new Date(start); cur.getFullYear() === year; cur.setDate(cur.getDate() + 1)) {
      const k = toLocalDayKey(cur)
      const item = dayTotals.get(k) ?? { day_key: k, cost_usd: 0, total_tokens: 0, event_count: 0, level: 0, has_estimated: false }
      if (item.total_tokens > 0) {
        active++
        streak++
        longest = Math.max(longest, streak)
        item.level = item.total_tokens <= q1 ? 1 : item.total_tokens <= q2 ? 2 : item.total_tokens <= q3 ? 3 : 4
      } else {
        streak = 0
        item.level = 0
      }
      days.push(item)
    }
    return { year, days, active_days: active, longest_streak: longest }
  }

  private buildSessionList(evs: UsageEvent[]): SessionSummary[] {
    const devMap = new Map(this.seed.devices.map((d) => [d.device_id, d.device_name]))
    const map = new Map<string, SessionSummary>()
    for (const e of evs) {
      const cur = map.get(e.session_id_hash) ?? {
        session_id_hash: e.session_id_hash,
        device_id: e.device_id,
        device_name: devMap.get(e.device_id) ?? e.device_id,
        tool: e.tool,
        project_tag: e.project_tag,
        primary_model: e.model,
        first_seen_ms: e.timestamp_ms,
        last_seen_ms: e.timestamp_ms,
        turn_count: 0,
        input_tokens: 0,
        output_tokens: 0,
        cache_read_tokens: 0,
        cache_write_tokens: 0,
        reasoning_tokens: 0,
        total_tokens: 0,
        cache_hit_rate: 0,
        cost_usd: 0,
        has_estimated: false,
      }
      cur.first_seen_ms = Math.min(cur.first_seen_ms, e.timestamp_ms)
      cur.last_seen_ms = Math.max(cur.last_seen_ms, e.timestamp_ms)
      cur.primary_model = e.model
      cur.turn_count++
      cur.input_tokens += e.input_tokens
      cur.output_tokens += e.output_tokens
      cur.cache_read_tokens += e.cache_read_tokens
      cur.cache_write_tokens += e.cache_write_tokens
      cur.reasoning_tokens += e.reasoning_tokens
      cur.total_tokens += eventTokens(e)
      cur.cost_usd += e.computed_cost_usd
      cur.has_estimated = cur.has_estimated || e.is_estimated
      map.set(e.session_id_hash, cur)
    }
    return [...map.values()].map((s) => ({
      ...s,
      cache_hit_rate:
        s.input_tokens + s.cache_read_tokens > 0
          ? Math.round((s.cache_read_tokens / (s.input_tokens + s.cache_read_tokens)) * 1000) / 10
          : 0,
    }))
  }

  async getSessions(query: SessionsQuery): Promise<SessionsResponse> {
    const evs = this.filterEvents(query)
    let list = this.buildSessionList(evs)
    if (query.search?.trim()) {
      const q = query.search.trim().toLowerCase()
      list = list.filter(
        (s) =>
          s.primary_model.toLowerCase().includes(q) ||
          s.project_tag.toLowerCase().includes(q) ||
          s.tool.toLowerCase().includes(q) ||
          s.session_id_hash.toLowerCase().includes(q),
      )
    }
    if (query.sort === 'cost') list.sort((a, b) => b.cost_usd - a.cost_usd)
    else if (query.sort === 'tokens') list.sort((a, b) => b.total_tokens - a.total_tokens)
    else list.sort((a, b) => b.last_seen_ms - a.last_seen_ms)

    const page = query.page || 1
    const limit = query.limit || 20
    const start = (page - 1) * limit
    return {
      items: list.slice(start, start + limit),
      total_count: list.length,
      page,
      limit,
    }
  }

  async getSessionDetail(sessionHash: string, includeEst = true): Promise<SessionDetailResponse> {
    const evs = this.seed.events
      .filter((e) => e.session_id_hash === sessionHash && (includeEst || !e.is_estimated))
      .sort((a, b) => a.timestamp_ms - b.timestamp_ms)
    const summary = this.buildSessionList(evs)[0] ?? {
      session_id_hash: sessionHash,
      device_id: '',
      device_name: '',
      tool: '',
      project_tag: '',
      primary_model: '',
      first_seen_ms: 0,
      last_seen_ms: 0,
      turn_count: 0,
      input_tokens: 0,
      output_tokens: 0,
      cache_read_tokens: 0,
      cache_write_tokens: 0,
      reasoning_tokens: 0,
      total_tokens: 0,
      cache_hit_rate: 0,
      cost_usd: 0,
      has_estimated: false,
    }
    return { summary, events: evs }
  }

  async getWindow(windowHours = 5, tool?: string, includeEst = true): Promise<WindowResponse> {
    const now = Date.now()
    const winMS = windowHours * 3600_000
    const evs = this.filterEvents({ from: now - 24 * 3600_000, to: now, tool, include_est: includeEst }).sort(
      (a, b) => a.timestamp_ms - b.timestamp_ms,
    )
    const blocks: WindowBlock[] = []
    let curStart = 0
    let curEnd = 0
    let curEvents: UsageEvent[] = []
    const flush = () => {
      if (curEvents.length === 0) return
      const totTok = curEvents.reduce((s, e) => s + eventTokens(e), 0)
      const totCost = curEvents.reduce((s, e) => s + e.computed_cost_usd, 0)
      const isAct = now <= curEnd
      const elapsed = Math.max(60, Math.floor((Math.min(now, curEnd) - curStart) / 1000))
      const rem = isAct ? Math.max(0, Math.floor((curEnd - now) / 1000)) : 0
      const burnMin = totTok / (elapsed / 60)
      const burnHr = totCost / (elapsed / 3600)
      blocks.push({
        start_ms: curStart,
        end_ms: curEnd,
        is_active: isAct,
        remaining_sec: rem,
        elapsed_sec: elapsed,
        total_tokens: totTok,
        cost_usd: totCost,
        event_count: curEvents.length,
        burn_tokens_per_min: burnMin,
        burn_usd_per_hour: burnHr,
        projected_tokens: isAct ? Math.round(burnMin * windowHours * 60) : totTok,
        projected_cost_usd: isAct ? burnHr * windowHours : totCost,
        has_estimated: curEvents.some((e) => e.is_estimated),
      })
    }
    for (const e of evs) {
      if (curEvents.length === 0 || e.timestamp_ms >= curEnd) {
        flush()
        const d = new Date(e.timestamp_ms)
        d.setMinutes(0, 0, 0)
        curStart = d.getTime()
        curEnd = curStart + winMS
        curEvents = [e]
      } else {
        curEvents.push(e)
      }
    }
    flush()
    const reversed = blocks.reverse()
    return {
      window_hours: windowHours,
      active: reversed.find((b) => b.is_active),
      recent: reversed,
    }
  }

  async getDevices(includeEst = true): Promise<DeviceSummary[]> {
    return this.seed.devices.map((d) => {
      const evs = this.filterEvents({ device: d.device_id, include_est: includeEst })
      return {
        ...d,
        event_count: evs.length,
        total_tokens: evs.reduce((s, e) => s + eventTokens(e), 0),
        cost_usd: evs.reduce((s, e) => s + e.computed_cost_usd, 0),
      }
    })
  }

  async getModels(query: UsageQuery): Promise<ModelSummary[]> {
    const evs = this.filterEvents(query)
    const map = new Map<string, ModelSummary>()
    for (const e of evs) {
      const cur = map.get(e.model) ?? {
        model: e.model,
        provider: e.provider,
        request_count: 0,
        total_tokens: 0,
        input_tokens: 0,
        output_tokens: 0,
        cache_read_tokens: 0,
        cache_hit_rate: 0,
        effective_per_1m: 0,
        cost_usd: 0,
        has_estimated: false,
      }
      cur.request_count++
      cur.input_tokens += e.input_tokens
      cur.output_tokens += e.output_tokens
      cur.cache_read_tokens += e.cache_read_tokens
      cur.total_tokens += eventTokens(e)
      cur.cost_usd += e.computed_cost_usd
      cur.has_estimated = cur.has_estimated || e.is_estimated
      map.set(e.model, cur)
    }
    return [...map.values()]
      .map((m) => ({
        ...m,
        cache_hit_rate:
          m.input_tokens + m.cache_read_tokens > 0
            ? Math.round((m.cache_read_tokens / (m.input_tokens + m.cache_read_tokens)) * 1000) / 10
            : 0,
        effective_per_1m: m.total_tokens > 0 ? (m.cost_usd / m.total_tokens) * 1_000_000 : 0,
      }))
      .sort((a, b) => b.cost_usd - a.cost_usd)
  }

  async getCollectorsStatus(): Promise<CollectorStatus[]> {
    return this.seed.collectors.map((c) => ({ ...c }))
  }

  async updateCollector(tool: string, cfg: CollectorConfigUpdate): Promise<void> {
    const target = this.seed.collectors.find((c) => c.tool === tool)
    if (target) {
      target.enabled = cfg.enabled
      target.allow_estimation = cfg.allow_estimation
      target.custom_paths = cfg.custom_paths
    }
  }

  async getPricing(): Promise<PricingResponse> {
    return {
      currency: this.seed.currency,
      cny_rate: this.seed.cnyRate,
      rates: this.seed.rates,
      overrides: [...this.seed.overrides],
      source: 'litellm',
      updated_at_ms: this.pricingUpdatedAtMS,
      file_path: '~/.config/usagesc/pricing.json',
    }
  }

  async updatePricing(): Promise<{ updated: number; source: string; updated_at_ms?: number }> {
    this.pricingUpdatedAtMS = Date.now()
    return { updated: this.seed.rates.length, source: 'litellm', updated_at_ms: this.pricingUpdatedAtMS }
  }

  async putPricingOverrides(payload: { currency?: string; cny_rate?: number; overrides: PricingOverride[] }): Promise<void> {
    if (payload.currency === 'USD' || payload.currency === 'CNY') {
      this.seed.currency = payload.currency
    }
    if (payload.cny_rate && payload.cny_rate > 0) {
      this.seed.cnyRate = payload.cny_rate
    }
    this.seed.overrides = [...payload.overrides]
  }

  async getBudgets(): Promise<BudgetRule[]> {
    return [...this.seed.budgets]
  }

  async putBudgets(items: BudgetRule[]): Promise<void> {
    this.seed.budgets = [...items]
  }

  async getSyncConfig(): Promise<SyncConfig> {
    return { ...this.seed.syncConfig }
  }

  async putSyncConfig(cfg: SyncConfig): Promise<void> {
    this.seed.syncConfig = { ...cfg }
  }

  async getSyncStatus(): Promise<SyncStatusResponse> {
    return {
      provider: this.seed.syncConfig.provider,
      e2ee_enabled: this.seed.syncConfig.e2ee_enabled,
      status: 'ok',
      syncing: false,
      last_synced_ms: Date.now() - 120_000,
      dirty_months: 0,
    }
  }

  async testSyncConnection(payload?: { config?: SyncConfig }): Promise<SyncTestResult> {
    return {
      ok: true,
      provider: payload?.config?.provider ?? this.seed.syncConfig.provider,
      devices: this.seed.devices.length,
      latency_ms: 42,
    }
  }

  async triggerSync(): Promise<SyncTriggerResult> {
    return { ok: true, ingested: 0, dirty_months: 0, sync_note: 'demo mode' }
  }

  subscribeEvents(): () => void {
    return () => {}
  }
}

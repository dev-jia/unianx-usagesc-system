import type {
  BudgetRule,
  CollectorConfigUpdate,
  CollectorStatus,
  DeviceSummary,
  HealthResponse,
  HeatmapResponse,
  ModelSummary,
  OverviewResponse,
  PricingOverride,
  PricingResponse,
  SessionDetailResponse,
  SessionsQuery,
  SessionsResponse,
  SSEEventPayload,
  SyncConfig,
  SyncStatusResponse,
  SyncTestResult,
  SyncTriggerResult,
  TimeseriesPoint,
  TimeseriesQuery,
  TraySummary,
  UsageQuery,
  WindowResponse,
} from '@/types/api'
import type { DataAdapter } from './types'

export class ApiError extends Error {
  status: number
  code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

export interface EngineConnection {
  baseUrl: string
  token: string
}

const DEFAULT_API_BASE = 'http://127.0.0.1:18080'

export async function resolveInitialConnection(): Promise<EngineConnection> {
  if (typeof window !== 'undefined' && window.__TAURI_INTERNALS__) {
    try {
      const info = await window.__TAURI_INTERNALS__.invoke<{
        port: number
        token: string
      }>('get_engine_connection')
      if (info && info.port) {
        return {
          baseUrl: `http://127.0.0.1:${info.port}`,
          token: info.token ?? '',
        }
      }
    } catch {
      // Fall through to browser/localStorage credentials
    }
  }

  let storedBase = ''
  let storedToken = ''
  try {
    storedBase = localStorage.getItem('usagesc_api_base') ?? ''
    storedToken = localStorage.getItem('usagesc_api_token') ?? ''
  } catch {
    // ignore storage errors
  }

  const envBase = import.meta.env.VITE_API_BASE as string | undefined
  const envToken = import.meta.env.VITE_API_TOKEN as string | undefined

  return {
    baseUrl: normalizeBaseUrl(storedBase || envBase || DEFAULT_API_BASE),
    token: (storedToken || envToken || '').trim(),
  }
}

export function normalizeBaseUrl(raw: string): string {
  const s = raw.trim().replace(/\/+$/, '')
  return s || DEFAULT_API_BASE
}

function toSearchParams(params: Record<string, string | number | boolean | undefined>): string {
  const sp = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === '' || (k === 'device' && v === 'all') || (k === 'tool' && v === 'all')) {
      continue
    }
    sp.set(k, String(v))
  }
  const str = sp.toString()
  return str ? `?${str}` : ''
}

export function parseSseChunk(
  buffer: string,
  onEvent: (ev: SSEEventPayload) => void,
): string {
  const normalized = buffer.replace(/\r\n/g, '\n')
  const parts = normalized.split('\n\n')
  const rest = parts.pop() ?? ''

  for (const block of parts) {
    if (!block.trim()) continue
    let eventName = 'message'
    const dataLines: string[] = []
    for (const line of block.split('\n')) {
      if (line.startsWith('event:')) {
        eventName = line.slice(6).trim()
      } else if (line.startsWith('data:')) {
        dataLines.push(line.slice(5).trim())
      }
    }
    if (dataLines.length > 0) {
      try {
        const parsed = JSON.parse(dataLines.join('\n')) as Record<string, unknown>
        onEvent({ event: eventName, data: parsed })
      } catch {
        onEvent({ event: eventName, data: { raw: dataLines.join('\n') } })
      }
    }
  }
  return rest
}

export class LocalGoAdapter implements DataAdapter {
  readonly mode = 'desktop' as const
  private baseUrl: string
  private token: string

  constructor(conn: EngineConnection = { baseUrl: DEFAULT_API_BASE, token: '' }) {
    this.baseUrl = normalizeBaseUrl(conn.baseUrl)
    this.token = conn.token.trim()
  }

  setConnection(conn: EngineConnection) {
    this.baseUrl = normalizeBaseUrl(conn.baseUrl)
    this.token = conn.token.trim()
  }

  getConnection(): EngineConnection {
    return { baseUrl: this.baseUrl, token: this.token }
  }

  private async request<T>(path: string, init: RequestInit = {}): Promise<T> {
    const headers: Record<string, string> = {
      ...(init.headers as Record<string, string> | undefined),
    }
    if (this.token) {
      headers.Authorization = `Bearer ${this.token}`
    }
    if (init.body && !headers['Content-Type']) {
      headers['Content-Type'] = 'application/json'
    }

    const res = await fetch(`${this.baseUrl}${path}`, {
      ...init,
      headers,
    })

    if (!res.ok) {
      let code = `http_${res.status}`
      let message = res.statusText || `HTTP ${res.status}`
      try {
        const errBody = (await res.json()) as { error?: { code?: string; message?: string } }
        if (errBody?.error?.code) code = errBody.error.code
        if (errBody?.error?.message) message = errBody.error.message
      } catch {
        // ignore JSON parse errors
      }
      throw new ApiError(res.status, code, message)
    }

    return (await res.json()) as T
  }

  health(): Promise<HealthResponse> {
    return this.request<HealthResponse>('/api/v1/health')
  }

  getTraySummary(currency?: string): Promise<TraySummary> {
    const qs = toSearchParams({ currency })
    return this.request<TraySummary>(`/api/v1/tray-summary${qs}`)
  }

  getOverview(query: UsageQuery): Promise<OverviewResponse> {
    const qs = toSearchParams({
      from: query.from,
      to: query.to,
      device: query.device,
      tool: query.tool,
      include_est: query.include_est,
      currency: query.currency,
    })
    return this.request<OverviewResponse>(`/api/v1/overview${qs}`)
  }

  async getTimeseries(query: TimeseriesQuery): Promise<TimeseriesPoint[]> {
    const qs = toSearchParams({
      from: query.from,
      to: query.to,
      device: query.device,
      tool: query.tool,
      include_est: query.include_est,
      granularity: query.granularity,
      group_by: query.group_by,
    })
    const res = await this.request<{ items?: TimeseriesPoint[] }>(`/api/v1/timeseries${qs}`)
    return res.items ?? []
  }

  getHeatmap(year: number, query: UsageQuery): Promise<HeatmapResponse> {
    const qs = toSearchParams({
      year,
      device: query.device,
      tool: query.tool,
      include_est: query.include_est,
    })
    return this.request<HeatmapResponse>(`/api/v1/heatmap${qs}`)
  }

  async getSessions(query: SessionsQuery): Promise<SessionsResponse> {
    const qs = toSearchParams({
      from: query.from,
      to: query.to,
      device: query.device,
      tool: query.tool,
      include_est: query.include_est,
      search: query.search,
      sort: query.sort,
      page: query.page,
      limit: query.limit,
    })
    const res = await this.request<SessionsResponse>(`/api/v1/sessions${qs}`)
    return {
      ...res,
      items: res.items ?? [],
    }
  }

  async getSessionDetail(sessionHash: string, includeEst = true): Promise<SessionDetailResponse> {
    const qs = toSearchParams({ include_est: includeEst })
    const res = await this.request<SessionDetailResponse>(
      `/api/v1/sessions/${encodeURIComponent(sessionHash)}${qs}`,
    )
    return {
      ...res,
      events: res.events ?? [],
    }
  }

  async getWindow(windowHours = 5, tool?: string, includeEst = true): Promise<WindowResponse> {
    const qs = toSearchParams({
      window_hours: windowHours,
      tool,
      include_est: includeEst,
    })
    const res = await this.request<WindowResponse>(`/api/v1/window${qs}`)
    return {
      ...res,
      recent: res.recent ?? [],
    }
  }

  async getDevices(includeEst = true): Promise<DeviceSummary[]> {
    const qs = toSearchParams({ include_est: includeEst })
    const res = await this.request<{ items?: DeviceSummary[] }>(`/api/v1/devices${qs}`)
    return res.items ?? []
  }

  async getModels(query: UsageQuery): Promise<ModelSummary[]> {
    const qs = toSearchParams({
      from: query.from,
      to: query.to,
      device: query.device,
      tool: query.tool,
      include_est: query.include_est,
    })
    const res = await this.request<{ items?: ModelSummary[] }>(`/api/v1/models${qs}`)
    return res.items ?? []
  }

  async getCollectorsStatus(): Promise<CollectorStatus[]> {
    const res = await this.request<{ items?: CollectorStatus[] }>('/api/v1/collectors/status')
    return res.items ?? []
  }

  async updateCollector(tool: string, cfg: CollectorConfigUpdate): Promise<void> {
    await this.request(`/api/v1/collectors/${encodeURIComponent(tool)}`, {
      method: 'PUT',
      body: JSON.stringify(cfg),
    })
  }

  async getPricing(): Promise<PricingResponse> {
    const res = await this.request<PricingResponse>('/api/v1/pricing')
    return {
      ...res,
      rates: res.rates ?? [],
      overrides: res.overrides ?? [],
    }
  }

  updatePricing(): Promise<{ updated: number; source: string; updated_at_ms?: number }> {
    return this.request('/api/v1/pricing/update', {
      method: 'POST',
      body: JSON.stringify({ source: 'litellm' }),
    })
  }

  async putPricingOverrides(payload: {
    currency?: string
    cny_rate?: number
    overrides: PricingOverride[]
  }): Promise<void> {
    await this.request('/api/v1/pricing/overrides', {
      method: 'PUT',
      body: JSON.stringify(payload),
    })
  }

  async getBudgets(): Promise<BudgetRule[]> {
    const res = await this.request<{ items?: BudgetRule[] }>('/api/v1/budgets')
    return res.items ?? []
  }

  async putBudgets(items: BudgetRule[]): Promise<void> {
    await this.request('/api/v1/budgets', {
      method: 'PUT',
      body: JSON.stringify({ items }),
    })
  }

  getSyncConfig(): Promise<SyncConfig> {
    return this.request<SyncConfig>('/api/v1/sync/config')
  }

  async putSyncConfig(cfg: SyncConfig): Promise<void> {
    await this.request('/api/v1/sync/config', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    })
  }

  getSyncStatus(): Promise<SyncStatusResponse> {
    return this.request<SyncStatusResponse>('/api/v1/sync/status')
  }

  testSyncConnection(payload: {
    config?: SyncConfig
    secrets?: Record<string, string>
  } = {}): Promise<SyncTestResult> {
    return this.request<SyncTestResult>('/api/v1/sync/test', {
      method: 'POST',
      body: JSON.stringify(payload),
    })
  }

  triggerSync(opts: { scan?: boolean; push?: boolean; pull?: boolean; force?: boolean } = { scan: true }): Promise<SyncTriggerResult> {
    return this.request<SyncTriggerResult>('/api/v1/sync/trigger', {
      method: 'POST',
      body: JSON.stringify(opts),
    })
  }

  subscribeEvents(onEvent: (ev: SSEEventPayload) => void): () => void {
    const ctrl = new AbortController()
    let active = true

    const run = async () => {
      try {
        const headers: Record<string, string> = {}
        if (this.token) {
          headers.Authorization = `Bearer ${this.token}`
        }
        const res = await fetch(`${this.baseUrl}/api/v1/events/stream`, {
          headers,
          signal: ctrl.signal,
        })
        if (!res.ok || !res.body) return
        const reader = res.body.getReader()
        const decoder = new TextDecoder()
        let buffer = ''
        while (active) {
          const { value, done } = await reader.read()
          if (done) break
          buffer += decoder.decode(value, { stream: true })
          buffer = parseSseChunk(buffer, onEvent)
        }
      } catch {
        // Abort or disconnected daemon
      }
    }

    void run()
    return () => {
      active = false
      ctrl.abort()
    }
  }
}

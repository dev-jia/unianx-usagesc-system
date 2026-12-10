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

export interface DataAdapter {
  readonly mode: 'desktop' | 'demo'
  health(): Promise<HealthResponse>
  getTraySummary(currency?: string): Promise<TraySummary>
  getOverview(query: UsageQuery): Promise<OverviewResponse>
  getTimeseries(query: TimeseriesQuery): Promise<TimeseriesPoint[]>
  getHeatmap(year: number, query: UsageQuery): Promise<HeatmapResponse>
  getSessions(query: SessionsQuery): Promise<SessionsResponse>
  getSessionDetail(sessionHash: string, includeEst?: boolean): Promise<SessionDetailResponse>
  getWindow(windowHours?: number, tool?: string, includeEst?: boolean): Promise<WindowResponse>
  getDevices(includeEst?: boolean): Promise<DeviceSummary[]>
  getModels(query: UsageQuery): Promise<ModelSummary[]>
  getCollectorsStatus(): Promise<CollectorStatus[]>
  updateCollector(tool: string, cfg: CollectorConfigUpdate): Promise<void>
  getPricing(): Promise<PricingResponse>
  updatePricing(source: 'modelsdev' | 'litellm'): Promise<{ updated: number; source: string }>
  putPricingOverrides(payload: {
    currency?: string
    cny_rate?: number
    overrides: PricingOverride[]
  }): Promise<void>
  getBudgets(): Promise<BudgetRule[]>
  putBudgets(items: BudgetRule[]): Promise<void>
  getSyncConfig(): Promise<SyncConfig>
  putSyncConfig(cfg: SyncConfig): Promise<void>
  getSyncStatus(): Promise<SyncStatusResponse>
  testSyncConnection(payload?: {
    config?: SyncConfig
    secrets?: Record<string, string>
  }): Promise<SyncTestResult>
  triggerSync(opts?: { scan?: boolean; push?: boolean; pull?: boolean; force?: boolean }): Promise<SyncTriggerResult>
  subscribeEvents(onEvent: (ev: SSEEventPayload) => void): () => void
}

export type CurrencyCode = 'USD' | 'CNY'
export type PeriodPreset = 'today' | '7d' | '30d' | 'year' | 'all'
export type NavTab = 'overview' | 'sessions' | 'models' | 'settings'
export type { ColorPalette, ThemePreference } from '@/utils/themes'
export type ThemeMode = 'light' | 'dark'
export type LocaleCode = 'zh-CN' | 'en-US'

export interface UsageQuery {
  from?: number
  to?: number
  device?: string
  tool?: string
  include_est?: boolean
  currency?: CurrencyCode
}

export interface TimeseriesQuery extends UsageQuery {
  granularity?: 'hour' | 'day' | 'week' | 'month'
  group_by?: 'tool' | 'model' | 'device'
}

export interface SessionsQuery extends UsageQuery {
  search?: string
  sort?: 'time' | 'cost' | 'tokens'
  page?: number
  limit?: number
}

export interface WindowBlock {
  start_ms: number
  end_ms: number
  is_active: boolean
  remaining_sec: number
  elapsed_sec: number
  total_tokens: number
  cost_usd: number
  event_count: number
  burn_tokens_per_min: number
  burn_usd_per_hour: number
  projected_tokens: number
  projected_cost_usd: number
  has_estimated: boolean
}

export interface OverviewResponse {
  from_ms: number
  to_ms: number
  currency: CurrencyCode
  currency_rate: number
  total_cost_usd: number
  total_cost_display: number
  prev_cost_usd: number
  cost_delta_pct: number
  total_tokens: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number
  tokens_delta_pct: number
  cache_hit_rate: number
  cache_saved_usd: number
  exact_ratio: number
  has_estimated: boolean
  event_count: number
  session_count: number
  active_window?: WindowBlock
}

export interface TimeseriesPoint {
  bucket: string
  group: string
  cost_usd: number
  total_tokens: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number
  has_estimated: boolean
}

export interface HeatmapDay {
  day_key: string
  cost_usd: number
  total_tokens: number
  event_count: number
  level: number
  has_estimated: boolean
}

export interface HeatmapResponse {
  year: number
  days: HeatmapDay[]
  active_days: number
  longest_streak: number
}

export interface SessionSummary {
  session_id_hash: string
  device_id: string
  device_name: string
  tool: string
  project_tag: string
  primary_model: string
  first_seen_ms: number
  last_seen_ms: number
  turn_count: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number
  total_tokens: number
  cache_hit_rate: number
  cost_usd: number
  has_estimated: boolean
}

export interface SessionsResponse {
  items: SessionSummary[]
  total_count: number
  page: number
  limit: number
}

export interface UsageEvent {
  id?: number
  device_id: string
  tool: string
  external_id: string
  timestamp_ms: number
  month_key: string
  day_key: string
  session_id_hash: string
  project_tag: string
  model: string
  provider: string
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  reasoning_tokens: number
  native_cost_usd?: number
  computed_cost_usd: number
  is_estimated: boolean
  estimation_method?: string
  updated_at_ms: number
}

export interface SessionDetailResponse {
  summary: SessionSummary
  events: UsageEvent[]
}

export interface WindowResponse {
  window_hours: number
  active?: WindowBlock
  recent: WindowBlock[]
}

export interface DeviceSummary {
  device_id: string
  device_name: string
  os: string
  arch: string
  is_local: boolean
  last_seen_ms: number
  last_synced_ms: number
  event_count: number
  tool_count: number
  total_tokens: number
  cost_usd: number
}

export interface ModelSummary {
  model: string
  provider: string
  request_count: number
  total_tokens: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_hit_rate: number
  effective_per_1m: number
  cost_usd: number
  has_estimated: boolean
}

export interface TraySummary {
  today_cost_usd: number
  today_cost_display: number
  today_tokens: number
  today_cache_hit_rate?: number
  currency: CurrencyCode
  has_estimated: boolean
  active_window?: WindowBlock
  sync_provider: string
  last_synced_ms: number
  sync_status: string
}

export interface CollectorStatus {
  tool: string
  enabled: boolean
  allow_estimation: boolean
  supports_estimation: boolean
  custom_paths?: string[]
  discovered_paths?: string[]
  file_count: number
  last_scan_ms: number
  last_duration_ms: number
  events_ingested: number
  last_error?: string
}

export interface CollectorConfigUpdate {
  enabled: boolean
  allow_estimation: boolean
  custom_paths?: string[]
}

export interface PricingRate {
  model_pattern: string
  provider: string
  input_per_1m: number
  output_per_1m: number
  cache_read_per_1m: number
  cache_write_per_1m: number
  reasoning_per_1m: number
  source: string
  updated_at_ms: number
}

export interface PricingOverride {
  id?: number
  tool: string
  model_pattern: string
  multiplier: number
  input_per_1m?: number | null
  output_per_1m?: number | null
  cache_read_per_1m?: number | null
  cache_write_per_1m?: number | null
  priority: number
}

export interface PricingResponse {
  currency: CurrencyCode
  cny_rate: number
  rates: PricingRate[]
  overrides: PricingOverride[]
  source?: string
  updated_at_ms?: number
  file_path?: string
}

export interface BudgetRule {
  id?: number
  name: string
  period: 'daily' | 'monthly'
  scope_tool: string
  metric: 'cost_usd' | 'total_tokens'
  limit_value: number
  warn_percent: number
  enabled: boolean
}

export interface SyncConfig {
  provider: 'none' | 'webdav' | 'github' | 'gitea'
  endpoint: string
  repo: string
  branch: string
  root_path: string
  sync_interval_min: number
  sync_on_startup?: boolean
  e2ee_enabled: boolean
  key_check?: string
  insecure_tls?: boolean
}

export interface HealthResponse {
  ok: boolean
  version: string
  uptime_sec: number
}

export interface SyncTriggerResult {
  ok: boolean
  ingested: number
  dirty_months: number
  provider?: string
  pushed_shards?: number
  pushed_events?: number
  pulled_devices?: number
  pulled_shards?: number
  pulled_events?: number
  skipped_shards?: number
  deleted_stale?: number
  last_synced_ms?: number
  sync_note?: string
}

export interface SyncStatusResponse {
  provider: 'none' | 'webdav' | 'github' | 'gitea'
  e2ee_enabled: boolean
  status: string
  syncing: boolean
  last_synced_ms: number
  last_error?: string
  dirty_months: number
}

export interface SyncTestResult {
  ok: boolean
  provider: string
  devices: number
  latency_ms: number
}

export interface SSEEventPayload {
  event: string
  data: Record<string, unknown>
}

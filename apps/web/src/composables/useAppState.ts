import { computed, reactive, watch } from 'vue'
import { DemoAdapter } from '@/adapters/demo'
import { ApiError, LocalGoAdapter, normalizeBaseUrl, resolveInitialConnection } from '@/adapters/localGo'
import type { DataAdapter } from '@/adapters/types'
import type { ColorPalette, CurrencyCode, DeviceSummary, NavTab, PeriodPreset, SyncTriggerResult, ThemeMode, ThemePreference, UsageQuery } from '@/types/api'
import { computePeriodRange } from '@/utils/format'
import {
  PALETTE_STORAGE_KEY,
  parseColorPalette,
  parseThemePreference,
  readStoredThemePrefs,
  resolveThemeMode,
  THEME_STORAGE_KEY,
} from '@/utils/themes'

export interface ToastItem {
  id: number
  kind: 'info' | 'success' | 'warn' | 'error'
  message: string
}

const VALID_TABS: NavTab[] = ['overview', 'sessions', 'models', 'settings']

function parseHashTab(): NavTab {
  if (typeof window === 'undefined') return 'overview'
  const raw = window.location.hash.replace(/^#\/?/, '').split('?')[0] as NavTab
  return VALID_TABS.includes(raw) ? raw : 'overview'
}

function initialDebugMode(): boolean {
  try {
    return localStorage.getItem('usagesc_debug_mode') === '1'
  } catch {
    return false
  }
}

const initialPrefs = readStoredThemePrefs()

function applyTheme(resolved: ThemeMode, palette: ColorPalette) {
  if (typeof document !== 'undefined') {
    document.documentElement.dataset.theme = resolved
    document.documentElement.dataset.palette = palette
  }
}

function persistThemePreference(pref: ThemePreference) {
  try {
    localStorage.setItem(THEME_STORAGE_KEY, pref)
  } catch {
    // ignore
  }
}

function persistPalette(palette: ColorPalette) {
  try {
    localStorage.setItem(PALETTE_STORAGE_KEY, palette)
  } catch {
    // ignore
  }
}

const liveAdapter = new LocalGoAdapter()
const demoAdapter = new DemoAdapter()

export const appState = reactive({
  activeTab: parseHashTab() as NavTab,
  themePreference: initialPrefs.preference as ThemePreference,
  palette: initialPrefs.palette as ColorPalette,
  theme: initialPrefs.resolved as ThemeMode,
  debugMode: initialDebugMode(),
  period: '30d' as PeriodPreset,
  customDay: null as string | null,
  device: 'all',
  tool: 'all',
  includeEst: true,
  currency: 'USD' as CurrencyCode,
  cnyRate: 7.25,
  connectionMode: 'live' as 'live' | 'demo',
  connectionStatus: 'connecting' as 'connecting' | 'connected' | 'offline' | 'unauthorized',
  connectionError: '',
  apiBase: 'http://127.0.0.1:18080',
  apiToken: '',
  showConnectPanel: false,
  syncing: false,
  syncStatus: 'disabled',
  lastSyncedMS: 0,
  lastSyncError: '',
  dirtyMonths: 0,
  lastUpdatedMS: 0,
  refreshVersion: 0,
  devices: [] as DeviceSummary[],
  toasts: [] as ToastItem[],
})

let toastSeq = 1
let sseCleanup: (() => void) | null = null
let initialized = false

export function pushToast(message: string, kind: ToastItem['kind'] = 'info') {
  const id = toastSeq++
  appState.toasts.push({ id, kind, message })
  setTimeout(() => {
    const idx = appState.toasts.findIndex((t) => t.id === id)
    if (idx >= 0) appState.toasts.splice(idx, 1)
  }, 4000)
}

export function setTab(tab: NavTab) {
  appState.activeTab = tab
  if (typeof window !== 'undefined') {
    const nextHash = `#/${tab}`
    if (window.location.hash !== nextHash) {
      window.location.hash = nextHash
    }
  }
}

export function setThemePreference(pref: ThemePreference) {
  const valid = parseThemePreference(pref)
  appState.themePreference = valid
  appState.theme = resolveThemeMode(valid)
  applyTheme(appState.theme, appState.palette)
  persistThemePreference(valid)
}

export function setPalette(palette: ColorPalette) {
  const valid = parseColorPalette(palette)
  appState.palette = valid
  applyTheme(appState.theme, appState.palette)
  persistPalette(valid)
}

export function toggleTheme() {
  const next: ThemeMode = appState.theme === 'dark' ? 'light' : 'dark'
  setThemePreference(next)
}

export function setDebugMode(enabled: boolean) {
  appState.debugMode = enabled
  try {
    localStorage.setItem('usagesc_debug_mode', enabled ? '1' : '0')
  } catch {
    // ignore
  }
}

export function toggleCurrency() {
  appState.currency = appState.currency === 'USD' ? 'CNY' : 'USD'
}

export function drillDownToDay(dayKey: string) {
  appState.customDay = dayKey
  setTab('sessions')
}

export function selectDevice(deviceId: string) {
  appState.device = deviceId
  setTab('overview')
}

export function getActiveAdapter(): DataAdapter {
  return appState.connectionMode === 'demo' ? demoAdapter : liveAdapter
}

export const currentQuery = computed<UsageQuery>(() => {
  const range = computePeriodRange(appState.period, appState.customDay)
  return {
    from: range.fromMS,
    to: range.toMS,
    device: appState.device,
    tool: appState.tool,
    include_est: appState.includeEst,
    currency: appState.currency,
  }
})

export function handleAdapterError(err: unknown) {
  if (err instanceof ApiError && err.status === 401) {
    appState.connectionStatus = 'unauthorized'
    appState.connectionError = err.message
    appState.showConnectPanel = true
    return
  }
  if (err instanceof TypeError || (err instanceof Error && /fetch|network/i.test(err.message))) {
    if (appState.connectionMode === 'live') {
      appState.connectionStatus = 'offline'
      appState.connectionError = err.message
    }
  }
}

export async function connectLiveDaemon(baseUrl?: string, token?: string): Promise<boolean> {
  if (baseUrl !== undefined) {
    appState.apiBase = normalizeBaseUrl(baseUrl)
    try {
      localStorage.setItem('usagesc_api_base', appState.apiBase)
    } catch {
      // ignore
    }
  }
  if (token !== undefined) {
    appState.apiToken = token.trim()
    try {
      localStorage.setItem('usagesc_api_token', appState.apiToken)
    } catch {
      // ignore
    }
  }

  appState.connectionMode = 'live'
  appState.connectionStatus = 'connecting'
  appState.connectionError = ''
  liveAdapter.setConnection({ baseUrl: appState.apiBase, token: appState.apiToken })

  try {
    await liveAdapter.health()
    const [pricing, devices, syncSt] = await Promise.all([
      liveAdapter.getPricing(),
      liveAdapter.getDevices(appState.includeEst),
      liveAdapter.getSyncStatus().catch(() => null),
    ])
    appState.cnyRate = pricing.cny_rate > 0 ? pricing.cny_rate : 7.25
    appState.currency = pricing.currency || 'USD'
    appState.devices = devices
    if (syncSt) {
      appState.syncStatus = syncSt.status
      appState.syncing = syncSt.syncing
      appState.lastSyncedMS = syncSt.last_synced_ms
      appState.lastSyncError = syncSt.last_error ?? ''
      appState.dirtyMonths = syncSt.dirty_months
      if (syncSt.status === 'error' && syncSt.last_error) {
        pushToast(syncSt.last_error, 'error')
      }
    }
    appState.connectionStatus = 'connected'
    appState.showConnectPanel = false
    appState.lastUpdatedMS = Date.now()
    appState.refreshVersion++
    startSseSubscription()
    return true
  } catch (err) {
    if (err instanceof ApiError && err.status === 401) {
      appState.connectionStatus = 'unauthorized'
      appState.connectionError = err.message
    } else {
      appState.connectionStatus = 'offline'
      appState.connectionError = err instanceof Error ? err.message : 'Unable to reach daemon'
    }
    appState.showConnectPanel = true
    return false
  }
}

export async function switchToDemoMode() {
  if (sseCleanup) {
    sseCleanup()
    sseCleanup = null
  }
  appState.connectionMode = 'demo'
  appState.connectionStatus = 'connected'
  appState.connectionError = ''
  appState.showConnectPanel = false
  const [pricing, devices] = await Promise.all([
    demoAdapter.getPricing(),
    demoAdapter.getDevices(appState.includeEst),
  ])
  appState.cnyRate = pricing.cny_rate
  appState.devices = devices
  appState.lastUpdatedMS = Date.now()
  appState.refreshVersion++
}

function startSseSubscription() {
  if (sseCleanup) {
    sseCleanup()
    sseCleanup = null
  }
  if (appState.connectionMode !== 'live') return
  sseCleanup = liveAdapter.subscribeEvents((ev) => {
    if (ev.event === 'scan_completed' || ev.event === 'tray_dirty' || ev.event === 'pricing_updated') {
      appState.lastUpdatedMS = Date.now()
      appState.refreshVersion++
    } else if (ev.event === 'sync_state') {
      appState.syncStatus = String(ev.data.status ?? appState.syncStatus)
      appState.syncing = Boolean(ev.data.syncing)
      if (typeof ev.data.last_synced_ms === 'number' && ev.data.last_synced_ms > 0) {
        appState.lastSyncedMS = ev.data.last_synced_ms
      }
      if (typeof ev.data.last_error === 'string') {
        appState.lastSyncError = ev.data.last_error
      } else if (appState.syncStatus === 'ok') {
        appState.lastSyncError = ''
      }
      if (typeof ev.data.pulled_events === 'number' && ev.data.pulled_events > 0) {
        appState.refreshVersion++
      }
    } else if (ev.event === 'sync_error') {
      const msg = String(ev.data.message ?? 'Sync failed')
      appState.lastSyncError = msg
      appState.syncStatus = 'error'
      pushToast(msg, 'error')
    } else if (ev.event === 'budget_alert') {
      const ruleName = String(ev.data.rule_name ?? 'Budget')
      const level = String(ev.data.level ?? 'warn')
      pushToast(`${ruleName}: ${level}`, level === 'exceeded' ? 'error' : 'warn')
    }
  })
}

export async function triggerSyncNow(): Promise<SyncTriggerResult> {
  if (appState.syncing) {
    return { ok: true, ingested: 0, dirty_months: appState.dirtyMonths }
  }
  appState.syncing = true
  try {
    const adapter = getActiveAdapter()
    const res = await adapter.triggerSync({ scan: true, push: true, pull: true })
    appState.lastUpdatedMS = Date.now()
    if (res.last_synced_ms && res.last_synced_ms > 0) {
      appState.lastSyncedMS = res.last_synced_ms
      appState.syncStatus = 'ok'
      appState.lastSyncError = ''
    }
    appState.dirtyMonths = res.dirty_months ?? 0
    appState.devices = await adapter.getDevices(appState.includeEst)
    appState.refreshVersion++
    return res
  } finally {
    appState.syncing = false
  }
}

export async function initAppState() {
  if (initialized) return
  initialized = true
  applyTheme(appState.theme, appState.palette)

  if (typeof window !== 'undefined') {
    window.addEventListener('hashchange', () => {
      appState.activeTab = parseHashTab()
    })
    window.addEventListener('storage', (e) => {
      if (e.key === THEME_STORAGE_KEY || e.key === PALETTE_STORAGE_KEY || e.key === null) {
        const next = readStoredThemePrefs()
        appState.themePreference = next.preference
        appState.palette = next.palette
        appState.theme = next.resolved
        applyTheme(appState.theme, appState.palette)
      }
    })
    const mq = window.matchMedia?.('(prefers-color-scheme: dark)')
    mq?.addEventListener?.('change', () => {
      if (appState.themePreference === 'system') {
        appState.theme = resolveThemeMode('system')
        applyTheme(appState.theme, appState.palette)
      }
    })
  }

  watch(
    () => appState.includeEst,
    async () => {
      try {
        appState.devices = await getActiveAdapter().getDevices(appState.includeEst)
      } catch {
        // ignore
      }
    },
  )

  const conn = await resolveInitialConnection()
  appState.apiBase = conn.baseUrl
  appState.apiToken = conn.token
  await connectLiveDaemon()
}

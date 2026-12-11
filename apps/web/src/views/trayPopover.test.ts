import { afterEach, describe, expect, it, vi } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import type { DataAdapter } from '@/adapters/types'
import type { TraySummary } from '@/types/api'
import TrayPopoverView from './TrayPopoverView.vue'

function createMockAdapter(summary: TraySummary): DataAdapter {
  return {
    mode: 'demo',
    health: vi.fn(),
    getTraySummary: vi.fn().mockResolvedValue(summary),
    getOverview: vi.fn(),
    getTimeseries: vi.fn(),
    getHeatmap: vi.fn(),
    getSessions: vi.fn(),
    getSessionDetail: vi.fn(),
    getWindow: vi.fn(),
    getDevices: vi.fn(),
    getModels: vi.fn(),
    getCollectorsStatus: vi.fn(),
    updateCollector: vi.fn(),
    getPricing: vi.fn().mockResolvedValue({
      currency: summary.currency,
      cny_rate: 7.25,
      rates: [],
      overrides: [],
    }),
    updatePricing: vi.fn(),
    putPricingOverrides: vi.fn(),
    getBudgets: vi.fn(),
    putBudgets: vi.fn(),
    getSyncConfig: vi.fn(),
    putSyncConfig: vi.fn(),
    getSyncStatus: vi.fn(),
    testSyncConnection: vi.fn(),
    triggerSync: vi.fn().mockResolvedValue({ ok: true, ingested: 0, dirty_months: 0 }),
    subscribeEvents: vi.fn().mockReturnValue(() => {}),
  } as unknown as DataAdapter
}

async function flushPromises() {
  await Promise.resolve()
  await Promise.resolve()
  await nextTick()
  await Promise.resolve()
  await nextTick()
}

describe('TrayPopoverView', () => {
  const cleanups: Array<() => void> = []

  afterEach(() => {
    while (cleanups.length > 0) {
      cleanups.pop()?.()
    }
    delete window.__TAURI_INTERNALS__
  })

  function mountView(adapter: DataAdapter) {
    const el = document.createElement('div')
    document.body.appendChild(el)
    const app = createApp({
      render() {
        return h(TrayPopoverView, { adapter })
      },
    })
    app.mount(el)
    cleanups.push(() => {
      app.unmount()
      el.remove()
    })
    return el
  }

  it('renders today spend, tokens, cache hit rate, active 5h window, and sync status', async () => {
    const adapter = createMockAdapter({
      today_cost_usd: 3.42,
      today_cost_display: 3.42,
      today_tokens: 1_840_000,
      today_cache_hit_rate: 78.4,
      currency: 'USD',
      has_estimated: true,
      active_window: {
        start_ms: Date.now() - 3600_000,
        end_ms: Date.now() + 4 * 3600_000,
        is_active: true,
        remaining_sec: 8040,
        elapsed_sec: 3600,
        total_tokens: 420_000,
        cost_usd: 1.25,
        event_count: 14,
        burn_tokens_per_min: 7000,
        burn_usd_per_hour: 1.25,
        projected_tokens: 2_100_000,
        projected_cost_usd: 6.25,
        has_estimated: false,
      },
      sync_provider: 'github',
      last_synced_ms: Date.now() - 120_000,
      sync_status: 'ok',
    })

    const el = mountView(adapter)
    await flushPromises()

    const text = el.textContent ?? ''
    expect(text).toContain('$3.42')
    expect(text).toContain('~est')
    expect(text).toContain('1.84M')
    expect(text).toContain('78.4%')
    expect(text).toContain('2h 14m')
    expect(text).toContain('420.0K')
    expect(text).toContain('github')
  })

  it('renders idle 5h window state and handles quick actions and Escape', async () => {
    const invoke = vi.fn().mockResolvedValue(undefined)
    window.__TAURI_INTERNALS__ = { invoke }

    const adapter = createMockAdapter({
      today_cost_usd: 0,
      today_cost_display: 0,
      today_tokens: 0,
      today_cache_hit_rate: 0,
      currency: 'CNY',
      has_estimated: false,
      sync_provider: 'none',
      last_synced_ms: 0,
      sync_status: 'disabled',
    })

    const el = mountView(adapter)
    await flushPromises()

    expect(el.textContent ?? '').toContain('¥0.00')

    el.querySelector<HTMLButtonElement>('[data-testid="tray-open-dashboard"]')?.click()
    el.querySelector<HTMLButtonElement>('[data-testid="tray-open-settings"]')?.click()
    el.querySelector<HTMLButtonElement>('[data-testid="tray-quit"]')?.click()
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))

    expect(invoke).toHaveBeenCalledWith('open_main_window', { tab: null })
    expect(invoke).toHaveBeenCalledWith('open_main_window', { tab: 'settings' })
    expect(invoke).toHaveBeenCalledWith('quit_app', undefined)
    expect(invoke).toHaveBeenCalledWith('close_tray_popover', undefined)
  })
})

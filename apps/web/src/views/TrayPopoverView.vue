<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { DemoAdapter } from '@/adapters/demo'
import { LocalGoAdapter, resolveInitialConnection } from '@/adapters/localGo'
import type { DataAdapter } from '@/adapters/types'
import Icon from '@/components/icons/Icon.vue'
import { useI18n } from '@/i18n'
import type { CurrencyCode, TraySummary } from '@/types/api'
import { formatCost, formatDuration, formatRelativeTime, formatTokens } from '@/utils/format'
import { PALETTE_STORAGE_KEY, readStoredThemePrefs, THEME_STORAGE_KEY } from '@/utils/themes'

const props = defineProps<{
  adapter?: DataAdapter
}>()

const { t, locale } = useI18n()

const summary = ref<TraySummary | null>(null)
const cnyRate = ref(7.25)
const loading = ref(true)
const syncing = ref(false)
const connected = ref(false)

let activeAdapter: DataAdapter | null = props.adapter ?? null
let sseCleanup: (() => void) | null = null
let onKeyDown: ((e: KeyboardEvent) => void) | null = null
let onContextMenu: ((e: MouseEvent) => void) | null = null
let onStorage: ((e: StorageEvent) => void) | null = null
let mediaQuery: MediaQueryList | null = null
let onMediaChange: (() => void) | null = null

function applyResolvedTheme() {
  if (typeof document === 'undefined') return
  const { resolved, palette } = readStoredThemePrefs()
  document.documentElement.dataset.theme = resolved
  document.documentElement.dataset.palette = palette
}

function formatDisplayCost(displayVal: number, currency: CurrencyCode): string {
  const sym = currency === 'CNY' ? '¥' : '$'
  const v = Number.isFinite(displayVal) ? displayVal : 0
  const body = v > 0 && v < 0.01 ? v.toFixed(4) : v.toFixed(2)
  return `${sym}${body}`
}

const currency = computed<CurrencyCode>(() => summary.value?.currency ?? 'USD')

const spendText = computed(() =>
  formatDisplayCost(summary.value?.today_cost_display ?? 0, currency.value),
)

const tokensText = computed(() => formatTokens(summary.value?.today_tokens ?? 0))

const cacheHitText = computed(() => {
  const pct = summary.value?.today_cache_hit_rate ?? 0
  return `${Number.isFinite(pct) ? pct.toFixed(1) : '0.0'}%`
})

const activeWindow = computed(() => summary.value?.active_window ?? null)

const windowProgressPct = computed(() => {
  const w = activeWindow.value
  if (!w) return 0
  return Math.min(100, Math.max(2, (w.elapsed_sec / (5 * 3600)) * 100))
})

const burnRateText = computed(() => {
  const w = activeWindow.value
  if (!w) return ''
  const rate =
    summary.value && summary.value.today_cost_usd > 0
      ? summary.value.today_cost_display / summary.value.today_cost_usd
      : cnyRate.value
  const cost = formatCost(w.burn_usd_per_hour, currency.value, rate)
  return t('tray.perHour', { cost })
})

const syncStatusInfo = computed(() => {
  const s = summary.value
  if (!s || !s.sync_provider || s.sync_provider === 'none') {
    return { dot: 'var(--ds-gray-700)', label: t('tray.syncLocal'), provider: '', time: '' }
  }
  const provider = s.sync_provider
  const time = s.last_synced_ms > 0 ? formatRelativeTime(s.last_synced_ms, locale.value) : ''
  if (syncing.value || s.sync_status === 'syncing') {
    return { dot: 'var(--ds-accent-blue)', label: t('tray.syncSyncing'), provider, time }
  }
  if (s.sync_status === 'error') {
    return { dot: 'var(--ds-status-red)', label: t('tray.syncError'), provider, time }
  }
  if (s.last_synced_ms > 0 || s.sync_status === 'ok' || s.sync_status === 'synced') {
    return { dot: 'var(--ds-status-emerald)', label: t('tray.syncSynced'), provider, time }
  }
  return { dot: 'var(--ds-accent-blue)', label: t('tray.syncReady'), provider, time }
})

async function loadSummary() {
  if (!activeAdapter) return
  try {
    const [sum, pricing] = await Promise.all([
      activeAdapter.getTraySummary(),
      activeAdapter.getPricing().catch(() => null),
    ])
    summary.value = sum
    if (pricing && pricing.cny_rate > 0) {
      cnyRate.value = pricing.cny_rate
    }
    connected.value = true
  } catch {
    connected.value = false
  } finally {
    loading.value = false
  }
}

async function invokeTauri(cmd: string, args?: Record<string, unknown>) {
  if (typeof window === 'undefined' || !window.__TAURI_INTERNALS__) return
  await window.__TAURI_INTERNALS__.invoke(cmd, args)
}

async function onOpenDashboard() {
  await invokeTauri('open_main_window', { tab: null })
}

async function onOpenSettings() {
  await invokeTauri('open_main_window', { tab: 'settings' })
}

async function onQuit() {
  await invokeTauri('quit_app')
}

async function onSyncNow() {
  if (!activeAdapter || syncing.value) return
  syncing.value = true
  try {
    await activeAdapter.triggerSync({ scan: true, push: true, pull: true })
    await loadSummary()
  } catch {
    // refresh state even on error
    await loadSummary()
  } finally {
    syncing.value = false
  }
}

onMounted(async () => {
  if (typeof document !== 'undefined') {
    applyResolvedTheme()
    document.documentElement.classList.add('tray-popover-mode')
    if (typeof window !== 'undefined' && window.__TAURI_INTERNALS__) {
      document.documentElement.classList.add('desktop-no-select')
    }
  }

  if (typeof window !== 'undefined') {
    onStorage = (e: StorageEvent) => {
      if (e.key === THEME_STORAGE_KEY || e.key === PALETTE_STORAGE_KEY || e.key === null) {
        applyResolvedTheme()
      }
    }
    window.addEventListener('storage', onStorage)

    mediaQuery = window.matchMedia?.('(prefers-color-scheme: dark)') ?? null
    onMediaChange = () => applyResolvedTheme()
    mediaQuery?.addEventListener?.('change', onMediaChange)
  }

  onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') {
      void invokeTauri('close_tray_popover')
    }
  }
  onContextMenu = (e: MouseEvent) => {
    e.preventDefault()
  }
  document.addEventListener('keydown', onKeyDown)
  document.addEventListener('contextmenu', onContextMenu)

  if (!activeAdapter) {
    const isDemo =
      typeof window !== 'undefined' &&
      new URLSearchParams(window.location.search).get('demo') === '1'
    if (isDemo) {
      activeAdapter = new DemoAdapter()
    } else {
      const conn = await resolveInitialConnection()
      activeAdapter = new LocalGoAdapter(conn)
    }
  }

  await loadSummary()

  sseCleanup = activeAdapter.subscribeEvents((ev) => {
    if (
      ev.event === 'tray_dirty' ||
      ev.event === 'scan_completed' ||
      ev.event === 'pricing_updated' ||
      ev.event === 'sync_state' ||
      ev.event === 'sync_error'
    ) {
      void loadSummary()
    }
  })
})

onBeforeUnmount(() => {
  sseCleanup?.()
  sseCleanup = null
  if (onKeyDown) document.removeEventListener('keydown', onKeyDown)
  if (onContextMenu) document.removeEventListener('contextmenu', onContextMenu)
  if (onStorage && typeof window !== 'undefined') window.removeEventListener('storage', onStorage)
  if (mediaQuery && onMediaChange) mediaQuery.removeEventListener?.('change', onMediaChange)
})
</script>

<template>
  <div
    class="w-screen h-screen flex flex-col justify-between rounded-[10px] overflow-hidden select-none"
    style="
      background-color: var(--ds-background-100);
      color: var(--ds-gray-1000);
      border: 1px solid var(--ds-border-alpha);
    "
  >
    <!-- Header -->
    <div
      class="px-3.5 py-2.5 flex items-center justify-between shrink-0"
      style="border-bottom: 1px solid var(--ds-gray-400)"
    >
      <div class="flex items-center gap-2">
        <span
          class="w-2 h-2 rounded-full shrink-0"
          :style="{
            backgroundColor: connected ? 'var(--ds-status-emerald)' : 'var(--ds-status-amber)',
          }"
        />
        <span class="text-[12px] font-semibold tracking-[-0.01em]">UsageSC</span>
      </div>
      <span class="text-[11px]" style="color: var(--ds-gray-900)">
        {{ t('tray.todayLabel') }}
      </span>
    </div>

    <!-- Compact 3 Modules -->
    <div class="flex-1 flex flex-col justify-between px-3.5 py-2.5 gap-2.5">
      <!-- Module 1: Today spend, tokens & cache hit -->
      <div>
        <div class="flex items-center justify-between gap-2">
          <span class="text-[11px]" style="color: var(--ds-gray-900)">
            {{ t('tray.todaySpend') }}
          </span>
          <span v-if="summary?.has_estimated" class="ds-pill-est">~est</span>
        </div>
        <div class="mt-0.5 flex items-baseline justify-between gap-2">
          <span class="kpi-num text-[22px] leading-tight" style="color: var(--ds-gray-1000)">
            {{ loading ? '—' : spendText }}
          </span>
          <div class="flex items-center gap-2.5 text-[11px]" style="color: var(--ds-gray-900)">
            <span>
              <span class="font-mono-num font-medium" style="color: var(--ds-gray-1000)">
                {{ loading ? '—' : tokensText }}
              </span>
              {{ ' ' }}{{ t('tray.tokens') }}
            </span>
            <span>
              {{ t('tray.cacheHit') }}{{ ' ' }}
              <span class="font-mono-num font-medium" style="color: var(--ds-gray-1000)">
                {{ loading ? '—' : cacheHitText }}
              </span>
            </span>
          </div>
        </div>
      </div>

      <!-- Module 2: Active 5h window -->
      <div class="pt-2" style="border-top: 1px solid var(--ds-gray-400)">
        <div class="flex items-center justify-between gap-2 text-[11px]">
          <div class="flex items-center gap-1.5">
            <span
              class="w-1.5 h-1.5 rounded-full shrink-0"
              :style="{
                backgroundColor: activeWindow ? 'var(--ds-accent-blue)' : 'var(--ds-gray-700)',
              }"
            />
            <span style="color: var(--ds-gray-900)">{{ t('tray.window5h') }}</span>
          </div>
          <span
            class="font-mono-num"
            :style="{ color: activeWindow ? 'var(--ds-gray-1000)' : 'var(--ds-gray-700)' }"
          >
            {{
              activeWindow
                ? t('overview.leftTime', { dur: formatDuration(activeWindow.remaining_sec) })
                : t('tray.windowIdle')
            }}
          </span>
        </div>

        <div
          class="mt-1.5 h-1 w-full rounded-full overflow-hidden"
          style="background-color: var(--ds-gray-100)"
        >
          <div
            class="h-full rounded-full transition-all duration-300"
            :style="{
              width: `${windowProgressPct}%`,
              backgroundColor: activeWindow ? 'var(--ds-accent-blue)' : 'transparent',
            }"
          />
        </div>

        <div class="mt-1 flex items-center justify-between text-[11px]" style="color: var(--ds-gray-900)">
          <template v-if="activeWindow">
            <span class="font-mono-num">
              {{ formatTokens(activeWindow.total_tokens) }} {{ t('tray.tokens') }}
            </span>
            <span class="font-mono-num">{{ burnRateText }}</span>
          </template>
          <span v-else style="color: var(--ds-gray-700)">{{ t('tray.noActiveWindow') }}</span>
        </div>
      </div>

      <!-- Module 3: Sync status -->
      <div
        class="pt-2 flex items-center justify-between gap-2 text-[11px]"
        style="border-top: 1px solid var(--ds-gray-400)"
      >
        <div class="flex items-center gap-1.5 min-w-0">
          <span
            class="w-1.5 h-1.5 rounded-full shrink-0"
            :style="{ backgroundColor: syncStatusInfo.dot }"
          />
          <span class="truncate" style="color: var(--ds-gray-1000)">
            {{ syncStatusInfo.label }}
          </span>
          <span
            v-if="syncStatusInfo.provider"
            class="ds-badge text-[10px] py-0 px-1.5"
          >
            {{ syncStatusInfo.provider }}
          </span>
        </div>
        <span v-if="syncStatusInfo.time" class="font-mono-num shrink-0" style="color: var(--ds-gray-900)">
          {{ syncStatusInfo.time }}
        </span>
      </div>
    </div>

    <!-- Footer Actions -->
    <div
      class="px-3.5 py-2.5 flex items-center justify-between gap-2 shrink-0"
      style="border-top: 1px solid var(--ds-gray-400); background-color: var(--ds-background-200)"
    >
      <button
        type="button"
        class="ds-btn ds-btn-primary flex-1 h-7 text-[11px]"
        data-testid="tray-open-dashboard"
        @click="onOpenDashboard"
      >
        {{ t('tray.openDashboard') }}
      </button>

      <div class="flex items-center gap-1">
        <button
          type="button"
          class="ds-icon-btn w-7 h-7"
          data-testid="tray-sync-now"
          :title="t('tray.syncNow')"
          :aria-label="t('tray.syncNow')"
          :disabled="syncing"
          @click="onSyncNow"
        >
          <Icon name="refresh" :size="14" :spin="syncing" />
        </button>

        <button
          type="button"
          class="ds-icon-btn w-7 h-7"
          data-testid="tray-open-settings"
          :title="t('tray.openSettings')"
          :aria-label="t('tray.openSettings')"
          @click="onOpenSettings"
        >
          <Icon name="settings" :size="14" />
        </button>

        <button
          type="button"
          class="ds-icon-btn w-7 h-7"
          data-testid="tray-quit"
          :title="t('tray.quitApp')"
          :aria-label="t('tray.quitApp')"
          @click="onQuit"
        >
          <Icon name="power" :size="14" />
        </button>
      </div>
    </div>
  </div>
</template>

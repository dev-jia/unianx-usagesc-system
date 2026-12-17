<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import CollectorPathsModal from '@/components/settings/CollectorPathsModal.vue'
import ExchangeRateModal from '@/components/settings/ExchangeRateModal.vue'
import {
  appState,
  connectLiveDaemon,
  getActiveAdapter,
  handleAdapterError,
  pushToast,
  setDebugMode,
  setPalette,
  setThemePreference,
  switchToDemoMode,
  triggerSyncNow,
} from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type {
  BudgetRule,
  CollectorStatus,
  CurrencyCode,
  PricingOverride,
  PricingRate,
  SyncConfig,
  ThemePreference,
} from '@/types/api'
import { formatShortTime, toolLabel } from '@/utils/format'
import { PALETTES, THEME_COLORS } from '@/utils/themes'

const { t, locale } = useI18n()

const draftConn = reactive({
  baseUrl: appState.apiBase,
  token: appState.apiToken,
})

interface CollectorDraft {
  status: CollectorStatus
  enabled: boolean
  allow_estimation: boolean
  customPaths: string[]
}

const collectorDrafts = ref<CollectorDraft[]>([])
const pathsModalTool = ref<string | null>(null)
const exchangeModalOpen = ref(false)

const syncDraft = reactive<SyncConfig>({
  provider: 'none',
  endpoint: '',
  repo: '',
  branch: 'main',
  root_path: 'usagesc',
  sync_interval_min: 15,
  sync_on_startup: true,
  e2ee_enabled: false,
  insecure_tls: false,
})

const currencyDraft = ref<CurrencyCode>(appState.currency)
const cnyRateDraft = ref(appState.cnyRate)
const rates = ref<PricingRate[]>([])
const pricingSource = ref<string>('litellm')
const pricingUpdatedAtMS = ref<number>(0)
const overridesDraft = ref<PricingOverride[]>([])
const budgetsDraft = ref<BudgetRule[]>([])
const savingKey = ref('')

const isDesktop = typeof window !== 'undefined' && Boolean(window.__TAURI_INTERNALS__)
const autostartEnabled = ref(false)
const showInMenuBar = ref(true)
const savedSecrets = reactive<Record<string, string>>({
  sync_token: '',
  sync_username: '',
  e2ee_passphrase: '',
})
const secretInputs = reactive<Record<string, string>>({
  sync_token: '',
  sync_username: '',
  e2ee_passphrase: '',
})

const activePathsItem = computed(
  () => collectorDrafts.value.find((c) => c.status.tool === pathsModalTool.value) ?? null,
)

async function loadDesktopExtras() {
  if (!isDesktop || !window.__TAURI_INTERNALS__) return
  try {
    const [auto, menuBar, secrets] = await Promise.all([
      window.__TAURI_INTERNALS__.invoke<boolean>('get_autostart_enabled'),
      window.__TAURI_INTERNALS__.invoke<boolean>('get_show_in_menu_bar'),
      window.__TAURI_INTERNALS__.invoke<Record<string, string>>('get_desktop_secrets'),
    ])
    autostartEnabled.value = Boolean(auto)
    showInMenuBar.value = Boolean(menuBar)
    for (const key of ['sync_token', 'sync_username', 'e2ee_passphrase'] as const) {
      const val = secrets[key] ?? ''
      savedSecrets[key] = val
      secretInputs[key] = val
    }
  } catch {
    // ignore outside desktop
  }
}

async function loadAllSettings() {
  try {
    const adapter = getActiveAdapter()
    const [cols, syncCfg, syncSt, pricing, budgets] = await Promise.all([
      adapter.getCollectorsStatus(),
      adapter.getSyncConfig(),
      adapter.getSyncStatus(),
      adapter.getPricing(),
      adapter.getBudgets(),
    ])
    collectorDrafts.value = cols.map((c) => ({
      status: c,
      enabled: c.enabled,
      allow_estimation: c.allow_estimation,
      customPaths: [...(c.custom_paths ?? [])],
    }))
    Object.assign(syncDraft, {
      provider: syncCfg.provider || 'none',
      endpoint: syncCfg.endpoint || '',
      repo: syncCfg.repo || '',
      branch: syncCfg.branch || 'main',
      root_path: syncCfg.root_path || 'usagesc',
      sync_interval_min: syncCfg.sync_interval_min || 15,
      sync_on_startup: syncCfg.sync_on_startup !== false,
      e2ee_enabled: Boolean(syncCfg.e2ee_enabled),
      insecure_tls: Boolean(syncCfg.insecure_tls),
    })
    appState.syncStatus = syncSt.status
    appState.syncing = syncSt.syncing
    appState.lastSyncedMS = syncSt.last_synced_ms
    appState.lastSyncError = syncSt.last_error ?? ''
    appState.dirtyMonths = syncSt.dirty_months
    currencyDraft.value = pricing.currency
    cnyRateDraft.value = pricing.cny_rate
    rates.value = pricing.rates
    pricingSource.value = pricing.source || 'litellm'
    pricingUpdatedAtMS.value = pricing.updated_at_ms ?? 0
    overridesDraft.value = pricing.overrides.map((o) => ({ ...o }))
    budgetsDraft.value = budgets.map((b) => ({ ...b }))
  } catch (err) {
    handleAdapterError(err)
  }
}

watch(
  [() => appState.connectionMode, () => appState.refreshVersion],
  () => {
    void loadAllSettings()
    void loadDesktopExtras()
  },
  { immediate: true },
)

function scrollToSection(id: string) {
  document.getElementById(id)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
}

async function onCollectorToggle(item: CollectorDraft) {
  savingKey.value = `col:${item.status.tool}`
  try {
    await getActiveAdapter().updateCollector(item.status.tool, {
      enabled: item.enabled,
      allow_estimation: item.allow_estimation,
      custom_paths: item.customPaths,
    })
    pushToast(t('settings.savedToast'), 'success')
    await loadAllSettings()
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function onSaveCollectorPaths(paths: string[]) {
  const target = activePathsItem.value
  if (!target) return
  savingKey.value = `col:${target.status.tool}`
  try {
    await getActiveAdapter().updateCollector(target.status.tool, {
      enabled: target.enabled,
      allow_estimation: target.allow_estimation,
      custom_paths: paths,
    })
    target.customPaths = [...paths]
    pathsModalTool.value = null
    const res = await getActiveAdapter().triggerSync({ scan: true, push: false, pull: false })
    appState.refreshVersion++
    pushToast(t('settings.syncedToast', { n: res.ingested ?? 0 }), 'success')
    await loadAllSettings()
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function persistSecret(key: 'sync_token' | 'sync_username' | 'e2ee_passphrase', value: string) {
  if (!isDesktop || !window.__TAURI_INTERNALS__) return
  await window.__TAURI_INTERNALS__.invoke('set_desktop_secret', { key, value })
}

async function persistSecretIfChanged(key: 'sync_token' | 'sync_username' | 'e2ee_passphrase') {
  const next = secretInputs[key].trim()
  if (next === savedSecrets[key]) return
  await persistSecret(key, next)
}

async function persistSyncChannelOnly() {
  if (syncDraft.provider === 'github' && !syncDraft.endpoint.trim()) {
    syncDraft.endpoint = 'https://api.github.com'
  }
  await getActiveAdapter().putSyncConfig({ ...syncDraft })
  if (isDesktop) {
    await persistSecretIfChanged('sync_token')
    if (syncDraft.provider === 'webdav') {
      await persistSecretIfChanged('sync_username')
    }
    await persistSecretIfChanged('e2ee_passphrase')
    await loadDesktopExtras()
  }
}

async function onSaveSyncChannel() {
  savingKey.value = 'sync'
  try {
    await persistSyncChannelOnly()
    await loadAllSettings()
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function onTestSyncConnection() {
  savingKey.value = 'sync:test'
  try {
    const draftCfg: SyncConfig = {
      ...syncDraft,
      endpoint:
        syncDraft.provider === 'github' && !syncDraft.endpoint.trim()
          ? 'https://api.github.com'
          : syncDraft.endpoint,
    }
    const draftSecrets: Record<string, string> = {}
    if (secretInputs.sync_token.trim()) draftSecrets.sync_token = secretInputs.sync_token.trim()
    if (secretInputs.sync_username.trim()) draftSecrets.sync_username = secretInputs.sync_username.trim()
    if (secretInputs.e2ee_passphrase.trim()) draftSecrets.e2ee_passphrase = secretInputs.e2ee_passphrase.trim()
    const res = await getActiveAdapter().testSyncConnection({
      config: draftCfg,
      secrets: draftSecrets,
    })
    pushToast(
      t('settings.syncTestOkToast', {
        provider: res.provider,
        devices: res.devices,
        ms: res.latency_ms,
      }),
      'success',
    )
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function onSyncNowFromSettings() {
  savingKey.value = 'sync:now'
  try {
    await persistSyncChannelOnly()
    const res = await triggerSyncNow()
    await loadAllSettings()
    if (res.provider) {
      pushToast(
        t('settings.remoteSyncToast', {
          pushed: res.pushed_shards ?? 0,
          pulled: res.pulled_events ?? 0,
        }),
        'success',
      )
    } else {
      pushToast(t('settings.syncedToast', { n: res.ingested ?? 0 }), 'success')
    }
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

function syncStatusLabelText(status: string): string {
  switch (status) {
    case 'ok':
      return t('settings.syncStatusOk')
    case 'syncing':
      return t('settings.syncStatusSyncing')
    case 'error':
      return t('settings.syncStatusError')
    case 'ready':
      return t('settings.syncStatusReady')
    default:
      return t('settings.syncStatusDisabled')
  }
}

async function onSaveE2ee() {
  savingKey.value = 'e2ee'
  try {
    await getActiveAdapter().putSyncConfig({ ...syncDraft })
    if (isDesktop) {
      await persistSecretIfChanged('e2ee_passphrase')
      await loadDesktopExtras()
    }
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function onSaveExchangeRate(nextRate: number) {
  savingKey.value = 'global:rate'
  try {
    await getActiveAdapter().putPricingOverrides({
      currency: currencyDraft.value,
      cny_rate: nextRate,
      overrides: overridesDraft.value,
    })
    cnyRateDraft.value = nextRate
    appState.cnyRate = nextRate
    appState.refreshVersion++
    exchangeModalOpen.value = false
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function onUpdateRemotePricing() {
  savingKey.value = 'pricing:litellm'
  try {
    const res = await getActiveAdapter().updatePricing()
    pushToast(t('settings.pricingUpdatedToast', { n: res.updated }), 'success')
    appState.refreshVersion++
    await loadAllSettings()
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

const pricingStatusText = computed(() => {
  if (pricingSource.value === 'builtin') {
    return t('settings.pricingStatusBuiltin', { n: rates.value.length })
  }
  if (pricingUpdatedAtMS.value > 0) {
    return t('settings.pricingStatusLiteLLM', {
      n: rates.value.length,
      time: formatShortTime(pricingUpdatedAtMS.value, locale.value),
    })
  }
  return t('settings.pricingStatusLiteLLMNoTime', { n: rates.value.length })
})

function addOverrideRow() {
  overridesDraft.value.push({ tool: '*', model_pattern: 'deepseek-*', multiplier: 1.0, priority: 10 })
}

async function onSavePricing() {
  savingKey.value = 'pricing:save'
  try {
    await getActiveAdapter().putPricingOverrides({
      currency: currencyDraft.value,
      cny_rate: Number(cnyRateDraft.value) || 7.25,
      overrides: overridesDraft.value,
    })
    appState.currency = currencyDraft.value
    appState.cnyRate = Number(cnyRateDraft.value) || 7.25
    appState.refreshVersion++
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

function addBudgetRow() {
  budgetsDraft.value.push({
    name: 'Daily limit',
    period: 'daily',
    scope_tool: '*',
    metric: 'cost_usd',
    limit_value: 20,
    warn_percent: 80,
    enabled: true,
  })
}

async function onSaveBudgets() {
  savingKey.value = 'budgets'
  try {
    await getActiveAdapter().putBudgets(budgetsDraft.value)
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function onToggleAutostart() {
  if (!isDesktop || !window.__TAURI_INTERNALS__) return
  try {
    const next = !autostartEnabled.value
    autostartEnabled.value = await window.__TAURI_INTERNALS__.invoke<boolean>('set_autostart_enabled', { enabled: next })
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  }
}

async function onToggleShowInMenuBar() {
  if (!isDesktop || !window.__TAURI_INTERNALS__) return
  try {
    const next = !showInMenuBar.value
    showInMenuBar.value = await window.__TAURI_INTERNALS__.invoke<boolean>('set_show_in_menu_bar', { visible: next })
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  }
}

async function onCurrencyChange() {
  savingKey.value = 'global:currency'
  try {
    await getActiveAdapter().putPricingOverrides({
      currency: currencyDraft.value,
      cny_rate: Number(cnyRateDraft.value) || 7.25,
      overrides: overridesDraft.value,
    })
    appState.currency = currencyDraft.value
    appState.refreshVersion++
    pushToast(t('settings.savedToast'), 'success')
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'failed' }), 'error')
  } finally {
    savingKey.value = ''
  }
}

async function onTestConnect() {
  savingKey.value = 'conn'
  try {
    const ok = await connectLiveDaemon(draftConn.baseUrl, draftConn.token)
    if (ok) {
      pushToast(t('header.connected'), 'success')
      await loadAllSettings()
    } else {
      pushToast(t('settings.errorToast', { msg: appState.connectionError || 'offline' }), 'error')
    }
  } finally {
    savingKey.value = ''
  }
}
</script>

<template>
  <div class="space-y-4 pt-3">
    <!-- Top Section Anchor Pills -->
    <nav class="flex flex-wrap items-center gap-1.5">
      <button type="button" class="ds-btn h-7 text-[11px]" @click="scrollToSection('sec-appearance')">
        {{ t('settings.navAppearance') }}
      </button>
      <button type="button" class="ds-btn h-7 text-[11px]" @click="scrollToSection('sec-global')">
        {{ t('settings.navGlobal') }}
      </button>
      <button type="button" class="ds-btn h-7 text-[11px]" @click="scrollToSection('sec-collectors')">
        {{ t('settings.navCollectors') }}
      </button>
      <button type="button" class="ds-btn h-7 text-[11px]" @click="scrollToSection('sec-sync')">
        {{ t('settings.navSync') }}
      </button>
      <button type="button" class="ds-btn h-7 text-[11px]" @click="scrollToSection('sec-e2ee')">
        {{ t('settings.navE2ee') }}
      </button>
      <button type="button" class="ds-btn h-7 text-[11px]" @click="scrollToSection('sec-pricing')">
        {{ t('settings.navPricing') }}
      </button>
      <button type="button" class="ds-btn h-7 text-[11px]" @click="scrollToSection('sec-budgets')">
        {{ t('settings.navBudgets') }}
      </button>
      <button
        v-if="appState.debugMode"
        type="button"
        class="ds-btn h-7 text-[11px]"
        @click="scrollToSection('sec-connection')"
      >
        {{ t('settings.navConnection') }}
      </button>
    </nav>

    <!-- 0. Appearance & Theme -->
    <section id="sec-appearance" class="ds-card p-4 space-y-3">
      <div>
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('settings.appearanceTitle') }}
        </h2>
        <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
          {{ t('settings.appearanceDesc') }}
        </p>
      </div>

      <div class="space-y-1.5 pt-1">
        <span class="block text-[12px]" style="color: var(--ds-gray-900)">
          {{ t('settings.themeModeLabel') }}
        </span>
        <div
          class="inline-flex items-center p-0.5 rounded-[8px]"
          style="background-color: var(--ds-gray-100); box-shadow: var(--ds-shadow-border)"
        >
          <button
            v-for="opt in ([
              { id: 'light', labelKey: 'settings.themeLight' },
              { id: 'dark', labelKey: 'settings.themeDark' },
              { id: 'system', labelKey: 'settings.themeSystem' },
            ] as Array<{ id: ThemePreference; labelKey: string }>)"
            :key="opt.id"
            type="button"
            class="h-7 px-3 rounded-[6px] text-[12px] font-medium border-0 cursor-pointer transition-colors"
            :style="
              appState.themePreference === opt.id
                ? {
                    backgroundColor: 'var(--ds-background-100)',
                    color: 'var(--ds-gray-1000)',
                    boxShadow: 'var(--ds-shadow-small)',
                  }
                : {
                    backgroundColor: 'transparent',
                    color: 'var(--ds-gray-900)',
                  }
            "
            :data-testid="`theme-mode-${opt.id}`"
            @click="setThemePreference(opt.id)"
          >
            {{ t(opt.labelKey) }}
          </button>
        </div>
      </div>

      <div class="space-y-1.5 pt-2" style="border-top: 1px solid var(--ds-gray-400)">
        <span class="block text-[12px]" style="color: var(--ds-gray-900)">
          {{ t('settings.paletteLabel') }}
        </span>
        <div class="grid grid-cols-2 sm:grid-cols-3 md:grid-cols-6 gap-2">
          <button
            v-for="p in PALETTES"
            :key="p.id"
            type="button"
            class="flex flex-col gap-2 p-2.5 rounded-[8px] border-0 text-left cursor-pointer transition-all"
            :style="{
              backgroundColor: THEME_COLORS[p.id][appState.theme].surface,
              color: THEME_COLORS[p.id][appState.theme].textPrimary,
              boxShadow:
                appState.palette === p.id
                  ? '0 0 0 2px var(--ds-accent-blue)'
                  : `0 0 0 1px ${THEME_COLORS[p.id][appState.theme].border}`,
            }"
            :data-testid="`palette-card-${p.id}`"
            @click="setPalette(p.id)"
          >
            <div class="flex items-center justify-between gap-1.5">
              <span
                class="w-3 h-3 rounded-full shrink-0"
                :style="{ backgroundColor: THEME_COLORS[p.id][appState.theme].accent }"
              />
              <div class="flex items-center gap-1">
                <span
                  v-for="(swatch, idx) in THEME_COLORS[p.id][appState.theme].series.slice(0, 3)"
                  :key="idx"
                  class="w-2 h-2 rounded-full"
                  :style="{ backgroundColor: swatch }"
                />
              </div>
            </div>
            <span class="text-[12px] font-medium leading-none">{{ p.label }}</span>
          </button>
        </div>
      </div>
    </section>

    <!-- 0. Global Configuration -->
    <section id="sec-global" class="ds-card p-4 space-y-3">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
            {{ t('settings.globalTitle') }}
          </h2>
          <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.globalDesc') }}
          </p>
        </div>
        <div class="flex items-center gap-1.5">
          <span v-if="isDesktop" class="ds-badge">{{ t('settings.managedSidecarBadge') }}</span>
          <span class="ds-badge font-mono-num">{{ t('settings.appVersionLabel') }} v0.1.0</span>
        </div>
      </div>

      <div class="pt-1">
        <div class="block space-y-1 text-[12px]">
          <span style="color: var(--ds-gray-900)">{{ t('settings.currency') }}</span>
          <div class="flex flex-wrap items-center gap-2">
            <select
              v-model="currencyDraft"
              class="ds-select min-w-[140px]"
              :disabled="savingKey === 'global:currency'"
              @change="onCurrencyChange"
            >
              <option value="USD">USD ($)</option>
              <option value="CNY">CNY (¥)</option>
            </select>

            <button
              type="button"
              class="ds-btn"
              @click="exchangeModalOpen = true"
            >
              <Icon name="exchange" :size="13" />
              <span>{{ t('settings.exchangeRateBtn') }}</span>
              <span class="font-mono-num text-[11px]" style="color: var(--ds-gray-900)">
                1:{{ Number(cnyRateDraft).toFixed(2) }}
              </span>
            </button>
          </div>
        </div>
      </div>

      <div class="space-y-2.5 pt-2" style="border-top: 1px solid var(--ds-gray-400)">
        <div v-if="isDesktop" class="flex flex-wrap items-center justify-between gap-2">
          <label class="inline-flex items-center gap-2 text-[12px] font-medium cursor-pointer select-none">
            <input
              type="checkbox"
              :checked="autostartEnabled"
              class="accent-[var(--ds-accent-blue)]"
              @change="onToggleAutostart"
            />
            <span>{{ t('settings.autostartLabel') }}</span>
          </label>
        </div>

        <div v-if="isDesktop" class="pt-2" style="border-top: 1px solid var(--ds-gray-400)">
          <label class="inline-flex items-center gap-2 text-[12px] font-medium cursor-pointer select-none">
            <input
              type="checkbox"
              :checked="showInMenuBar"
              class="accent-[var(--ds-accent-blue)]"
              @change="onToggleShowInMenuBar"
            />
            <span>{{ t('settings.showInMenuBarLabel') }}</span>
          </label>
          <p class="text-[11px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.showInMenuBarHint') }}
          </p>
        </div>

        <div class="pt-2" style="border-top: 1px solid var(--ds-gray-400)">
          <label class="inline-flex items-center gap-2 text-[12px] font-medium cursor-pointer select-none">
            <input
              type="checkbox"
              :checked="appState.debugMode"
              class="accent-[var(--ds-accent-blue)]"
              @change="setDebugMode(($event.target as HTMLInputElement).checked)"
            />
            <span>{{ t('settings.debugModeLabel') }}</span>
          </label>
          <p class="text-[11px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.debugModeHint') }}
          </p>
        </div>
      </div>
    </section>

    <!-- 1. Local Collectors (compact rows + modal custom paths) -->
    <section id="sec-collectors" class="ds-card overflow-hidden">
      <div class="px-4 py-3" style="border-bottom: 1px solid var(--ds-gray-400)">
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('settings.collectorsTitle') }}
        </h2>
        <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
          {{ t('settings.collectorsDesc') }}
        </p>
      </div>

      <div
        v-for="(item, idx) in collectorDrafts"
        :key="item.status.tool"
        class="px-4 py-2.5 space-y-1.5"
        :style="idx > 0 ? 'border-top: 1px solid var(--ds-gray-400)' : ''"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2 min-w-0">
            <span
              class="w-2 h-2 rounded-full shrink-0"
              :style="{
                backgroundColor: item.status.last_error
                  ? 'var(--ds-status-amber)'
                  : item.status.file_count > 0
                    ? 'var(--ds-status-emerald)'
                    : 'var(--ds-gray-700)',
              }"
            />
            <span class="text-[13px] font-medium" style="color: var(--ds-gray-1000)">
              {{ toolLabel(item.status.tool) }}
            </span>
            <span class="font-mono-num text-[11px]" style="color: var(--ds-gray-700)">
              {{ item.status.tool }}
            </span>
            <span class="ds-badge font-mono-num">
              {{ t('settings.filesFound', { n: item.status.file_count }) }}
            </span>
            <span class="font-mono-num text-[11px]" style="color: var(--ds-gray-700)">
              {{ t('settings.lastScan', { ms: item.status.last_duration_ms }) }}
            </span>
          </div>

          <div class="flex flex-wrap items-center gap-3 text-[12px]">
            <label
              v-if="item.status.supports_estimation"
              class="inline-flex items-center gap-1.5 cursor-pointer select-none"
            >
              <input
                v-model="item.allow_estimation"
                type="checkbox"
                class="accent-[var(--ds-accent-blue)]"
                :disabled="savingKey === `col:${item.status.tool}`"
                @change="onCollectorToggle(item)"
              />
              <span>{{ t('settings.allowEst') }}</span>
            </label>

            <label class="inline-flex items-center gap-1.5 cursor-pointer select-none">
              <input
                v-model="item.enabled"
                type="checkbox"
                class="accent-[var(--ds-accent-blue)]"
                :disabled="savingKey === `col:${item.status.tool}`"
                @change="onCollectorToggle(item)"
              />
              <span>{{ t('settings.enabled') }}</span>
            </label>

            <button
              type="button"
              class="ds-btn h-7 text-[11px]"
              @click="pathsModalTool = item.status.tool"
            >
              <Icon name="folder" :size="12" />
              <span>
                {{
                  item.customPaths.length > 0
                    ? t('settings.customPathsBtnCount', { n: item.customPaths.length })
                    : t('settings.customPathsBtn')
                }}
              </span>
            </button>
          </div>
        </div>

        <p
          v-if="appState.debugMode && item.status.last_error"
          class="text-[11px] font-mono-num m-0 allow-select"
          style="color: var(--ds-status-amber)"
        >
          {{ item.status.last_error }}
        </p>
      </div>
    </section>

    <!-- 2. Sync Channel (provider selector + dynamic provider parameters & secrets) -->
    <section id="sec-sync" class="ds-card p-4 space-y-3">
      <div>
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('settings.syncTitle') }}
        </h2>
        <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
          {{ t('settings.syncDesc') }}
        </p>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <label class="block space-y-1 text-[12px]">
          <span style="color: var(--ds-gray-900)">{{ t('settings.provider') }}</span>
          <select v-model="syncDraft.provider" class="ds-select w-full">
            <option value="none">{{ t('settings.providerNone') }}</option>
            <option value="github">GitHub</option>
            <option value="gitea">Gitea</option>
            <option value="webdav">WebDAV</option>
          </select>
        </label>

        <label v-if="syncDraft.provider !== 'none'" class="block space-y-1 text-[12px]">
          <span style="color: var(--ds-gray-900)">{{ t('settings.intervalMin') }}</span>
          <input v-model.number="syncDraft.sync_interval_min" type="number" min="1" class="ds-input w-full font-mono-num" />
        </label>
      </div>

      <div v-if="syncDraft.provider !== 'none'" class="space-y-0.5">
        <label class="inline-flex items-center gap-2 text-[12px] font-medium cursor-pointer select-none">
          <input
            v-model="syncDraft.sync_on_startup"
            type="checkbox"
            class="accent-[var(--ds-accent-blue)]"
            data-testid="sync-on-startup-checkbox"
          />
          <span>{{ t('settings.syncOnStartupLabel') }}</span>
        </label>
        <p class="text-[11px] m-0" style="color: var(--ds-gray-900)">
          {{ t('settings.syncOnStartupHint') }}
        </p>
      </div>

      <!-- Dynamic parameters for GitHub -->
      <div v-if="syncDraft.provider === 'github'" class="space-y-3 pt-2" style="border-top: 1px solid var(--ds-gray-400)">
        <p class="text-[11px] m-0" style="color: var(--ds-gray-900)">{{ t('settings.githubHint') }}</p>
        <div class="grid grid-cols-1 sm:grid-cols-3 gap-3">
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.repo') }}</span>
            <input v-model="syncDraft.repo" type="text" class="ds-input w-full font-mono-num" placeholder="owner/usagesc-sync" />
          </label>
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.branch') }}</span>
            <input v-model="syncDraft.branch" type="text" class="ds-input w-full font-mono-num" placeholder="main" />
          </label>
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.rootPath') }}</span>
            <input v-model="syncDraft.root_path" type="text" class="ds-input w-full font-mono-num" placeholder="usagesc" />
          </label>
        </div>

        <div v-if="isDesktop" class="flex flex-wrap items-center gap-2">
          <span class="text-[12px] min-w-[130px]" style="color: var(--ds-gray-900)">{{ t('settings.githubPatLabel') }}</span>
          <input
            v-model="secretInputs.sync_token"
            type="password"
            class="ds-input flex-1 min-w-[180px] font-mono-num"
            :placeholder="t('settings.tokenEnterPlaceholder')"
          />
        </div>
      </div>

      <!-- Dynamic parameters for Gitea -->
      <div v-else-if="syncDraft.provider === 'gitea'" class="space-y-3 pt-2" style="border-top: 1px solid var(--ds-gray-400)">
        <p class="text-[11px] m-0" style="color: var(--ds-gray-900)">{{ t('settings.giteaHint') }}</p>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.endpoint') }}</span>
            <input v-model="syncDraft.endpoint" type="text" class="ds-input w-full font-mono-num" placeholder="https://git.example.com" />
          </label>
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.repo') }}</span>
            <input v-model="syncDraft.repo" type="text" class="ds-input w-full font-mono-num" placeholder="owner/usagesc-sync" />
          </label>
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.branch') }}</span>
            <input v-model="syncDraft.branch" type="text" class="ds-input w-full font-mono-num" placeholder="main" />
          </label>
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.rootPath') }}</span>
            <input v-model="syncDraft.root_path" type="text" class="ds-input w-full font-mono-num" placeholder="usagesc" />
          </label>
        </div>

        <label class="inline-flex items-center gap-2 text-[12px] cursor-pointer">
          <input v-model="syncDraft.insecure_tls" type="checkbox" class="accent-[var(--ds-accent-blue)]" />
          <span>{{ t('settings.insecureTlsLabel') }}</span>
        </label>

        <div v-if="isDesktop" class="flex flex-wrap items-center gap-2">
          <span class="text-[12px] min-w-[130px]" style="color: var(--ds-gray-900)">{{ t('settings.giteaTokenLabel') }}</span>
          <input
            v-model="secretInputs.sync_token"
            type="password"
            class="ds-input flex-1 min-w-[180px] font-mono-num"
            :placeholder="t('settings.tokenEnterPlaceholder')"
          />
        </div>
      </div>

      <!-- Dynamic parameters for WebDAV -->
      <div v-else-if="syncDraft.provider === 'webdav'" class="space-y-3 pt-2" style="border-top: 1px solid var(--ds-gray-400)">
        <p class="text-[11px] m-0" style="color: var(--ds-gray-900)">{{ t('settings.webdavHint') }}</p>
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.webdavUrlLabel') }}</span>
            <input v-model="syncDraft.endpoint" type="text" class="ds-input w-full font-mono-num" placeholder="https://dav.jianguoyun.com/dav/" />
          </label>
          <label class="block space-y-1 text-[12px]">
            <span style="color: var(--ds-gray-900)">{{ t('settings.rootPath') }}</span>
            <input v-model="syncDraft.root_path" type="text" class="ds-input w-full font-mono-num" placeholder="usagesc" />
          </label>
        </div>

        <div v-if="isDesktop" class="space-y-2">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-[12px] min-w-[160px]" style="color: var(--ds-gray-900)">{{ t('settings.webdavUserLabel') }}</span>
            <input
              v-model="secretInputs.sync_username"
              type="text"
              class="ds-input flex-1 min-w-[160px] font-mono-num"
              placeholder="user@example.com"
            />
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <span class="text-[12px] min-w-[160px]" style="color: var(--ds-gray-900)">{{ t('settings.webdavPassLabel') }}</span>
            <input
              v-model="secretInputs.sync_token"
              type="password"
              class="ds-input flex-1 min-w-[160px] font-mono-num"
              :placeholder="t('settings.tokenEnterPlaceholder')"
            />
          </div>
        </div>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 pt-1" style="border-top: 1px solid var(--ds-gray-400)">
        <div class="flex flex-wrap items-center gap-2 text-[11px]" style="color: var(--ds-gray-900)">
          <span class="ds-badge">
            {{ t('settings.syncStatusLabel') }}: {{ syncStatusLabelText(appState.syncStatus) }}
          </span>
          <span class="font-mono-num">
            {{ t('settings.syncDirtyShards', { n: appState.dirtyMonths }) }}
          </span>
          <span class="font-mono-num">
            {{
              appState.lastSyncedMS > 0
                ? formatShortTime(appState.lastSyncedMS, locale)
                : t('settings.syncNeverSynced')
            }}
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            class="ds-btn"
            :disabled="syncDraft.provider === 'none' || savingKey === 'sync:test'"
            @click="onTestSyncConnection"
          >
            {{ t('settings.testSyncConnection') }}
          </button>
          <button
            type="button"
            class="ds-btn"
            :disabled="syncDraft.provider === 'none' || savingKey === 'sync:now' || appState.syncing"
            @click="onSyncNowFromSettings"
          >
            {{ t('settings.syncNowBtn') }}
          </button>
          <button type="button" class="ds-btn ds-btn-primary" :disabled="savingKey === 'sync'" @click="onSaveSyncChannel">
            {{ t('settings.saveSync') }}
          </button>
        </div>
      </div>

      <p
        v-if="appState.lastSyncError"
        class="text-[11px] font-mono-num m-0 allow-select"
        style="color: var(--ds-status-amber)"
      >
        {{ appState.lastSyncError }}
      </p>
    </section>

    <!-- 3. Independent End-to-End Encryption Card -->
    <section id="sec-e2ee" class="ds-card p-4 space-y-3">
      <div>
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('settings.e2eeTitle') }}
        </h2>
        <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
          {{ t('settings.e2eeDesc') }}
        </p>
      </div>

      <label class="inline-flex items-center gap-2 text-[12px] cursor-pointer select-none">
        <input v-model="syncDraft.e2ee_enabled" type="checkbox" class="accent-[var(--ds-accent-blue)]" />
        <span>{{ t('settings.e2eeEnabled') }}</span>
      </label>

      <div v-if="isDesktop" class="flex flex-wrap items-center gap-2 pt-1">
        <span class="text-[12px] min-w-[130px]" style="color: var(--ds-gray-900)">{{ t('settings.e2eePassLabel') }}</span>
        <input
          v-model="secretInputs.e2ee_passphrase"
          type="password"
          class="ds-input flex-1 min-w-[180px] font-mono-num"
          :placeholder="t('settings.e2eePassPlaceholder')"
        />
      </div>

      <div class="flex justify-end">
        <button type="button" class="ds-btn ds-btn-primary" :disabled="savingKey === 'e2ee'" @click="onSaveE2ee">
          {{ t('settings.saveE2ee') }}
        </button>
      </div>
    </section>

    <!-- 4. Pricing & Currency -->
    <section id="sec-pricing" class="ds-card p-4 space-y-3">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
            {{ t('settings.pricingTitle') }}
          </h2>
          <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.pricingDesc') }}
          </p>
        </div>
        <div class="flex items-center gap-1.5">
          <button type="button" class="ds-btn" :disabled="savingKey === 'pricing:litellm'" @click="onUpdateRemotePricing()">
            {{ t('settings.updateLiteLLM') }}
          </button>
        </div>
      </div>

      <div class="pt-1 space-y-2">
        <div class="flex items-center justify-between">
          <span class="text-[12px] font-medium" style="color: var(--ds-gray-1000)">{{ t('settings.overridesTitle') }}</span>
          <button type="button" class="ds-btn h-7 text-[11px]" @click="addOverrideRow">
            <Icon name="plus" :size="12" />
            <span>{{ t('settings.addOverride') }}</span>
          </button>
        </div>

        <div v-for="(ov, idx) in overridesDraft" :key="idx" class="grid grid-cols-[1fr_1.4fr_80px_70px_32px] gap-1.5 items-center">
          <input v-model="ov.tool" type="text" class="ds-input font-mono-num" :placeholder="t('settings.tool')" />
          <input v-model="ov.model_pattern" type="text" class="ds-input font-mono-num" :placeholder="t('settings.modelPattern')" />
          <input v-model.number="ov.multiplier" type="number" step="0.05" class="ds-input font-mono-num" :placeholder="t('settings.multiplier')" />
          <input v-model.number="ov.priority" type="number" class="ds-input font-mono-num" :placeholder="t('settings.priority')" />
          <button type="button" class="ds-icon-btn" :aria-label="t('common.remove')" @click="overridesDraft.splice(idx, 1)">
            <Icon name="trash" :size="14" />
          </button>
        </div>
      </div>

      <div class="flex items-center justify-between pt-1">
        <span class="text-[11px] font-mono-num" style="color: var(--ds-gray-700)">
          {{ pricingStatusText }}
        </span>
        <button type="button" class="ds-btn ds-btn-primary" :disabled="savingKey === 'pricing:save'" @click="onSavePricing">
          {{ t('settings.savePricing') }}
        </button>
      </div>
    </section>

    <!-- 5. Budgets -->
    <section id="sec-budgets" class="ds-card p-4 space-y-3">
      <div class="flex items-start justify-between gap-2">
        <div>
          <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
            {{ t('settings.budgetsTitle') }}
          </h2>
          <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.budgetsDesc') }}
          </p>
        </div>
        <button type="button" class="ds-btn h-7 text-[11px]" @click="addBudgetRow">
          <Icon name="plus" :size="12" />
          <span>{{ t('settings.addBudget') }}</span>
        </button>
      </div>

      <div v-for="(b, idx) in budgetsDraft" :key="idx" class="grid grid-cols-2 sm:grid-cols-[1.2fr_88px_90px_100px_80px_70px_30px_32px] gap-1.5 items-center">
        <input v-model="b.name" type="text" class="ds-input" :placeholder="t('settings.ruleName')" />
        <select v-model="b.period" class="ds-select">
          <option value="daily">{{ t('settings.daily') }}</option>
          <option value="monthly">{{ t('settings.monthly') }}</option>
        </select>
        <input v-model="b.scope_tool" type="text" class="ds-input font-mono-num" :placeholder="t('settings.scopeTool')" />
        <select v-model="b.metric" class="ds-select">
          <option value="cost_usd">USD</option>
          <option value="total_tokens">Tokens</option>
        </select>
        <input v-model.number="b.limit_value" type="number" min="0" class="ds-input font-mono-num" :placeholder="t('settings.limitValue')" />
        <input v-model.number="b.warn_percent" type="number" min="1" max="100" class="ds-input font-mono-num" :placeholder="t('settings.warnPercent')" />
        <input v-model="b.enabled" type="checkbox" class="mx-auto accent-[var(--ds-accent-blue)]" :aria-label="t('settings.enabled')" />
        <button type="button" class="ds-icon-btn" :aria-label="t('common.remove')" @click="budgetsDraft.splice(idx, 1)">
          <Icon name="trash" :size="14" />
        </button>
      </div>

      <div class="flex justify-end">
        <button type="button" class="ds-btn ds-btn-primary" :disabled="savingKey === 'budgets'" @click="onSaveBudgets">
          {{ t('settings.saveBudgets') }}
        </button>
      </div>
    </section>

    <!-- 6. Local Engine Connection (Debug mode only) -->
    <section v-if="appState.debugMode" id="sec-connection" class="ds-card p-4 space-y-3">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
            {{ t('settings.connTitle') }}
          </h2>
          <p class="text-[12px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.connDesc') }}
          </p>
        </div>
        <span v-if="isDesktop" class="ds-badge">{{ t('settings.managedSidecarBadge') }}</span>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
        <label class="block space-y-1 text-[12px]">
          <span style="color: var(--ds-gray-900)">{{ t('settings.apiBase') }}</span>
          <input v-model="draftConn.baseUrl" type="text" class="ds-input w-full font-mono-num" />
        </label>
        <label class="block space-y-1 text-[12px]">
          <span style="color: var(--ds-gray-900)">{{ t('settings.apiToken') }}</span>
          <input v-model="draftConn.token" type="password" class="ds-input w-full font-mono-num" />
        </label>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2">
        <button
          type="button"
          class="ds-btn"
          @click="appState.connectionMode === 'demo' ? onTestConnect() : switchToDemoMode()"
        >
          <Icon name="plug" :size="13" />
          <span>{{ appState.connectionMode === 'demo' ? t('settings.switchToLive') : t('settings.switchToDemo') }}</span>
        </button>
        <button type="button" class="ds-btn ds-btn-primary" :disabled="savingKey === 'conn'" @click="onTestConnect">
          {{ t('settings.testAndSave') }}
        </button>
      </div>
    </section>

    <CollectorPathsModal
      :open="pathsModalTool !== null"
      :collector="activePathsItem?.status ?? null"
      :initial-paths="activePathsItem?.customPaths ?? []"
      :is-desktop="isDesktop"
      :saving="savingKey.startsWith('col:')"
      @close="pathsModalTool = null"
      @save="onSaveCollectorPaths"
    />

    <ExchangeRateModal
      :open="exchangeModalOpen"
      :cny-rate="cnyRateDraft"
      :saving="savingKey === 'global:rate'"
      @close="exchangeModalOpen = false"
      @save="onSaveExchangeRate"
    />
  </div>
</template>

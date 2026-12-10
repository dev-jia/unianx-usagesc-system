<script setup lang="ts">
import { ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import {
  appState,
  connectLiveDaemon,
  pushToast,
  setTab,
  switchToDemoMode,
  toggleTheme,
  triggerSyncNow,
} from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { NavTab } from '@/types/api'

const { t, toggleLocale } = useI18n()

const tabs: Array<{ id: NavTab; key: string }> = [
  { id: 'overview', key: 'nav.overview' },
  { id: 'sessions', key: 'nav.sessions' },
  { id: 'models', key: 'nav.models' },
]

const draftBase = ref(appState.apiBase)
const draftToken = ref(appState.apiToken)
const connecting = ref(false)

watch(
  () => [appState.apiBase, appState.apiToken],
  ([b, tok]) => {
    draftBase.value = b
    draftToken.value = tok
  },
)

function statusDotColor(): string {
  if (appState.connectionMode === 'demo') return 'var(--ds-accent-blue)'
  if (appState.connectionStatus === 'connected') return 'var(--ds-status-emerald)'
  if (appState.connectionStatus === 'unauthorized') return 'var(--ds-status-red)'
  return 'var(--ds-status-amber)'
}

function statusTooltip(): string {
  if (appState.connectionMode === 'demo') return `${t('header.syncNow')} · ${t('header.demoMode')}`
  if (appState.connectionStatus === 'connected') return `${t('header.syncNow')} · ${t('header.connected')}`
  return `${t('header.syncNow')} · ${t('header.offlineTitle')}`
}

async function onSyncClick() {
  if (appState.connectionStatus === 'offline' && appState.connectionMode === 'live') {
    await connectLiveDaemon()
    return
  }
  try {
    const res = await triggerSyncNow()
    if (res.provider && ((res.pushed_shards ?? 0) > 0 || (res.pulled_events ?? 0) > 0)) {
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
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'sync failed' }), 'error')
  }
}

async function onConnectSubmit() {
  connecting.value = true
  try {
    const ok = await connectLiveDaemon(draftBase.value, draftToken.value)
    if (ok) {
      pushToast(t('header.connected'), 'success')
    }
  } finally {
    connecting.value = false
  }
}
</script>

<template>
  <header class="w-full" style="border-bottom: 1px solid var(--ds-gray-400)">
    <div class="flex items-center justify-between h-12">
      <!-- Left: 3 core view tabs only (no logo) -->
      <nav class="flex items-center gap-5 h-full" aria-label="Primary navigation">
        <button
          v-for="tab in tabs"
          :key="tab.id"
          type="button"
          class="relative h-full inline-flex items-center text-[13px] font-medium border-0 bg-transparent cursor-pointer px-0.5 transition-colors"
          :style="{
            color: appState.activeTab === tab.id ? 'var(--ds-gray-1000)' : 'var(--ds-gray-900)',
          }"
          @click="setTab(tab.id)"
        >
          <span>{{ t(tab.key) }}</span>
          <span
            v-if="appState.activeTab === tab.id"
            class="absolute bottom-0 left-0 right-0 h-[2px]"
            style="background-color: var(--ds-gray-1000)"
          />
        </button>
      </nav>

      <!-- Right: 4 right-aligned 16x16 linear icon buttons -->
      <div class="flex items-center gap-1">
        <button
          type="button"
          class="ds-icon-btn"
          :title="statusTooltip()"
          :aria-label="t('header.syncNow')"
          @click="onSyncClick"
        >
          <Icon name="refresh" :size="16" :spin="appState.syncing" />
          <span
            class="absolute top-1.5 right-1.5 w-1.5 h-1.5 rounded-full"
            :style="{ backgroundColor: statusDotColor() }"
          />
        </button>

        <button
          type="button"
          class="ds-icon-btn"
          :title="t('header.switchLang')"
          :aria-label="t('header.switchLang')"
          @click="toggleLocale"
        >
          <Icon name="globe" :size="16" />
        </button>

        <button
          type="button"
          class="ds-icon-btn"
          :title="t('header.switchTheme')"
          :aria-label="t('header.switchTheme')"
          @click="toggleTheme"
        >
          <Icon :name="appState.theme === 'dark' ? 'sun' : 'moon'" :size="16" />
        </button>

        <button
          type="button"
          class="ds-icon-btn"
          :data-active="appState.activeTab === 'settings'"
          :title="t('header.openSettings')"
          :aria-label="t('header.openSettings')"
          @click="setTab('settings')"
        >
          <Icon name="settings" :size="16" />
        </button>
      </div>
    </div>

    <!-- Compact inline daemon connection prompt when offline/unauthorized -->
    <div
      v-if="appState.connectionMode === 'live' && (appState.connectionStatus === 'offline' || appState.connectionStatus === 'unauthorized')"
      class="py-3 mb-3 ds-card px-3.5"
      style="margin-top: 10px"
    >
      <div class="flex flex-wrap items-center justify-between gap-2 mb-2">
        <div class="flex items-center gap-2 text-[12px] font-medium" style="color: var(--ds-gray-1000)">
          <Icon name="alert" :size="14" />
          <span>
            {{
              appState.connectionStatus === 'unauthorized'
                ? t('header.unauthorizedTitle')
                : t('header.offlineTitle')
            }}
          </span>
        </div>
        <button type="button" class="ds-btn h-7 text-[11px]" @click="switchToDemoMode">
          {{ t('header.useDemo') }}
        </button>
      </div>
      <p class="text-[12px] m-0 mb-2.5" style="color: var(--ds-gray-900)">
        {{ t('header.offlineHint') }}
      </p>
      <form class="flex flex-wrap items-center gap-2" @submit.prevent="onConnectSubmit">
        <input
          v-model="draftBase"
          type="text"
          class="ds-input font-mono-num flex-1 min-w-[180px]"
          placeholder="http://127.0.0.1:18080"
          aria-label="Daemon URL"
        />
        <input
          v-model="draftToken"
          type="password"
          class="ds-input font-mono-num flex-1 min-w-[160px]"
          placeholder="Bearer token"
          aria-label="Bearer token"
        />
        <button type="submit" class="ds-btn ds-btn-primary" :disabled="connecting">
          {{ t('header.connect') }}
        </button>
      </form>
    </div>
  </header>
</template>

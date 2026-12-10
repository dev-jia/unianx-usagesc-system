<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import FilterBar from '@/components/layout/FilterBar.vue'
import TopHeader from '@/components/layout/TopHeader.vue'
import ShareCardModal from '@/components/share/ShareCardModal.vue'
import { appState, initAppState } from '@/composables/useAppState'
import type { HeatmapDay, ModelSummary, OverviewResponse } from '@/types/api'
import ModelsDevicesView from '@/views/ModelsDevicesView.vue'
import OverviewView from '@/views/OverviewView.vue'
import SessionsView from '@/views/SessionsView.vue'
import SettingsView from '@/views/SettingsView.vue'

const shareOpen = ref(false)
const shareData = ref<{
  overview: OverviewResponse | null
  heatmapDays: HeatmapDay[]
  models: ModelSummary[]
}>({
  overview: null,
  heatmapDays: [],
  models: [],
})

function openShareModal(payload: {
  overview: OverviewResponse | null
  heatmapDays: HeatmapDay[]
  models: ModelSummary[]
}) {
  shareData.value = payload
  shareOpen.value = true
}

let desktopGuardsCleanup: (() => void) | null = null

function installDesktopCopyGuard() {
  if (typeof window === 'undefined' || !window.__TAURI_INTERNALS__) return
  document.documentElement.classList.add('desktop-no-select')

  const isCopyAllowedTarget = (target: EventTarget | null): boolean => {
    if (!(target instanceof Element)) return false
    if (target.closest('input, textarea, select, [contenteditable="true"]')) return true
    if (appState.debugMode && target.closest('.allow-select')) return true
    return false
  }

  const onContextMenu = (e: MouseEvent) => {
    if (!isCopyAllowedTarget(e.target)) {
      e.preventDefault()
    }
  }
  const onCopyOrCut = (e: ClipboardEvent) => {
    if (!isCopyAllowedTarget(e.target)) {
      e.preventDefault()
    }
  }
  const onKeyDown = (e: KeyboardEvent) => {
    if ((e.ctrlKey || e.metaKey) && !e.altKey) {
      const k = e.key.toLowerCase()
      if ((k === 'c' || k === 'x' || k === 'a') && !isCopyAllowedTarget(e.target)) {
        e.preventDefault()
      }
    }
  }

  document.addEventListener('contextmenu', onContextMenu)
  document.addEventListener('copy', onCopyOrCut)
  document.addEventListener('cut', onCopyOrCut)
  document.addEventListener('keydown', onKeyDown)

  desktopGuardsCleanup = () => {
    document.documentElement.classList.remove('desktop-no-select')
    document.removeEventListener('contextmenu', onContextMenu)
    document.removeEventListener('copy', onCopyOrCut)
    document.removeEventListener('cut', onCopyOrCut)
    document.removeEventListener('keydown', onKeyDown)
  }
}

onMounted(() => {
  void initAppState()
  installDesktopCopyGuard()
})

onBeforeUnmount(() => {
  desktopGuardsCleanup?.()
})
</script>

<template>
  <div class="min-h-screen" style="background-color: var(--ds-background-200); color: var(--ds-gray-1000)">
    <div class="max-w-[800px] mx-auto px-5 pb-12">
      <TopHeader />

      <FilterBar v-if="appState.activeTab !== 'settings'" />

      <main>
        <OverviewView
          v-if="appState.activeTab === 'overview'"
          @open-share="openShareModal"
        />
        <SessionsView v-else-if="appState.activeTab === 'sessions'" />
        <ModelsDevicesView v-else-if="appState.activeTab === 'models'" />
        <SettingsView v-else />
      </main>
    </div>

    <ShareCardModal
      :open="shareOpen"
      :overview="shareData.overview"
      :heatmap-days="shareData.heatmapDays"
      :models="shareData.models"
      @close="shareOpen = false"
    />

    <!-- Minimal bottom-right hairline toast notifications -->
    <div
      v-if="appState.toasts.length > 0"
      class="fixed bottom-4 right-4 z-50 flex flex-col gap-2 max-w-[320px]"
    >
      <div
        v-for="toast in appState.toasts"
        :key="toast.id"
        class="ds-card px-3 py-2 text-[12px] flex items-center gap-2"
        style="box-shadow: var(--ds-shadow-menu)"
      >
        <span
          class="w-2 h-2 rounded-full shrink-0"
          :style="{
            backgroundColor:
              toast.kind === 'error'
                ? 'var(--ds-status-red)'
                : toast.kind === 'warn'
                  ? 'var(--ds-status-amber)'
                  : toast.kind === 'success'
                    ? 'var(--ds-status-emerald)'
                    : 'var(--ds-accent-blue)',
          }"
        />
        <span>{{ toast.message }}</span>
      </div>
    </div>
  </div>
</template>

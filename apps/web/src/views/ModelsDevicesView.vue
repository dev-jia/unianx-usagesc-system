<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { appState, currentQuery, getActiveAdapter, handleAdapterError, selectDevice } from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { DeviceSummary, ModelSummary, WindowBlock } from '@/types/api'
import { formatCost, formatDuration, formatRelativeTime, formatShortTime, formatTokens } from '@/utils/format'

const { t, locale } = useI18n()

const devices = ref<DeviceSummary[]>([])
const models = ref<ModelSummary[]>([])
const windows = ref<WindowBlock[]>([])
const modelFilter = ref('')
const loading = ref(false)

let reqSeq = 0
async function loadData() {
  const mySeq = ++reqSeq
  loading.value = true
  try {
    const adapter = getActiveAdapter()
    const [devs, mods, winResp] = await Promise.all([
      adapter.getDevices(appState.includeEst),
      adapter.getModels(currentQuery.value),
      adapter.getWindow(5, appState.tool, appState.includeEst),
    ])
    if (mySeq !== reqSeq) return
    devices.value = devs
    models.value = mods
    windows.value = winResp.recent ?? []
  } catch (err) {
    handleAdapterError(err)
  } finally {
    if (mySeq === reqSeq) loading.value = false
  }
}

watch(
  [
    () => appState.period,
    () => appState.customDay,
    () => appState.device,
    () => appState.tool,
    () => appState.includeEst,
    () => appState.connectionMode,
    () => appState.refreshVersion,
  ],
  () => {
    void loadData()
  },
  { immediate: true },
)

const filteredModels = computed(() => {
  const q = modelFilter.value.trim().toLowerCase()
  if (!q) return models.value
  return models.value.filter(
    (m) => m.model.toLowerCase().includes(q) || m.provider.toLowerCase().includes(q),
  )
})
</script>

<template>
  <div class="space-y-4">
    <!-- Section 1: Devices 3-Column Grid -->
    <section>
      <div class="flex items-center justify-between mb-2">
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('models.devicesTitle') }}
        </h2>
        <span v-if="loading" class="text-[11px]" style="color: var(--ds-gray-700)">{{ t('common.loading') }}</span>
      </div>

      <div class="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
        <button
          v-for="d in devices"
          :key="d.device_id"
          type="button"
          class="ds-card text-left p-3.5 border-0 cursor-pointer transition-colors hover:opacity-95"
          :style="
            appState.device === d.device_id
              ? { boxShadow: '0 0 0 1.5px var(--ds-accent-blue)' }
              : {}
          "
          @click="selectDevice(appState.device === d.device_id ? 'all' : d.device_id)"
        >
          <div class="flex items-center justify-between gap-2 mb-1.5">
            <div class="flex items-center gap-1.5 min-w-0">
              <Icon name="monitor" :size="14" />
              <span class="font-mono-num text-[12px] font-semibold truncate" style="color: var(--ds-gray-1000)">
                {{ d.device_name }}
              </span>
            </div>
            <span v-if="d.is_local" class="ds-badge">{{ t('models.localBadge') }}</span>
          </div>

          <div class="text-[11px] font-mono-num mb-2" style="color: var(--ds-gray-700)">
            {{ d.os }}/{{ d.arch }} · {{ t('models.toolsUnit', { n: d.tool_count }) }}
          </div>

          <div class="flex items-baseline justify-between pt-2" style="border-top: 1px solid var(--ds-gray-400)">
            <span class="font-mono-num text-[14px] font-semibold" style="color: var(--ds-gray-1000)">
              {{ formatCost(d.cost_usd, appState.currency, appState.cnyRate) }}
            </span>
            <span class="font-mono-num text-[11px]" style="color: var(--ds-gray-900)">
              {{ formatTokens(d.total_tokens) }}
            </span>
          </div>
          <div class="text-[10px] font-mono-num mt-1" style="color: var(--ds-gray-700)">
            {{ formatRelativeTime(d.last_seen_ms, locale) }} · {{ t('models.eventsUnit', { n: d.event_count }) }}
          </div>
        </button>
      </div>
    </section>

    <!-- Section 2: 5h Rolling Windows -->
    <section class="ds-card overflow-hidden">
      <div class="px-3.5 py-2.5" style="border-bottom: 1px solid var(--ds-gray-400)">
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('models.windowsTitle') }}
        </h2>
      </div>

      <div v-if="windows.length === 0" class="px-3.5 py-5 text-center text-[12px]" style="color: var(--ds-gray-700)">
        {{ t('models.noWindows') }}
      </div>

      <div
        v-for="(w, idx) in windows.slice(0, 4)"
        :key="w.start_ms"
        class="px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2 text-[12px]"
        :style="idx > 0 ? 'border-top: 1px solid var(--ds-gray-400)' : ''"
      >
        <div class="flex items-center gap-2 font-mono-num">
          <span
            class="w-1.5 h-1.5 rounded-full"
            :style="{ backgroundColor: w.is_active ? 'var(--ds-accent-blue)' : 'var(--ds-gray-700)' }"
          />
          <span style="color: var(--ds-gray-1000)">
            {{ formatShortTime(w.start_ms, locale) }} → {{ formatShortTime(w.end_ms, locale) }}
          </span>
          <span class="ds-badge">{{ w.is_active ? t('models.activeNow') : t('models.completed') }}</span>
          <span v-if="w.is_active" class="text-[11px]" style="color: var(--ds-accent-blue)">
            {{ t('overview.leftTime', { dur: formatDuration(w.remaining_sec) }) }}
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-3 font-mono-num text-[11px]">
          <span style="color: var(--ds-gray-900)">
            {{ formatTokens(w.total_tokens) }} · {{ formatCost(w.cost_usd, appState.currency, appState.cnyRate) }}
          </span>
          <span style="color: var(--ds-gray-700)">
            {{ t('models.burnRate') }}: {{ formatTokens(w.burn_tokens_per_min) }}/min
          </span>
          <span v-if="w.is_active" style="color: var(--ds-gray-900)">
            {{ t('models.projected') }}: {{ formatCost(w.projected_cost_usd, appState.currency, appState.cnyRate) }}
          </span>
        </div>
      </div>
    </section>

    <!-- Section 3: 6-Column Model Cost & Efficiency Matrix -->
    <section class="ds-card overflow-hidden">
      <div class="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5" style="border-bottom: 1px solid var(--ds-gray-400)">
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('models.modelsTitle') }}
        </h2>
        <input
          v-model="modelFilter"
          type="text"
          class="ds-input w-[200px] h-7 text-[11px]"
          :placeholder="t('models.filterModels')"
        />
      </div>

      <div v-if="filteredModels.length === 0" class="px-3.5 py-6 text-center text-[12px]" style="color: var(--ds-gray-700)">
        {{ t('models.noModels') }}
      </div>

      <div v-else class="overflow-x-auto">
        <table class="w-full border-collapse text-left">
          <thead>
            <tr class="text-[11px]" style="color: var(--ds-gray-700); border-bottom: 1px solid var(--ds-gray-400)">
              <th class="py-2 px-3.5 font-medium">{{ t('models.colModel') }}</th>
              <th class="py-2 px-2.5 font-medium text-right">{{ t('models.colReqs') }}</th>
              <th class="py-2 px-2.5 font-medium text-right">{{ t('models.colTokens') }}</th>
              <th class="py-2 px-2.5 font-medium text-right">{{ t('models.colCache') }}</th>
              <th class="py-2 px-2.5 font-medium text-right">{{ t('models.colEff') }}</th>
              <th class="py-2 px-3.5 font-medium text-right">{{ t('models.colCost') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="(m, idx) in filteredModels"
              :key="m.model"
              class="text-[12px] font-mono-num"
              :style="idx > 0 ? 'border-top: 1px solid var(--ds-gray-400)' : ''"
            >
              <td class="py-2.5 px-3.5">
                <div class="flex items-center gap-1.5">
                  <span class="font-medium" style="color: var(--ds-gray-1000)">{{ m.model }}</span>
                  <span class="ds-badge">{{ m.provider || '—' }}</span>
                  <span v-if="m.has_estimated" class="ds-pill-est">~est</span>
                </div>
              </td>
              <td class="py-2.5 px-2.5 text-right" style="color: var(--ds-gray-900)">{{ m.request_count }}</td>
              <td class="py-2.5 px-2.5 text-right" style="color: var(--ds-gray-900)">{{ formatTokens(m.total_tokens) }}</td>
              <td class="py-2.5 px-2.5 text-right" style="color: var(--ds-gray-900)">{{ m.cache_hit_rate.toFixed(1) }}%</td>
              <td class="py-2.5 px-2.5 text-right" style="color: var(--ds-gray-900)">
                {{ formatCost(m.effective_per_1m, appState.currency, appState.cnyRate) }}
              </td>
              <td class="py-2.5 px-3.5 text-right font-semibold" style="color: var(--ds-gray-1000)">
                {{ formatCost(m.cost_usd, appState.currency, appState.cnyRate) }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

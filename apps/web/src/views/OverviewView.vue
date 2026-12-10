<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import BreakdownBar from '@/components/charts/BreakdownBar.vue'
import ContributionHeatmap from '@/components/charts/ContributionHeatmap.vue'
import TrendBarChart from '@/components/charts/TrendBarChart.vue'
import Icon from '@/components/icons/Icon.vue'
import {
  appState,
  currentQuery,
  drillDownToDay,
  getActiveAdapter,
  handleAdapterError,
  setTab,
} from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { HeatmapDay, HeatmapResponse, ModelSummary, OverviewResponse, TimeseriesPoint } from '@/types/api'
import { computePeriodRange, formatCost, formatDelta, formatDuration, formatTokens } from '@/utils/format'

const emit = defineEmits<{
  'open-share': [payload: { overview: OverviewResponse | null; heatmapDays: HeatmapDay[]; models: ModelSummary[] }]
}>()

const { t } = useI18n()

const overview = ref<OverviewResponse | null>(null)
const timeseries = ref<TimeseriesPoint[]>([])
const heatmapYear = ref(new Date().getFullYear())
const heatmap = ref<HeatmapResponse>({
  year: heatmapYear.value,
  days: [],
  active_days: 0,
  longest_streak: 0,
})
const models = ref<ModelSummary[]>([])
const groupBy = ref<'tool' | 'model'>('tool')
const chartMetric = ref<'cost' | 'tokens'>('cost')
const loading = ref(false)
const chartLoading = ref(false)

const activeRange = computed(() => computePeriodRange(appState.period, appState.customDay))

let reqSeq = 0
async function loadOverviewBundle() {
  const mySeq = ++reqSeq
  loading.value = true
  try {
    const adapter = getActiveAdapter()
    const q = currentQuery.value
    const [ov, ts, hm, ms] = await Promise.all([
      adapter.getOverview(q),
      adapter.getTimeseries({ ...q, granularity: activeRange.value.granularity, group_by: groupBy.value }),
      adapter.getHeatmap(heatmapYear.value, q),
      adapter.getModels(q),
    ])
    if (mySeq !== reqSeq) return
    overview.value = ov
    timeseries.value = ts
    heatmap.value = hm
    models.value = ms
  } catch (err) {
    handleAdapterError(err)
  } finally {
    if (mySeq === reqSeq) loading.value = false
  }
}

async function loadTimeseriesOnly() {
  chartLoading.value = true
  try {
    const q = currentQuery.value
    timeseries.value = await getActiveAdapter().getTimeseries({
      ...q,
      granularity: activeRange.value.granularity,
      group_by: groupBy.value,
    })
  } catch (err) {
    handleAdapterError(err)
  } finally {
    chartLoading.value = false
  }
}

async function loadHeatmapOnly() {
  try {
    heatmap.value = await getActiveAdapter().getHeatmap(heatmapYear.value, currentQuery.value)
  } catch (err) {
    handleAdapterError(err)
  }
}

watch(
  [
    () => appState.period,
    () => appState.customDay,
    () => appState.device,
    () => appState.tool,
    () => appState.includeEst,
    () => appState.currency,
    () => appState.connectionMode,
    () => appState.refreshVersion,
  ],
  () => {
    void loadOverviewBundle()
  },
  { immediate: true },
)

watch(groupBy, () => {
  void loadTimeseriesOnly()
})

watch(heatmapYear, () => {
  void loadHeatmapOnly()
})

const maxModelCost = computed(() => Math.max(0, ...models.value.slice(0, 6).map((m) => m.cost_usd)))

const windowPct = computed(() => {
  const w = overview.value?.active_window
  if (!w) return 0
  return Math.min(100, Math.max(2, (w.elapsed_sec / (5 * 3600)) * 100))
})

function onShareClick() {
  emit('open-share', {
    overview: overview.value,
    heatmapDays: heatmap.value.days,
    models: models.value,
  })
}
</script>

<template>
  <div class="space-y-4">
    <!-- Crosshair 2x2 Hairline KPI Card -->
    <section class="ds-card overflow-hidden">
      <div class="grid grid-cols-1 sm:grid-cols-2">
        <!-- Top-Left: Total spend -->
        <div
          class="relative p-4"
          style="border-bottom: 1px solid var(--ds-gray-400)"
        >
          <div class="flex items-center justify-between gap-2 mb-1.5">
            <span class="text-[12px] font-medium" style="color: var(--ds-gray-900)">
              {{ t('overview.totalSpend') }}
            </span>
            <span v-if="overview?.has_estimated" class="ds-pill-est">~est</span>
          </div>
          <div class="flex items-baseline gap-2.5 flex-wrap">
            <span class="kpi-num text-[28px] leading-tight" style="color: var(--ds-gray-1000)">
              {{ formatCost(overview?.total_cost_usd ?? 0, appState.currency, appState.cnyRate) }}
            </span>
            <span
              v-if="overview && Math.abs(overview.cost_delta_pct) >= 0.1"
              class="font-mono-num text-[11px]"
              :style="{
                color: overview.cost_delta_pct > 0 ? 'var(--ds-status-amber)' : 'var(--ds-status-emerald)',
              }"
            >
              {{ formatDelta(overview.cost_delta_pct) }} {{ t('overview.vsPrev') }}
            </span>
          </div>
        </div>

        <!-- Top-Right: Total tokens + fixed 28x28 Share icon button -->
        <div
          class="relative p-4 sm:border-l"
          style="border-bottom: 1px solid var(--ds-gray-400); border-color: var(--ds-gray-400)"
        >
          <div class="flex items-center justify-between gap-2 mb-1.5">
            <span class="text-[12px] font-medium" style="color: var(--ds-gray-900)">
              {{ t('overview.totalTokens') }}
            </span>
            <button
              type="button"
              class="ds-icon-btn !w-7 !h-7 shrink-0 -mr-1 -mt-1"
              :title="t('overview.shareCard')"
              :aria-label="t('overview.shareCard')"
              @click="onShareClick"
            >
              <Icon name="share" :size="15" />
            </button>
          </div>
          <div class="kpi-num text-[28px] leading-tight mb-1" style="color: var(--ds-gray-1000)">
            {{ formatTokens(overview?.total_tokens ?? 0) }}
          </div>
          <div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] font-mono-num" style="color: var(--ds-gray-900)">
            <span>{{ t('overview.input') }} {{ formatTokens(overview?.input_tokens ?? 0) }}</span>
            <span>·</span>
            <span>{{ t('overview.output') }} {{ formatTokens(overview?.output_tokens ?? 0) }}</span>
            <span>·</span>
            <span>{{ t('overview.cacheRead') }} {{ formatTokens(overview?.cache_read_tokens ?? 0) }}</span>
          </div>
        </div>

        <!-- Bottom-Left: Cache efficiency -->
        <div class="p-4 border-b sm:border-b-0" style="border-color: var(--ds-gray-400)">
          <div class="flex items-center justify-between gap-2 mb-1">
            <span class="text-[12px] font-medium" style="color: var(--ds-gray-900)">
              {{ t('overview.cacheEfficiency') }}
            </span>
            <span v-if="overview && overview.exact_ratio < 0.999" class="text-[11px] font-mono-num" style="color: var(--ds-gray-700)">
              {{ t('overview.exactShare', { pct: (overview.exact_ratio * 100).toFixed(0) }) }}
            </span>
          </div>
          <div class="flex items-baseline gap-2.5 flex-wrap">
            <span class="kpi-num text-[20px]" style="color: var(--ds-gray-1000)">
              {{ (overview?.cache_hit_rate ?? 0).toFixed(1) }}%
            </span>
            <span class="text-[11px] font-mono-num" style="color: var(--ds-gray-900)">
              {{
                t('overview.cacheSaved', {
                  cost: formatCost(overview?.cache_saved_usd ?? 0, appState.currency, appState.cnyRate),
                })
              }}
            </span>
          </div>
        </div>

        <!-- Bottom-Right: Active 5h rolling window -->
        <div class="p-4 sm:border-l" style="border-color: var(--ds-gray-400)">
          <div class="flex items-center justify-between gap-2 mb-1">
            <span class="text-[12px] font-medium" style="color: var(--ds-gray-900)">
              {{ t('overview.window5h') }}
            </span>
            <span
              v-if="overview?.active_window"
              class="text-[11px] font-mono-num flex items-center gap-1.5"
              style="color: var(--ds-gray-900)"
            >
              <span class="w-1.5 h-1.5 rounded-full" style="background-color: var(--ds-accent-blue)" />
              {{ t('overview.leftTime', { dur: formatDuration(overview.active_window.remaining_sec) }) }}
            </span>
          </div>

          <template v-if="overview?.active_window">
            <div class="flex items-baseline justify-between gap-2 mb-1.5">
              <span class="kpi-num text-[20px]" style="color: var(--ds-gray-1000)">
                {{ formatTokens(overview.active_window.total_tokens) }}
              </span>
              <span class="text-[11px] font-mono-num" style="color: var(--ds-gray-900)">
                {{ formatCost(overview.active_window.cost_usd, appState.currency, appState.cnyRate) }}
                · {{ formatCost(overview.active_window.burn_usd_per_hour, appState.currency, appState.cnyRate) }}/h
              </span>
            </div>
            <div class="h-1 rounded-full overflow-hidden" style="background-color: var(--ds-gray-100)">
              <div
                class="h-full rounded-full transition-all"
                :style="{ width: `${windowPct}%`, backgroundColor: 'var(--ds-accent-blue)' }"
              />
            </div>
          </template>
          <div v-else class="text-[12px] pt-1" style="color: var(--ds-gray-700)">
            {{ t('overview.noActiveWindow') }}
          </div>
        </div>
      </div>
    </section>

    <!-- Stacked Daily/Hourly Usage Chart -->
    <TrendBarChart
      :points="timeseries"
      v-model:group-by="groupBy"
      v-model:metric="chartMetric"
      :granularity="activeRange.granularity"
      :loading="chartLoading || loading"
      @select-day="drillDownToDay"
    />

    <!-- 52-Week Monochrome Heatmap -->
    <ContributionHeatmap
      v-model:year="heatmapYear"
      :days="heatmap.days"
      :active-days="heatmap.active_days"
      :longest-streak="heatmap.longest_streak"
      @select-day="drillDownToDay"
    />

    <!-- Top Models Breakdown -->
    <section class="ds-card overflow-hidden">
      <div class="flex items-center justify-between px-3.5 py-3">
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('overview.topModelsTitle') }}
        </h2>
        <button
          type="button"
          class="text-[12px] font-medium border-0 bg-transparent cursor-pointer p-0"
          style="color: var(--ds-accent-blue)"
          @click="setTab('models')"
        >
          {{ t('overview.viewAllModels') }}
        </button>
      </div>

      <div v-if="models.length === 0" class="px-3.5 py-6 text-center text-[12px]" style="color: var(--ds-gray-700); border-top: 1px solid var(--ds-gray-400)">
        {{ t('overview.noData') }}
      </div>
      <BreakdownBar
        v-for="m in models.slice(0, 6)"
        :key="m.model"
        :item="m"
        :max-cost="maxModelCost"
      />
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import ShareCardSvg, { type ShareTopModel } from '@/components/share/ShareCardSvg.vue'
import { appState, pushToast } from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { HeatmapDay, ModelSummary, OverviewResponse } from '@/types/api'
import { formatCost, formatTokens, toLocalDayKey } from '@/utils/format'
import { exportSvgToPngBlob, serializeSvgElement, triggerBlobDownload } from '@/utils/shareExport'

const props = defineProps<{
  open: boolean
  overview: OverviewResponse | null
  heatmapDays: HeatmapDay[]
  models: ModelSummary[]
}>()

const emit = defineEmits<{
  close: []
}>()

const { t } = useI18n()

const layout = ref<'landscape' | 'portrait'>('landscape')
const cardTheme = ref<'light' | 'dark'>(appState.theme)
const exporting = ref(false)
const svgWrap = ref<HTMLElement | null>(null)

const periodLabel = computed(() => {
  if (appState.customDay) return appState.customDay
  const map: Record<string, string> = {
    today: t('filter.today'),
    '7d': t('filter.days7'),
    '30d': t('filter.days30'),
    year: t('filter.year'),
    all: t('filter.all'),
  }
  return map[appState.period] ?? t('filter.days30')
})

const dateRangeLabel = computed(() => {
  if (!props.overview) return toLocalDayKey(new Date())
  if (!props.overview.from_ms) return t('filter.allTimeRange')
  const f = toLocalDayKey(new Date(props.overview.from_ms))
  const e = toLocalDayKey(new Date(props.overview.to_ms))
  return f === e ? f : `${f} — ${e}`
})

const totalCostFormatted = computed(() => {
  if (!props.overview) return formatCost(0, appState.currency, appState.cnyRate)
  return formatCost(props.overview.total_cost_usd, appState.currency, appState.cnyRate)
})

const totalTokensFormatted = computed(() => formatTokens(props.overview?.total_tokens ?? 0))

const topModels = computed<ShareTopModel[]>(() => {
  const total = props.models.reduce((s, m) => s + m.cost_usd, 0)
  return props.models.slice(0, 3).map((m) => ({
    model: m.model,
    sharePct: total > 0 ? (m.cost_usd / total) * 100 : 0,
    costFormatted: formatCost(m.cost_usd, appState.currency, appState.cnyRate),
  }))
})

const generatedDate = computed(() => toLocalDayKey(new Date()))

function getSvgElement(): SVGSVGElement | null {
  return svgWrap.value?.querySelector('svg') ?? null
}

async function onDownloadPng() {
  const svg = getSvgElement()
  if (!svg || exporting.value) return
  exporting.value = true
  try {
    const w = layout.value === 'portrait' ? 1080 : 1200
    const h = layout.value === 'portrait' ? 1350 : 630
    const blob = await exportSvgToPngBlob(svg, w, h, 2)
    triggerBlobDownload(blob, `usagesc-${generatedDate.value}-${layout.value}.png`)
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'export failed' }), 'error')
  } finally {
    exporting.value = false
  }
}

async function onCopyPng() {
  const svg = getSvgElement()
  if (!svg || exporting.value) return
  exporting.value = true
  try {
    const w = layout.value === 'portrait' ? 1080 : 1200
    const h = layout.value === 'portrait' ? 1350 : 630
    const blob = await exportSvgToPngBlob(svg, w, h, 2)
    if (typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write) {
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': blob })])
      pushToast(t('share.copied'), 'success')
    } else {
      triggerBlobDownload(blob, `usagesc-${generatedDate.value}.png`)
    }
  } catch (err) {
    pushToast(t('settings.errorToast', { msg: err instanceof Error ? err.message : 'copy failed' }), 'error')
  } finally {
    exporting.value = false
  }
}

function onDownloadSvg() {
  const svg = getSvgElement()
  if (!svg) return
  const xml = serializeSvgElement(svg)
  triggerBlobDownload(
    new Blob([xml], { type: 'image/svg+xml;charset=utf-8' }),
    `usagesc-${generatedDate.value}-${layout.value}.svg`,
  )
}
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 flex items-center justify-center p-4"
    style="background-color: rgba(0, 0, 0, 0.45)"
    role="dialog"
    aria-modal="true"
    @click.self="emit('close')"
  >
    <div
      class="ds-card w-full max-w-[700px] max-h-[92vh] flex flex-col overflow-hidden"
      style="box-shadow: var(--ds-shadow-menu)"
    >
      <div class="flex items-center justify-between px-4 py-3" style="border-bottom: 1px solid var(--ds-gray-400)">
        <div>
          <h3 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
            {{ t('share.title') }}
          </h3>
          <p class="text-[11px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('share.subtitle') }}
          </p>
        </div>
        <button type="button" class="ds-icon-btn" :aria-label="t('common.close')" @click="emit('close')">
          <Icon name="x" :size="15" />
        </button>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5" style="border-bottom: 1px solid var(--ds-gray-400)">
        <div class="flex items-center gap-1.5">
          <button
            type="button"
            class="ds-btn h-7 text-[11px]"
            :class="layout === 'landscape' ? 'ds-btn-primary' : ''"
            @click="layout = 'landscape'"
          >
            {{ t('share.landscape') }}
          </button>
          <button
            type="button"
            class="ds-btn h-7 text-[11px]"
            :class="layout === 'portrait' ? 'ds-btn-primary' : ''"
            @click="layout = 'portrait'"
          >
            {{ t('share.portrait') }}
          </button>
        </div>

        <div class="flex items-center gap-1.5">
          <button
            type="button"
            class="ds-btn h-7 text-[11px]"
            :class="cardTheme === 'light' ? 'ds-btn-primary' : ''"
            @click="cardTheme = 'light'"
          >
            {{ t('share.themeLight') }}
          </button>
          <button
            type="button"
            class="ds-btn h-7 text-[11px]"
            :class="cardTheme === 'dark' ? 'ds-btn-primary' : ''"
            @click="cardTheme = 'dark'"
          >
            {{ t('share.themeDark') }}
          </button>
        </div>
      </div>

      <div
        ref="svgWrap"
        class="p-4 overflow-auto flex items-center justify-center"
        style="background-color: var(--ds-background-200)"
      >
        <div :class="layout === 'portrait' ? 'max-w-[360px] w-full' : 'w-full'">
          <ShareCardSvg
            :layout="layout"
            :theme="cardTheme"
            :palette="appState.palette"
            :period-label="periodLabel"
            :date-range-label="dateRangeLabel"
            :device-count="appState.devices.length || 1"
            :total-cost-formatted="totalCostFormatted"
            :total-tokens-formatted="totalTokensFormatted"
            :cache-hit-rate="overview?.cache_hit_rate ?? 0"
            :has-estimated="overview?.has_estimated ?? false"
            :recent-heatmap-days="heatmapDays"
            :top-models="topModels"
            :generated-date="generatedDate"
          />
        </div>
      </div>

      <div class="flex flex-wrap items-center justify-end gap-2 px-4 py-3" style="border-top: 1px solid var(--ds-gray-400)">
        <button type="button" class="ds-btn" @click="onDownloadSvg">
          <Icon name="download" :size="14" />
          <span>{{ t('share.downloadSvg') }}</span>
        </button>
        <button type="button" class="ds-btn" :disabled="exporting" @click="onCopyPng">
          <Icon name="copy" :size="14" />
          <span>{{ t('share.copyPng') }}</span>
        </button>
        <button type="button" class="ds-btn ds-btn-primary" :disabled="exporting" @click="onDownloadPng">
          <Icon name="download" :size="14" />
          <span>{{ t('share.downloadPng') }}</span>
        </button>
      </div>
    </div>
  </div>
</template>

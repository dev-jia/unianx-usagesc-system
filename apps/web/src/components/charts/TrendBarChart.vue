<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { appState } from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { TimeseriesPoint } from '@/types/api'
import {
  formatCost,
  formatTokens,
  TOOL_MAP,
  toolLabel,
} from '@/utils/format'
import { THEME_COLORS } from '@/utils/themes'

const props = defineProps<{
  points: TimeseriesPoint[]
  groupBy: 'tool' | 'model'
  metric: 'cost' | 'tokens'
  granularity: 'hour' | 'day' | 'month'
  loading?: boolean
}>()

const emit = defineEmits<{
  'update:groupBy': [val: 'tool' | 'model']
  'update:metric': [val: 'cost' | 'tokens']
  'select-day': [dayKey: string]
}>()

const { t } = useI18n()

const wrapRef = ref<HTMLElement | null>(null)
const containerWidth = ref(680)
let ro: ResizeObserver | null = null

onMounted(() => {
  if (wrapRef.value) {
    containerWidth.value = Math.max(300, wrapRef.value.clientWidth || 680)
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver((entries) => {
        for (const entry of entries) {
          containerWidth.value = Math.max(300, Math.round(entry.contentRect.width))
        }
      })
      ro.observe(wrapRef.value)
    }
  }
})

onBeforeUnmount(() => {
  ro?.disconnect()
})

interface SeriesInfo {
  key: string
  label: string
  color: string
  total: number
}

interface BarBucket {
  bucket: string
  total: number
  segments: Array<{ key: string; label: string; color: string; val: number; y0: number; y1: number }>
}

const PAD_L = 44
const PAD_R = 10
const PAD_T = 12
const PAD_B = 24
const CHART_H = 186

const chartData = computed(() => {
  const themeColors = THEME_COLORS[appState.palette][appState.theme]
  const palette = [...themeColors.series, themeColors.textMuted]
  const valOf = (p: TimeseriesPoint) => (props.metric === 'cost' ? p.cost_usd : p.total_tokens)

  const groupTotals = new Map<string, number>()
  const bucketsSet = new Set<string>()
  for (const p of props.points) {
    bucketsSet.add(p.bucket)
    groupTotals.set(p.group, (groupTotals.get(p.group) ?? 0) + valOf(p))
  }

  const sortedGroups = [...groupTotals.entries()].sort((a, b) => b[1] - a[1])
  const topKeys = new Set(sortedGroups.slice(0, 5).map(([k]) => k))
  const hasOther = sortedGroups.length > 5

  const colorFor = (key: string, idx: number) => {
    if (key === '__other__') return themeColors.textMuted
    if (props.groupBy === 'tool' && TOOL_MAP[key]) {
      return appState.theme === 'dark' ? TOOL_MAP[key].darkColor : TOOL_MAP[key].color
    }
    return palette[idx % palette.length]
  }

  const seriesList: SeriesInfo[] = sortedGroups.slice(0, 5).map(([k, total], idx) => ({
    key: k,
    label: props.groupBy === 'tool' ? toolLabel(k) : k,
    color: colorFor(k, idx),
    total,
  }))
  if (hasOther) {
    const otherTot = sortedGroups.slice(5).reduce((s, [, v]) => s + v, 0)
    seriesList.push({
      key: '__other__',
      label: t('overview.other'),
      color: colorFor('__other__', 5),
      total: otherTot,
    })
  }
  const seriesMap = new Map(seriesList.map((s) => [s.key, s]))

  const buckets = [...bucketsSet].sort()
  const rawBars: Array<{ bucket: string; total: number; parts: Map<string, number> }> = buckets.map((b) => ({
    bucket: b,
    total: 0,
    parts: new Map(),
  }))
  const barByBucket = new Map(rawBars.map((b) => [b.bucket, b]))

  for (const p of props.points) {
    const bar = barByBucket.get(p.bucket)
    if (!bar) continue
    const k = topKeys.has(p.group) ? p.group : '__other__'
    const v = valOf(p)
    bar.parts.set(k, (bar.parts.get(k) ?? 0) + v)
    bar.total += v
  }

  const maxVal = Math.max(1e-9, ...rawBars.map((b) => b.total))
  const niceMax = niceUpper(maxVal, props.metric === 'cost')

  const bars: BarBucket[] = rawBars.map((b) => {
    let acc = 0
    const segments: BarBucket['segments'] = []
    for (const s of seriesList) {
      const v = b.parts.get(s.key) ?? 0
      if (v <= 0) continue
      const y0 = acc
      const y1 = acc + v
      acc = y1
      const meta = seriesMap.get(s.key)!
      segments.push({ key: s.key, label: meta.label, color: meta.color, val: v, y0, y1 })
    }
    return { bucket: b.bucket, total: b.total, segments }
  })

  return { seriesList, bars, niceMax }
})

function niceUpper(val: number, isCost: boolean): number {
  if (val <= 0) return isCost ? 1 : 1000
  const exp = Math.pow(10, Math.floor(Math.log10(val)))
  const frac = val / exp
  let step = 1
  if (frac > 5) step = 10
  else if (frac > 2) step = 5
  else if (frac > 1) step = 2
  const out = step * exp
  return out < val ? out * 1.25 : out
}

const plotW = computed(() => Math.max(120, containerWidth.value - PAD_L - PAD_R))
const plotH = CHART_H - PAD_T - PAD_B

function yPos(val: number): number {
  const ratio = Math.min(1, Math.max(0, val / chartData.value.niceMax))
  return PAD_T + plotH * (1 - ratio)
}

function formatYTick(val: number): string {
  if (props.metric === 'cost') {
    return formatCost(val, appState.currency, appState.cnyRate)
  }
  return formatTokens(val)
}

function shortBucketLabel(bucket: string): string {
  if (props.granularity === 'hour' && bucket.length >= 16) return bucket.slice(11, 16)
  if (bucket.length === 10) return bucket.slice(5)
  return bucket
}

const barGeom = computed(() => {
  const n = chartData.value.bars.length
  if (n === 0) return { slotW: 0, barW: 0 }
  const slotW = plotW.value / n
  const barW = Math.max(3, Math.min(26, slotW * 0.68))
  return { slotW, barW }
})

const hoverIdx = ref<number | null>(null)
const hoverPos = ref({ x: 0, y: 0 })

function onBarMove(idx: number, ev: MouseEvent) {
  hoverIdx.value = idx
  const rect = wrapRef.value?.getBoundingClientRect()
  if (rect) {
    hoverPos.value = {
      x: Math.min(rect.width - 190, Math.max(8, ev.clientX - rect.left + 10)),
      y: Math.max(8, ev.clientY - rect.top - 16),
    }
  }
}

function onBarClick(bucket: string) {
  if (/^\d{4}-\d{2}-\d{2}$/.test(bucket)) {
    emit('select-day', bucket)
  }
}
</script>

<template>
  <section class="ds-card p-4">
    <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
      <div class="flex items-center gap-2">
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('overview.trendTitle') }}
        </h2>
        <span v-if="loading" class="text-[11px]" style="color: var(--ds-gray-700)">
          {{ t('common.loading') }}
        </span>
      </div>

      <div class="flex items-center gap-1.5">
        <div
          class="inline-flex p-0.5 rounded-[7px]"
          style="background-color: var(--ds-gray-100); box-shadow: var(--ds-shadow-border)"
        >
          <button
            type="button"
            class="h-[22px] px-2 rounded-[5px] text-[11px] font-medium border-0 cursor-pointer"
            :style="
              groupBy === 'tool'
                ? { backgroundColor: 'var(--ds-background-100)', color: 'var(--ds-gray-1000)', boxShadow: 'var(--ds-shadow-small)' }
                : { backgroundColor: 'transparent', color: 'var(--ds-gray-900)' }
            "
            @click="emit('update:groupBy', 'tool')"
          >
            {{ t('overview.byTool') }}
          </button>
          <button
            type="button"
            class="h-[22px] px-2 rounded-[5px] text-[11px] font-medium border-0 cursor-pointer"
            :style="
              groupBy === 'model'
                ? { backgroundColor: 'var(--ds-background-100)', color: 'var(--ds-gray-1000)', boxShadow: 'var(--ds-shadow-small)' }
                : { backgroundColor: 'transparent', color: 'var(--ds-gray-900)' }
            "
            @click="emit('update:groupBy', 'model')"
          >
            {{ t('overview.byModel') }}
          </button>
        </div>

        <div
          class="inline-flex p-0.5 rounded-[7px]"
          style="background-color: var(--ds-gray-100); box-shadow: var(--ds-shadow-border)"
        >
          <button
            type="button"
            class="h-[22px] px-2 rounded-[5px] text-[11px] font-medium border-0 cursor-pointer"
            :style="
              metric === 'cost'
                ? { backgroundColor: 'var(--ds-background-100)', color: 'var(--ds-gray-1000)', boxShadow: 'var(--ds-shadow-small)' }
                : { backgroundColor: 'transparent', color: 'var(--ds-gray-900)' }
            "
            @click="emit('update:metric', 'cost')"
          >
            {{ t('overview.metricCost') }}
          </button>
          <button
            type="button"
            class="h-[22px] px-2 rounded-[5px] text-[11px] font-medium border-0 cursor-pointer"
            :style="
              metric === 'tokens'
                ? { backgroundColor: 'var(--ds-background-100)', color: 'var(--ds-gray-1000)', boxShadow: 'var(--ds-shadow-small)' }
                : { backgroundColor: 'transparent', color: 'var(--ds-gray-900)' }
            "
            @click="emit('update:metric', 'tokens')"
          >
            {{ t('overview.metricTokens') }}
          </button>
        </div>
      </div>
    </div>

    <div ref="wrapRef" class="relative w-full select-none">
      <div
        v-if="chartData.bars.length === 0"
        class="h-[186px] flex items-center justify-center text-[12px]"
        style="color: var(--ds-gray-700)"
      >
        {{ t('overview.noData') }}
      </div>

      <svg
        v-else
        :width="containerWidth"
        :height="CHART_H"
        :viewBox="`0 0 ${containerWidth} ${CHART_H}`"
        class="block w-full overflow-visible"
        @mouseleave="hoverIdx = null"
      >
        <!-- Horizontal dashed gridlines -->
        <g v-for="frac in [0, 0.25, 0.5, 0.75, 1]" :key="frac">
          <line
            :x1="PAD_L"
            :x2="containerWidth - PAD_R"
            :y1="yPos(chartData.niceMax * frac)"
            :y2="yPos(chartData.niceMax * frac)"
            stroke="var(--ds-gray-400)"
            stroke-width="1"
            :stroke-dasharray="frac === 0 ? undefined : '2 3'"
          />
          <text
            :x="PAD_L - 6"
            :y="yPos(chartData.niceMax * frac) + 3"
            text-anchor="end"
            fill="var(--ds-gray-700)"
            font-size="10"
            class="font-mono-num"
          >
            {{ formatYTick(chartData.niceMax * frac) }}
          </text>
        </g>

        <!-- Stacked bars -->
        <g
          v-for="(bar, i) in chartData.bars"
          :key="bar.bucket"
          class="cursor-pointer"
          @mousemove="onBarMove(i, $event)"
          @click="onBarClick(bar.bucket)"
        >
          <rect
            :x="PAD_L + i * barGeom.slotW"
            :y="PAD_T"
            :width="barGeom.slotW"
            :height="plotH"
            :fill="hoverIdx === i ? 'var(--ds-gray-100)' : 'transparent'"
            rx="2"
          />
          <rect
            v-for="seg in bar.segments"
            :key="seg.key"
            :x="PAD_L + i * barGeom.slotW + (barGeom.slotW - barGeom.barW) / 2"
            :y="yPos(seg.y1)"
            :width="barGeom.barW"
            :height="Math.max(1, yPos(seg.y0) - yPos(seg.y1))"
            :fill="seg.color"
            rx="1.5"
          />

          <text
            v-if="i === 0 || i === chartData.bars.length - 1 || (chartData.bars.length > 6 && i % Math.ceil(chartData.bars.length / 6) === 0)"
            :x="PAD_L + i * barGeom.slotW + barGeom.slotW / 2"
            :y="CHART_H - 6"
            text-anchor="middle"
            fill="var(--ds-gray-700)"
            font-size="10"
            class="font-mono-num"
          >
            {{ shortBucketLabel(bar.bucket) }}
          </text>
        </g>
      </svg>

      <!-- Compact floating tooltip -->
      <div
        v-if="hoverIdx !== null && chartData.bars[hoverIdx]"
        class="pointer-events-none absolute z-20 p-2.5 rounded-[8px] min-w-[170px]"
        :style="{
          left: `${hoverPos.x}px`,
          top: `${hoverPos.y}px`,
          backgroundColor: 'var(--ds-background-100)',
          boxShadow: 'var(--ds-shadow-menu)',
        }"
      >
        <div class="flex items-center justify-between gap-3 mb-1.5 text-[11px] font-mono-num">
          <span style="color: var(--ds-gray-900)">{{ chartData.bars[hoverIdx].bucket }}</span>
          <span class="font-semibold" style="color: var(--ds-gray-1000)">
            {{ formatYTick(chartData.bars[hoverIdx].total) }}
          </span>
        </div>
        <div
          v-for="seg in [...chartData.bars[hoverIdx].segments].reverse()"
          :key="seg.key"
          class="flex items-center justify-between gap-3 text-[11px]"
        >
          <span class="flex items-center gap-1.5 truncate" style="color: var(--ds-gray-900)">
            <span class="w-2 h-2 rounded-[2px] shrink-0" :style="{ backgroundColor: seg.color }" />
            <span class="truncate max-w-[95px]">{{ seg.label }}</span>
          </span>
          <span class="font-mono-num" style="color: var(--ds-gray-1000)">{{ formatYTick(seg.val) }}</span>
        </div>
      </div>
    </div>

    <!-- Legend -->
    <div v-if="chartData.seriesList.length > 0" class="flex flex-wrap items-center gap-x-4 gap-y-1 mt-2 pt-2" style="border-top: 1px solid var(--ds-gray-400)">
      <div
        v-for="s in chartData.seriesList"
        :key="s.key"
        class="flex items-center gap-1.5 text-[11px]"
        style="color: var(--ds-gray-900)"
      >
        <span class="w-2 h-2 rounded-[2px]" :style="{ backgroundColor: s.color }" />
        <span>{{ s.label }}</span>
        <span class="font-mono-num" style="color: var(--ds-gray-700)">{{ formatYTick(s.total) }}</span>
      </div>
    </div>
  </section>
</template>

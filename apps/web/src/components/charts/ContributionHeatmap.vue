<script setup lang="ts">
import { computed, ref } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { appState } from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { HeatmapDay } from '@/types/api'
import { formatCost, formatTokens } from '@/utils/format'

const props = defineProps<{
  year: number
  days: HeatmapDay[]
  activeDays: number
  longestStreak: number
}>()

const emit = defineEmits<{
  'update:year': [year: number]
  'select-day': [dayKey: string]
}>()

const { t } = useI18n()

const CELL = 10
const GAP = 3
const STEP = CELL + GAP
const LEFT_PAD = 22
const TOP_PAD = 18

interface GridCell {
  col: number
  row: number
  day: HeatmapDay
}

const grid = computed(() => {
  const byKey = new Map(props.days.map((d) => [d.day_key, d]))
  const start = new Date(props.year, 0, 1)
  const leadEmpty = start.getDay() // 0 = Sunday
  const cells: GridCell[] = []
  const monthLabels: Array<{ col: number; label: string }> = []
  let lastMonth = -1
  let maxCol = 52

  for (let cur = new Date(start), idx = 0; cur.getFullYear() === props.year; cur.setDate(cur.getDate() + 1), idx++) {
    const key = `${props.year}-${String(cur.getMonth() + 1).padStart(2, '0')}-${String(cur.getDate()).padStart(2, '0')}`
    const slot = leadEmpty + idx
    const col = Math.floor(slot / 7)
    const row = slot % 7
    maxCol = Math.max(maxCol, col)
    if (cur.getMonth() !== lastMonth) {
      lastMonth = cur.getMonth()
      monthLabels.push({
        col,
        label: cur.toLocaleString('en-US', { month: 'short' }),
      })
    }
    const day = byKey.get(key) ?? {
      day_key: key,
      cost_usd: 0,
      total_tokens: 0,
      event_count: 0,
      level: 0,
      has_estimated: false,
    }
    cells.push({ col, row, day })
  }

  const width = LEFT_PAD + (maxCol + 1) * STEP
  const height = TOP_PAD + 7 * STEP
  return { cells, monthLabels, width, height }
})

function levelFill(level: number): string {
  const clamped = Math.max(0, Math.min(4, level))
  return `var(--ds-heat-${clamped})`
}

const wrapRef = ref<HTMLElement | null>(null)
const hovered = ref<HeatmapDay | null>(null)
const tipPos = ref({ x: 0, y: 0 })

function onCellHover(day: HeatmapDay, ev: MouseEvent) {
  hovered.value = day
  const rect = wrapRef.value?.getBoundingClientRect()
  if (rect) {
    tipPos.value = {
      x: Math.min(rect.width - 175, Math.max(4, ev.clientX - rect.left + 8)),
      y: Math.max(4, ev.clientY - rect.top - 58),
    }
  }
}
</script>

<template>
  <section class="ds-card p-4">
    <div class="flex flex-wrap items-center justify-between gap-2 mb-3">
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
          {{ t('overview.heatmapTitle') }}
        </h2>
        <span class="text-[11px] font-mono-num" style="color: var(--ds-gray-900)">
          {{ t('overview.activeDays', { n: activeDays }) }} · {{ t('overview.longestStreak', { n: longestStreak }) }}
        </span>
      </div>

      <div class="flex items-center gap-1">
        <button
          type="button"
          class="ds-icon-btn w-6 h-6"
          aria-label="Previous year"
          @click="emit('update:year', year - 1)"
        >
          <Icon name="chevron-left" :size="13" />
        </button>
        <span class="font-mono-num text-[12px] font-medium px-1" style="color: var(--ds-gray-1000)">
          {{ year }}
        </span>
        <button
          type="button"
          class="ds-icon-btn w-6 h-6"
          aria-label="Next year"
          @click="emit('update:year', year + 1)"
        >
          <Icon name="chevron-right" :size="13" />
        </button>
      </div>
    </div>

    <div ref="wrapRef" class="relative w-full overflow-x-auto pb-1">
      <svg
        :viewBox="`0 0 ${grid.width} ${grid.height}`"
        class="block w-full min-w-[580px] h-auto select-none"
        @mouseleave="hovered = null"
      >
        <text
          v-for="m in grid.monthLabels"
          :key="`${m.col}-${m.label}`"
          :x="LEFT_PAD + m.col * STEP"
          y="10"
          fill="var(--ds-gray-700)"
          font-size="9"
          class="font-mono-num"
        >
          {{ m.label }}
        </text>

        <text :x="0" :y="TOP_PAD + 1 * STEP + 8" fill="var(--ds-gray-700)" font-size="8.5" class="font-mono-num">M</text>
        <text :x="0" :y="TOP_PAD + 3 * STEP + 8" fill="var(--ds-gray-700)" font-size="8.5" class="font-mono-num">W</text>
        <text :x="0" :y="TOP_PAD + 5 * STEP + 8" fill="var(--ds-gray-700)" font-size="8.5" class="font-mono-num">F</text>

        <rect
          v-for="c in grid.cells"
          :key="c.day.day_key"
          :x="LEFT_PAD + c.col * STEP"
          :y="TOP_PAD + c.row * STEP"
          :width="CELL"
          :height="CELL"
          rx="2"
          :fill="levelFill(c.day.level)"
          class="cursor-pointer transition-opacity hover:opacity-80"
          @mousemove="onCellHover(c.day, $event)"
          @click="emit('select-day', c.day.day_key)"
        />
      </svg>

      <div
        v-if="hovered"
        class="pointer-events-none absolute z-20 px-2.5 py-2 rounded-[8px] text-[11px]"
        :style="{
          left: `${tipPos.x}px`,
          top: `${tipPos.y}px`,
          backgroundColor: 'var(--ds-background-100)',
          boxShadow: 'var(--ds-shadow-menu)',
        }"
      >
        <div class="font-mono-num font-medium mb-0.5" style="color: var(--ds-gray-1000)">
          {{ hovered.day_key }}
          <span v-if="hovered.has_estimated" class="ds-pill-est ml-1">~est</span>
        </div>
        <div class="font-mono-num" style="color: var(--ds-gray-900)">
          {{ formatCost(hovered.cost_usd, appState.currency, appState.cnyRate) }} · {{ formatTokens(hovered.total_tokens) }} · {{ hovered.event_count }}
        </div>
      </div>
    </div>

    <!-- Scale legend -->
    <div class="flex items-center justify-end gap-1.5 mt-2 text-[10px]" style="color: var(--ds-gray-700)">
      <span>{{ t('overview.less') }}</span>
      <span v-for="lvl in [0, 1, 2, 3, 4]" :key="lvl" class="w-2.5 h-2.5 rounded-[2px]" :style="{ backgroundColor: `var(--ds-heat-${lvl})` }" />
      <span>{{ t('overview.more') }}</span>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from '@/i18n'
import type { HeatmapDay } from '@/types/api'

export interface ShareTopModel {
  model: string
  sharePct: number
  costFormatted: string
}

const props = defineProps<{
  layout: 'landscape' | 'portrait'
  theme: 'light' | 'dark'
  periodLabel: string
  dateRangeLabel: string
  deviceCount: number
  totalCostFormatted: string
  totalTokensFormatted: string
  cacheHitRate: number
  hasEstimated: boolean
  recentHeatmapDays: HeatmapDay[]
  topModels: ShareTopModel[]
  generatedDate: string
}>()

const { t } = useI18n()

const dims = computed(() =>
  props.layout === 'portrait'
    ? { width: 1080, height: 1350 }
    : { width: 1200, height: 630 },
)

const palette = computed(() =>
  props.theme === 'dark'
    ? {
        canvas: '#000000',
        surface: '#0a0a0a',
        border: 'rgba(255,255,255,0.16)',
        divider: '#262626',
        text: '#ededed',
        muted: '#a1a1a1',
        faint: '#666666',
        accent: '#3291ff',
        amber: '#f5a623',
        heat: ['#161616', '#333333', '#5c5c5c', '#999999', '#ededed'],
      }
    : {
        canvas: '#fafafa',
        surface: '#ffffff',
        border: 'rgba(0,0,0,0.09)',
        divider: '#eaeaea',
        text: '#171717',
        muted: '#666666',
        faint: '#8f8f8f',
        accent: '#0070f3',
        amber: '#d97706',
        heat: ['#f2f2f2', '#d4d4d4', '#a3a3a3', '#525252', '#171717'],
      },
)

// Render last 12 weeks (84 days) as a clean 12 x 7 dot/tile matrix
const miniGrid = computed(() => {
  const slice = props.recentHeatmapDays.slice(-84)
  const padded = new Array<HeatmapDay>(Math.max(0, 84 - slice.length))
    .fill({ day_key: '', cost_usd: 0, total_tokens: 0, event_count: 0, level: 0, has_estimated: false })
    .concat(slice)

  return padded.map((d, idx) => ({
    col: Math.floor(idx / 7),
    row: idx % 7,
    level: Math.max(0, Math.min(4, d.level || 0)),
  }))
})

const fontSans = "'Geist', -apple-system, BlinkMacSystemFont, 'PingFang SC', 'Microsoft YaHei UI', sans-serif"
const fontMono = "'Geist Mono', ui-monospace, SFMono-Regular, Menlo, Consolas, monospace"
</script>

<template>
  <svg
    :width="dims.width"
    :height="dims.height"
    :viewBox="`0 0 ${dims.width} ${dims.height}`"
    xmlns="http://www.w3.org/2000/svg"
    style="display: block; max-width: 100%; height: auto"
  >
    <!-- Canvas background -->
    <rect x="0" y="0" :width="dims.width" :height="dims.height" :fill="palette.canvas" />

    <template v-if="layout === 'landscape'">
      <!-- Outer hairline card (1200 x 630) -->
      <rect
        x="40"
        y="40"
        width="1120"
        height="550"
        rx="16"
        :fill="palette.surface"
        :stroke="palette.border"
        stroke-width="1.5"
      />

      <!-- Top bar -->
      <text x="80" y="96" :fill="palette.text" :font-family="fontSans" font-size="22" font-weight="600">
        {{ t('share.cardHeader') }}
      </text>
      <text x="80" y="124" :fill="palette.muted" :font-family="fontMono" font-size="15">
        {{ periodLabel }} · {{ dateRangeLabel }}
      </text>

      <!-- Devices badge -->
      <rect x="920" y="72" width="200" height="36" rx="8" :fill="palette.canvas" :stroke="palette.border" stroke-width="1" />
      <circle cx="942" cy="90" r="4.5" :fill="palette.accent" />
      <text x="958" y="95" :fill="palette.text" :font-family="fontSans" font-size="14" font-weight="500">
        {{ t('share.devicesCount', { n: deviceCount || 1 }) }}
      </text>

      <line x1="40" y1="152" x2="1160" y2="152" :stroke="palette.divider" stroke-width="1" />

      <!-- KPI Left: Spend -->
      <text x="80" y="196" :fill="palette.muted" :font-family="fontSans" font-size="15" font-weight="500">
        {{ t('overview.totalSpend') }}
      </text>
      <text x="80" y="264" :fill="palette.text" :font-family="fontMono" font-size="64" font-weight="600" letter-spacing="-2">
        {{ totalCostFormatted }}
      </text>

      <!-- KPI Middle: Tokens & Cache -->
      <text x="480" y="196" :fill="palette.muted" :font-family="fontSans" font-size="15" font-weight="500">
        {{ t('overview.totalTokens') }}
      </text>
      <text x="480" y="258" :fill="palette.text" :font-family="fontMono" font-size="48" font-weight="600" letter-spacing="-1.5">
        {{ totalTokensFormatted }}
      </text>
      <text x="480" y="294" :fill="palette.muted" :font-family="fontMono" font-size="15">
        {{ t('overview.cacheEfficiency') }}: {{ cacheHitRate.toFixed(1) }}%
      </text>

      <!-- Mini 12-week heatmap right -->
      <text x="860" y="196" :fill="palette.muted" :font-family="fontSans" font-size="14" font-weight="500">
        {{ t('share.recent12Weeks') }}
      </text>
      <rect
        v-for="(c, idx) in miniGrid"
        :key="idx"
        :x="860 + c.col * 22"
        :y="214 + c.row * 19"
        width="16"
        height="14"
        rx="3"
        :fill="palette.heat[c.level]"
      />

      <line x1="40" y1="364" x2="1160" y2="364" :stroke="palette.divider" stroke-width="1" />

      <!-- Top 3 models -->
      <text x="80" y="404" :fill="palette.muted" :font-family="fontSans" font-size="14" font-weight="500">
        {{ t('share.topModels') }}
      </text>
      <g v-for="(m, idx) in topModels.slice(0, 3)" :key="m.model">
        <text x="80" :y="442 + idx * 36" :fill="palette.text" :font-family="fontMono" font-size="16" font-weight="500">
          {{ m.model }}
        </text>
        <rect x="420" :y="431 + idx * 36" width="460" height="8" rx="4" :fill="palette.heat[0]" />
        <rect
          x="420"
          :y="431 + idx * 36"
          :width="Math.max(12, Math.round((m.sharePct / 100) * 460))"
          height="8"
          rx="4"
          :fill="idx === 0 ? palette.text : idx === 1 ? palette.accent : palette.muted"
        />
        <text x="905" :y="441 + idx * 36" :fill="palette.muted" :font-family="fontMono" font-size="15">
          {{ m.sharePct.toFixed(0) }}%
        </text>
        <text x="1120" :y="441 + idx * 36" text-anchor="end" :fill="palette.text" :font-family="fontMono" font-size="16" font-weight="600">
          {{ m.costFormatted }}
        </text>
      </g>

      <!-- Footer -->
      <text x="80" y="562" :fill="palette.faint" :font-family="fontMono" font-size="13">
        {{ t('share.generatedOn', { date: generatedDate }) }}
      </text>
      <text
        v-if="hasEstimated"
        x="1120"
        y="562"
        text-anchor="end"
        :fill="palette.amber"
        :font-family="fontMono"
        font-size="13"
      >
        {{ t('share.includesEst') }}
      </text>
    </template>

    <template v-else>
      <!-- Portrait layout (1080 x 1350) -->
      <rect
        x="48"
        y="48"
        width="984"
        height="1254"
        rx="20"
        :fill="palette.surface"
        :stroke="palette.border"
        stroke-width="1.5"
      />

      <text x="96" y="120" :fill="palette.text" :font-family="fontSans" font-size="28" font-weight="600">
        {{ t('share.cardHeader') }}
      </text>
      <text x="96" y="158" :fill="palette.muted" :font-family="fontMono" font-size="18">
        {{ periodLabel }} · {{ dateRangeLabel }}
      </text>

      <rect x="96" y="186" width="240" height="42" rx="10" :fill="palette.canvas" :stroke="palette.border" stroke-width="1" />
      <circle cx="122" cy="207" r="5" :fill="palette.accent" />
      <text x="140" y="213" :fill="palette.text" :font-family="fontSans" font-size="16" font-weight="500">
        {{ t('share.devicesCount', { n: deviceCount || 1 }) }}
      </text>

      <line x1="48" y1="264" x2="1032" y2="264" :stroke="palette.divider" stroke-width="1" />

      <text x="96" y="324" :fill="palette.muted" :font-family="fontSans" font-size="18" font-weight="500">
        {{ t('overview.totalSpend') }}
      </text>
      <text x="96" y="410" :fill="palette.text" :font-family="fontMono" font-size="84" font-weight="600" letter-spacing="-3">
        {{ totalCostFormatted }}
      </text>

      <text x="96" y="490" :fill="palette.muted" :font-family="fontSans" font-size="18" font-weight="500">
        {{ t('overview.totalTokens') }}
      </text>
      <text x="96" y="562" :fill="palette.text" :font-family="fontMono" font-size="60" font-weight="600" letter-spacing="-2">
        {{ totalTokensFormatted }}
      </text>

      <text x="600" y="490" :fill="palette.muted" :font-family="fontSans" font-size="18" font-weight="500">
        {{ t('overview.cacheEfficiency') }}
      </text>
      <text x="600" y="562" :fill="palette.text" :font-family="fontMono" font-size="60" font-weight="600" letter-spacing="-2">
        {{ cacheHitRate.toFixed(1) }}%
      </text>

      <line x1="48" y1="620" x2="1032" y2="620" :stroke="palette.divider" stroke-width="1" />

      <!-- 12-week heatmap -->
      <text x="96" y="676" :fill="palette.muted" :font-family="fontSans" font-size="18" font-weight="500">
        {{ t('share.recent12Weeks') }}
      </text>
      <rect
        v-for="(c, idx) in miniGrid"
        :key="idx"
        :x="96 + c.col * 74"
        :y="704 + c.row * 34"
        width="60"
        height="24"
        rx="4"
        :fill="palette.heat[c.level]"
      />

      <line x1="48" y1="980" x2="1032" y2="980" :stroke="palette.divider" stroke-width="1" />

      <text x="96" y="1034" :fill="palette.muted" :font-family="fontSans" font-size="18" font-weight="500">
        {{ t('share.topModels') }}
      </text>
      <g v-for="(m, idx) in topModels.slice(0, 3)" :key="m.model">
        <text x="96" :y="1086 + idx * 54" :fill="palette.text" :font-family="fontMono" font-size="20" font-weight="500">
          {{ m.model }}
        </text>
        <text x="984" :y="1086 + idx * 54" text-anchor="end" :fill="palette.text" :font-family="fontMono" font-size="20" font-weight="600">
          {{ m.costFormatted }} ({{ m.sharePct.toFixed(0) }}%)
        </text>
        <rect x="96" :y="1098 + idx * 54" width="888" height="9" rx="4.5" :fill="palette.heat[0]" />
        <rect
          x="96"
          :y="1098 + idx * 54"
          :width="Math.max(16, Math.round((m.sharePct / 100) * 888))"
          height="9"
          rx="4.5"
          :fill="idx === 0 ? palette.text : idx === 1 ? palette.accent : palette.muted"
        />
      </g>

      <text x="96" y="1268" :fill="palette.faint" :font-family="fontMono" font-size="16">
        {{ t('share.generatedOn', { date: generatedDate }) }}
      </text>
      <text
        v-if="hasEstimated"
        x="984"
        y="1268"
        text-anchor="end"
        :fill="palette.amber"
        :font-family="fontMono"
        font-size="16"
      >
        {{ t('share.includesEst') }}
      </text>
    </template>
  </svg>
</template>

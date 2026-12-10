<script setup lang="ts">
import { appState } from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { ModelSummary } from '@/types/api'
import { formatCost, formatTokens } from '@/utils/format'

const props = defineProps<{
  item: ModelSummary
  maxCost: number
}>()

const { t } = useI18n()

function barPct(): number {
  if (props.maxCost <= 0) return 0
  return Math.max(2, Math.min(100, (props.item.cost_usd / props.maxCost) * 100))
}
</script>

<template>
  <div class="py-2.5 px-3.5" style="border-top: 1px solid var(--ds-gray-400)">
    <div class="flex items-center justify-between gap-3">
      <div class="flex items-center gap-2 min-w-0">
        <span class="font-mono-num text-[12px] font-medium truncate" style="color: var(--ds-gray-1000)">
          {{ item.model }}
        </span>
        <span class="ds-badge">{{ item.provider || 'unknown' }}</span>
        <span v-if="item.has_estimated" class="ds-pill-est">~est</span>
      </div>
      <div class="flex items-center gap-4 shrink-0 text-[12px] font-mono-num">
        <span class="hidden sm:inline" style="color: var(--ds-gray-900)">
          {{ item.request_count }} {{ t('common.requests') }}
        </span>
        <span style="color: var(--ds-gray-900)">{{ formatTokens(item.total_tokens) }}</span>
        <span class="w-12 text-right" style="color: var(--ds-gray-900)">
          {{ item.cache_hit_rate.toFixed(0) }}%
        </span>
        <span class="w-16 text-right font-medium" style="color: var(--ds-gray-1000)">
          {{ formatCost(item.cost_usd, appState.currency, appState.cnyRate) }}
        </span>
      </div>
    </div>

    <div
      class="mt-1.5 h-1 rounded-full overflow-hidden"
      style="background-color: var(--ds-gray-100)"
    >
      <div
        class="h-full rounded-full transition-all duration-200"
        :style="{
          width: `${barPct()}%`,
          backgroundColor: item.has_estimated ? 'var(--ds-status-amber)' : 'var(--ds-gray-1000)',
        }"
      />
    </div>
  </div>
</template>

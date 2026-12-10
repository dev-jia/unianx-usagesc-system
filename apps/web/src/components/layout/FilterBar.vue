<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'
import { appState } from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { PeriodPreset } from '@/types/api'
import { ALL_TOOLS } from '@/utils/format'

const { t } = useI18n()

const periods: Array<{ id: PeriodPreset; key: string }> = [
  { id: 'today', key: 'filter.today' },
  { id: '7d', key: 'filter.days7' },
  { id: '30d', key: 'filter.days30' },
  { id: 'year', key: 'filter.year' },
  { id: 'all', key: 'filter.all' },
]

function selectPeriod(p: PeriodPreset) {
  appState.customDay = null
  appState.period = p
}
</script>

<template>
  <div class="flex flex-wrap items-center justify-between gap-2 py-3">
    <!-- Left: segmented period bar + optional day drilldown pill -->
    <div class="flex flex-wrap items-center gap-2">
      <div
        class="inline-flex items-center p-0.5 rounded-[8px]"
        style="background-color: var(--ds-gray-100); box-shadow: var(--ds-shadow-border)"
        role="group"
      >
        <button
          v-for="p in periods"
          :key="p.id"
          type="button"
          class="h-[26px] px-2.5 rounded-[6px] text-[12px] font-medium border-0 cursor-pointer transition-colors"
          :style="
            !appState.customDay && appState.period === p.id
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
          @click="selectPeriod(p.id)"
        >
          {{ t(p.key) }}
        </button>
      </div>

      <button
        v-if="appState.customDay"
        type="button"
        class="ds-btn h-7 px-2 font-mono-num text-[11px]"
        :title="t('filter.clearDay')"
        @click="appState.customDay = null"
      >
        <span>{{ appState.customDay }}</span>
        <Icon name="x" :size="12" />
      </button>
    </div>

    <!-- Right: Device / Tool filters (currency & ~est moved cleanly into Settings) -->
    <div class="flex flex-wrap items-center gap-1.5">
      <select
        v-model="appState.device"
        class="ds-select max-w-[140px]"
        aria-label="Filter by device"
      >
        <option value="all">{{ t('filter.allDevices', { n: appState.devices.length || 1 }) }}</option>
        <option v-for="d in appState.devices" :key="d.device_id" :value="d.device_id">
          {{ d.device_name }}
        </option>
      </select>

      <select
        v-model="appState.tool"
        class="ds-select max-w-[130px]"
        aria-label="Filter by tool"
      >
        <option value="all">{{ t('filter.allTools') }}</option>
        <option v-for="tl in ALL_TOOLS" :key="tl.id" :value="tl.id">
          {{ tl.label }}
        </option>
      </select>
    </div>
  </div>
</template>

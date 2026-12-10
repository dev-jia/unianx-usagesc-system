<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { useI18n } from '@/i18n'

const props = defineProps<{
  open: boolean
  cnyRate: number
  saving?: boolean
}>()

const emit = defineEmits<{
  close: []
  save: [rate: number]
}>()

const { t } = useI18n()

const DEFAULT_CNY_RATE = 7.25
const draftRate = ref(props.cnyRate || DEFAULT_CNY_RATE)

watch(
  () => [props.open, props.cnyRate] as const,
  ([isOpen, rate]) => {
    if (isOpen) {
      draftRate.value = rate > 0 ? rate : DEFAULT_CNY_RATE
    }
  },
  { immediate: true },
)

const safeRate = computed(() => {
  const n = Number(draftRate.value)
  return Number.isFinite(n) && n > 0 ? n : DEFAULT_CNY_RATE
})

const previewRows = computed(() =>
  [1, 10, 100].map((usd) => ({
    usd: `$${usd.toFixed(2)}`,
    cny: `¥${(usd * safeRate.value).toFixed(2)}`,
  })),
)

function onReset() {
  draftRate.value = DEFAULT_CNY_RATE
}

function onSubmit() {
  emit('save', Number(safeRate.value.toFixed(4)))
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
      class="ds-card w-full max-w-[420px] flex flex-col overflow-hidden"
      style="box-shadow: var(--ds-shadow-menu)"
    >
      <div class="flex items-center justify-between px-4 py-3" style="border-bottom: 1px solid var(--ds-gray-400)">
        <div>
          <h3 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
            {{ t('settings.exchangeModalTitle') }}
          </h3>
          <p class="text-[11px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.exchangeModalDesc') }}
          </p>
        </div>
        <button type="button" class="ds-icon-btn" :aria-label="t('common.close')" @click="emit('close')">
          <Icon name="x" :size="15" />
        </button>
      </div>

      <div class="p-4 space-y-4">
        <div class="space-y-1.5">
          <div class="flex items-center justify-between">
            <label for="exchange-cny-input" class="text-[12px] font-medium" style="color: var(--ds-gray-900)">
              {{ t('settings.cnyRate') }}
            </label>
            <button type="button" class="ds-btn h-6 px-2 text-[11px]" @click="onReset">
              {{ t('settings.resetDefaultRate') }}
            </button>
          </div>

          <div class="flex items-center gap-2">
            <span class="font-mono-num text-[12px]" style="color: var(--ds-gray-900)">1 USD =</span>
            <input
              id="exchange-cny-input"
              v-model.number="draftRate"
              type="number"
              step="0.01"
              min="0.1"
              class="ds-input flex-1 font-mono-num"
            />
            <span class="font-mono-num text-[12px]" style="color: var(--ds-gray-900)">CNY</span>
          </div>
        </div>

        <div class="space-y-1.5">
          <div class="text-[11px] font-medium" style="color: var(--ds-gray-900)">
            {{ t('settings.exchangePreviewTitle') }}
          </div>
          <div class="ds-card overflow-hidden">
            <div
              v-for="(row, idx) in previewRows"
              :key="row.usd"
              class="flex items-center justify-between px-3 py-2 text-[12px] font-mono-num"
              :style="idx > 0 ? 'border-top: 1px solid var(--ds-gray-400)' : ''"
            >
              <span style="color: var(--ds-gray-900)">{{ row.usd }}</span>
              <span class="font-medium" style="color: var(--ds-gray-1000)">{{ row.cny }}</span>
            </div>
          </div>
        </div>
      </div>

      <div class="flex items-center justify-end gap-2 px-4 py-3" style="border-top: 1px solid var(--ds-gray-400)">
        <button type="button" class="ds-btn" @click="emit('close')">
          {{ t('settings.cancel') }}
        </button>
        <button type="button" class="ds-btn ds-btn-primary" :disabled="saving" @click="onSubmit">
          {{ t('settings.saveRate') }}
        </button>
      </div>
    </div>
  </div>
</template>

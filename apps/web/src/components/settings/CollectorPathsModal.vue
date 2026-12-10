<script setup lang="ts">
import { ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { useI18n } from '@/i18n'
import type { CollectorStatus } from '@/types/api'
import { toolLabel } from '@/utils/format'

const props = defineProps<{
  open: boolean
  collector: CollectorStatus | null
  initialPaths: string[]
  isDesktop: boolean
  saving?: boolean
}>()

const emit = defineEmits<{
  close: []
  save: [paths: string[]]
}>()

const { t } = useI18n()

const draftPaths = ref<string[]>([])
const newPath = ref('')

watch(
  () => [props.open, props.initialPaths] as const,
  ([isOpen, paths]) => {
    if (isOpen) {
      draftPaths.value = [...paths]
      newPath.value = ''
    }
  },
  { immediate: true },
)

function addPath(raw?: string) {
  const clean = (raw ?? newPath.value).trim()
  if (!clean) return
  if (!draftPaths.value.includes(clean)) {
    draftPaths.value.push(clean)
  }
  if (raw === undefined) {
    newPath.value = ''
  }
}

async function browseFolder() {
  if (!props.isDesktop || !window.__TAURI_INTERNALS__) return
  try {
    const picked = await window.__TAURI_INTERNALS__.invoke<string | null>('pick_directory')
    if (picked) {
      addPath(picked)
    }
  } catch {
    // cancelled or unavailable
  }
}

function onConfirm() {
  if (newPath.value.trim()) {
    addPath(newPath.value)
    newPath.value = ''
  }
  emit('save', [...draftPaths.value])
}
</script>

<template>
  <div
    v-if="open && collector"
    class="fixed inset-0 z-50 flex items-center justify-center p-4"
    style="background-color: rgba(0, 0, 0, 0.45)"
    role="dialog"
    aria-modal="true"
    @click.self="emit('close')"
  >
    <div
      class="ds-card w-full max-w-[520px] max-h-[88vh] flex flex-col overflow-hidden"
      style="box-shadow: var(--ds-shadow-menu)"
    >
      <div class="flex items-center justify-between px-4 py-3" style="border-bottom: 1px solid var(--ds-gray-400)">
        <div>
          <h3 class="text-[13px] font-semibold m-0" style="color: var(--ds-gray-1000)">
            {{ t('settings.pathsModalTitle', { tool: toolLabel(collector.tool) }) }}
          </h3>
          <p class="text-[11px] m-0 mt-0.5" style="color: var(--ds-gray-900)">
            {{ t('settings.pathsModalDesc') }}
          </p>
        </div>
        <button type="button" class="ds-icon-btn" :aria-label="t('common.close')" @click="emit('close')">
          <Icon name="x" :size="15" />
        </button>
      </div>

      <div class="p-4 space-y-4 overflow-y-auto">
        <!-- Custom Paths List -->
        <div class="space-y-2">
          <div class="text-[12px] font-medium" style="color: var(--ds-gray-1000)">
            {{ t('settings.customPathsLabel') }}
          </div>

          <div
            v-if="draftPaths.length === 0"
            class="px-3 py-2.5 rounded-[8px] text-[12px]"
            style="background-color: var(--ds-background-200); color: var(--ds-gray-700); box-shadow: var(--ds-shadow-border)"
          >
            {{ t('settings.pathsEmpty') }}
          </div>

          <div v-else class="ds-card overflow-hidden">
            <div
              v-for="(p, idx) in draftPaths"
              :key="p + idx"
              class="flex items-center justify-between gap-2 px-3 py-2 text-[11px] font-mono-num"
              :style="idx > 0 ? 'border-top: 1px solid var(--ds-gray-400)' : ''"
            >
              <span class="truncate allow-select" style="color: var(--ds-gray-1000)">{{ p }}</span>
              <button
                type="button"
                class="ds-icon-btn w-6 h-6 shrink-0"
                :aria-label="t('common.remove')"
                @click="draftPaths.splice(idx, 1)"
              >
                <Icon name="trash" :size="13" />
              </button>
            </div>
          </div>

          <!-- Add new path row -->
          <div class="flex items-center gap-1.5 pt-1">
            <input
              v-model="newPath"
              type="text"
              class="ds-input flex-1 font-mono-num text-[11px]"
              :placeholder="t('settings.pathPlaceholder')"
              @keydown.enter.prevent="addPath()"
            />
            <button
              v-if="isDesktop"
              type="button"
              class="ds-btn"
              @click="browseFolder"
            >
              <Icon name="folder" :size="13" />
              <span>{{ t('settings.browseFolder') }}</span>
            </button>
            <button type="button" class="ds-btn" :disabled="!newPath.trim()" @click="addPath()">
              <Icon name="plus" :size="13" />
              <span>{{ t('settings.addPath') }}</span>
            </button>
          </div>
        </div>

        <!-- Read-only Auto-discovered paths -->
        <div
          v-if="collector.discovered_paths && collector.discovered_paths.length > 0"
          class="space-y-1.5 pt-3"
          style="border-top: 1px solid var(--ds-gray-400)"
        >
          <div class="text-[11px] font-medium" style="color: var(--ds-gray-900)">
            {{ t('settings.autoDiscoveredPaths', { n: collector.discovered_paths.length }) }}
          </div>
          <div
            class="max-h-[120px] overflow-y-auto rounded-[8px] px-3 py-2 space-y-1 text-[11px] font-mono-num"
            style="background-color: var(--ds-background-200); box-shadow: var(--ds-shadow-border); color: var(--ds-gray-900)"
          >
            <div v-for="dp in collector.discovered_paths" :key="dp" class="truncate allow-select">
              {{ dp }}
            </div>
          </div>
        </div>
      </div>

      <div class="flex items-center justify-end gap-2 px-4 py-3" style="border-top: 1px solid var(--ds-gray-400)">
        <button type="button" class="ds-btn" @click="emit('close')">
          {{ t('settings.cancel') }}
        </button>
        <button type="button" class="ds-btn ds-btn-primary" :disabled="saving" @click="onConfirm">
          {{ t('settings.saveAndScan') }}
        </button>
      </div>
    </div>
  </div>
</template>

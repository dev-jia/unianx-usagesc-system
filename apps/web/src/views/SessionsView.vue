<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { appState, currentQuery, getActiveAdapter, handleAdapterError } from '@/composables/useAppState'
import { useI18n } from '@/i18n'
import type { SessionDetailResponse, SessionSummary, UsageEvent } from '@/types/api'
import { formatCost, formatFullTime, formatShortTime, formatTokens, toolLabel } from '@/utils/format'

const { t, locale } = useI18n()

const searchInput = ref('')
const debouncedSearch = ref('')
const sortBy = ref<'time' | 'cost' | 'tokens'>('time')
const page = ref(1)
const limit = 20
const sessions = ref<SessionSummary[]>([])
const totalCount = ref(0)
const loading = ref(false)

const expandedHash = ref<string | null>(null)
const detailLoading = ref(false)
const detailCache = reactive<Record<string, SessionDetailResponse>>({})

let searchTimer: ReturnType<typeof setTimeout> | null = null
watch(searchInput, (val) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    debouncedSearch.value = val
    page.value = 1
  }, 240)
})

let reqSeq = 0
async function loadSessions() {
  const mySeq = ++reqSeq
  loading.value = true
  try {
    const res = await getActiveAdapter().getSessions({
      ...currentQuery.value,
      search: debouncedSearch.value,
      sort: sortBy.value,
      page: page.value,
      limit,
    })
    if (mySeq !== reqSeq) return
    sessions.value = res.items
    totalCount.value = res.total_count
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
    debouncedSearch,
    sortBy,
    page,
  ],
  () => {
    void loadSessions()
  },
  { immediate: true },
)

async function toggleSession(hash: string) {
  if (expandedHash.value === hash) {
    expandedHash.value = null
    return
  }
  expandedHash.value = hash
  const cacheKey = `${hash}:${appState.includeEst}`
  if (detailCache[cacheKey]) return
  detailLoading.value = true
  try {
    detailCache[cacheKey] = await getActiveAdapter().getSessionDetail(hash, appState.includeEst)
  } catch (err) {
    handleAdapterError(err)
  } finally {
    detailLoading.value = false
  }
}

function eventTotalTokens(ev: UsageEvent): number {
  return ev.input_tokens + ev.output_tokens + ev.cache_read_tokens + ev.cache_write_tokens + ev.reasoning_tokens
}

function pctWidth(part: number, total: number): string {
  if (total <= 0 || part <= 0) return '0%'
  return `${Math.max(1, (part / total) * 100)}%`
}

const totalPages = computed(() => Math.max(1, Math.ceil(totalCount.value / limit)))
</script>

<template>
  <div class="space-y-3">
    <!-- Search & Sort Bar -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="relative flex-1 min-w-[200px]">
        <span class="absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" style="color: var(--ds-gray-700)">
          <Icon name="search" :size="13" />
        </span>
        <input
          v-model="searchInput"
          type="text"
          class="ds-input w-full pl-7"
          :placeholder="t('sessions.searchPlaceholder')"
        />
      </div>

      <div class="flex items-center gap-2">
        <select v-model="sortBy" class="ds-select" aria-label="Sort sessions" @change="page = 1">
          <option value="time">{{ t('sessions.sortTime') }}</option>
          <option value="cost">{{ t('sessions.sortCost') }}</option>
          <option value="tokens">{{ t('sessions.sortTokens') }}</option>
        </select>
        <span class="text-[11px] font-mono-num" style="color: var(--ds-gray-900)">
          {{ t('sessions.totalCount', { n: totalCount }) }}
        </span>
      </div>
    </div>

    <!-- Sessions Hairline Accordion List -->
    <section class="ds-card overflow-hidden">
      <div
        class="hidden sm:grid grid-cols-[96px_96px_110px_1fr_72px_58px_72px] gap-2 px-3.5 py-2 text-[11px] font-medium"
        style="color: var(--ds-gray-700); border-bottom: 1px solid var(--ds-gray-400)"
      >
        <span>{{ t('sessions.colTime') }}</span>
        <span>{{ t('sessions.colTool') }}</span>
        <span>{{ t('sessions.colProject') }}</span>
        <span>{{ t('sessions.colModel') }}</span>
        <span class="text-right">{{ t('sessions.colTokens') }}</span>
        <span class="text-right">{{ t('sessions.colCache') }}</span>
        <span class="text-right">{{ t('sessions.colCost') }}</span>
      </div>

      <div v-if="loading && sessions.length === 0" class="p-6 text-center text-[12px]" style="color: var(--ds-gray-700)">
        {{ t('common.loading') }}
      </div>
      <div v-else-if="sessions.length === 0" class="p-6 text-center text-[12px]" style="color: var(--ds-gray-700)">
        {{ t('sessions.noSessions') }}
      </div>

      <div
        v-for="(s, idx) in sessions"
        :key="s.session_id_hash"
        :style="idx > 0 ? 'border-top: 1px solid var(--ds-gray-400)' : ''"
      >
        <!-- Summary Row -->
        <button
          type="button"
          class="w-full text-left border-0 cursor-pointer px-3.5 py-2.5 transition-colors block"
          :style="{
            backgroundColor: expandedHash === s.session_id_hash ? 'var(--ds-gray-100)' : 'transparent',
          }"
          @click="toggleSession(s.session_id_hash)"
        >
          <div class="sm:grid sm:grid-cols-[96px_96px_110px_1fr_72px_58px_72px] sm:items-center gap-2 flex flex-wrap items-center justify-between">
            <span class="font-mono-num text-[11px] flex items-center gap-1" style="color: var(--ds-gray-900)">
              <Icon :name="expandedHash === s.session_id_hash ? 'chevron-down' : 'chevron-right'" :size="12" />
              {{ formatShortTime(s.last_seen_ms, locale) }}
            </span>

            <span class="text-[12px] font-medium truncate" style="color: var(--ds-gray-1000)">
              {{ toolLabel(s.tool) }}
            </span>

            <span class="font-mono-num text-[11px] truncate" style="color: var(--ds-gray-900)">
              {{ s.project_tag || '—' }}
            </span>

            <span class="font-mono-num text-[11px] truncate flex items-center gap-1.5" style="color: var(--ds-gray-1000)">
              <span class="truncate">{{ s.primary_model }}</span>
              <span v-if="s.has_estimated" class="ds-pill-est shrink-0">~est</span>
            </span>

            <span class="font-mono-num text-[12px] text-right" style="color: var(--ds-gray-900)">
              {{ formatTokens(s.total_tokens) }}
            </span>

            <span class="font-mono-num text-[12px] text-right" style="color: var(--ds-gray-900)">
              {{ s.cache_hit_rate.toFixed(0) }}%
            </span>

            <span class="font-mono-num text-[12px] font-medium text-right" style="color: var(--ds-gray-1000)">
              {{ formatCost(s.cost_usd, appState.currency, appState.cnyRate) }}
            </span>
          </div>
        </button>

        <!-- Inline Accordion Detail -->
        <div
          v-if="expandedHash === s.session_id_hash"
          class="px-4 py-3"
          style="background-color: var(--ds-background-200); border-top: 1px solid var(--ds-gray-400)"
        >
          <div class="flex flex-wrap items-center justify-between gap-2 mb-2.5 text-[11px]" style="color: var(--ds-gray-900)">
            <span>{{ t('sessions.turnDetail') }}</span>
            <span class="font-mono-num">
              {{ s.device_name || s.device_id }} · {{ t('sessions.turns', { n: s.turn_count }) }} · #{{ s.session_id_hash.slice(0, 8) }}
            </span>
          </div>

          <div
            v-if="detailLoading && !detailCache[`${s.session_id_hash}:${appState.includeEst}`]"
            class="py-3 text-[12px]"
            style="color: var(--ds-gray-700)"
          >
            {{ t('sessions.loadingDetail') }}
          </div>

          <div
            v-else
            class="ds-card overflow-hidden"
          >
            <div
              v-for="(ev, eIdx) in detailCache[`${s.session_id_hash}:${appState.includeEst}`]?.events ?? []"
              :key="ev.external_id + eIdx"
              class="px-3 py-2 text-[11px]"
              :style="eIdx > 0 ? 'border-top: 1px solid var(--ds-gray-400)' : ''"
            >
              <div class="flex flex-wrap items-center justify-between gap-2 mb-1">
                <div class="flex items-center gap-2 font-mono-num">
                  <span style="color: var(--ds-gray-700)">{{ formatFullTime(ev.timestamp_ms, locale) }}</span>
                  <span style="color: var(--ds-gray-1000)">{{ ev.model }}</span>
                  <span v-if="ev.is_estimated" class="ds-pill-est">~est</span>
                </div>
                <div class="flex items-center gap-3 font-mono-num">
                  <span style="color: var(--ds-gray-900)">
                    In {{ formatTokens(ev.input_tokens) }} · Out {{ formatTokens(ev.output_tokens) }} · CR {{ formatTokens(ev.cache_read_tokens) }}
                  </span>
                  <span class="font-medium" style="color: var(--ds-gray-1000)">
                    {{ formatCost(ev.computed_cost_usd, appState.currency, appState.cnyRate) }}
                  </span>
                </div>
              </div>

              <!-- Micro stacked token proportion bar -->
              <div class="h-1 rounded-full overflow-hidden flex" style="background-color: var(--ds-gray-100)">
                <div
                  :style="{
                    width: pctWidth(ev.input_tokens, eventTotalTokens(ev)),
                    backgroundColor: 'var(--ds-gray-1000)',
                  }"
                />
                <div
                  :style="{
                    width: pctWidth(ev.cache_read_tokens, eventTotalTokens(ev)),
                    backgroundColor: 'var(--ds-status-emerald)',
                  }"
                />
                <div
                  :style="{
                    width: pctWidth(ev.cache_write_tokens, eventTotalTokens(ev)),
                    backgroundColor: 'var(--ds-status-amber)',
                  }"
                />
                <div
                  :style="{
                    width: pctWidth(ev.output_tokens + ev.reasoning_tokens, eventTotalTokens(ev)),
                    backgroundColor: 'var(--ds-accent-blue)',
                  }"
                />
              </div>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- Pagination -->
    <div v-if="totalPages > 1" class="flex items-center justify-between pt-1">
      <button type="button" class="ds-btn" :disabled="page <= 1" @click="page--">
        {{ t('sessions.prevPage') }}
      </button>
      <span class="font-mono-num text-[11px]" style="color: var(--ds-gray-900)">
        {{ t('sessions.pageInfo', { page, total: totalPages }) }}
      </span>
      <button type="button" class="ds-btn" :disabled="page >= totalPages" @click="page++">
        {{ t('sessions.nextPage') }}
      </button>
    </div>
  </div>
</template>

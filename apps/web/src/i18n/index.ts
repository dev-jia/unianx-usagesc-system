import { ref } from 'vue'
import type { LocaleCode } from '@/types/api'
import { messages } from './messages'

const STORAGE_KEY = 'usagesc_locale'

function detectInitialLocale(): LocaleCode {
  try {
    const saved = localStorage.getItem(STORAGE_KEY)
    if (saved === 'zh-CN' || saved === 'en-US') {
      return saved
    }
  } catch {
    // ignore storage errors
  }
  if (typeof navigator !== 'undefined' && navigator.language.toLowerCase().startsWith('zh')) {
    return 'zh-CN'
  }
  return 'en-US'
}

const locale = ref<LocaleCode>(detectInitialLocale())

function setLocale(next: LocaleCode) {
  locale.value = next
  try {
    localStorage.setItem(STORAGE_KEY, next)
  } catch {
    // ignore
  }
  if (typeof document !== 'undefined') {
    document.documentElement.lang = next
  }
}

function toggleLocale() {
  setLocale(locale.value === 'zh-CN' ? 'en-US' : 'zh-CN')
}

function resolvePath(obj: unknown, path: string): string {
  const parts = path.split('.')
  let cur: unknown = obj
  for (const part of parts) {
    if (cur && typeof cur === 'object' && part in cur) {
      cur = (cur as Record<string, unknown>)[part]
    } else {
      return path
    }
  }
  return typeof cur === 'string' ? cur : path
}

export function t(key: string, params?: Record<string, string | number>): string {
  let raw = resolvePath(messages[locale.value], key)
  if (raw === key && locale.value !== 'en-US') {
    raw = resolvePath(messages['en-US'], key)
  }
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      raw = raw.replaceAll(`{${k}}`, String(v))
    }
  }
  return raw
}

export function useI18n() {
  return {
    locale,
    setLocale,
    toggleLocale,
    t,
  }
}

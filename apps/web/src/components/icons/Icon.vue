<script setup lang="ts">
import {
  AlertTriangle,
  ArrowLeftRight,
  Check,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Copy,
  Download,
  Folder,
  Globe,
  Monitor,
  Moon,
  Plug,
  Plus,
  Power,
  RefreshCw,
  Search,
  Settings,
  Share,
  Sun,
  Trash2,
  X,
} from 'lucide-vue-next'
import type { Component } from 'vue'

export type IconName =
  | 'refresh'
  | 'globe'
  | 'moon'
  | 'sun'
  | 'settings'
  | 'share'
  | 'chevron-down'
  | 'chevron-right'
  | 'chevron-left'
  | 'search'
  | 'check'
  | 'copy'
  | 'download'
  | 'plus'
  | 'trash'
  | 'x'
  | 'alert'
  | 'plug'
  | 'monitor'
  | 'folder'
  | 'exchange'
  | 'power'

const ICON_MAP: Record<IconName, Component> = {
  refresh: RefreshCw,
  globe: Globe,
  moon: Moon,
  sun: Sun,
  settings: Settings,
  share: Share,
  'chevron-down': ChevronDown,
  'chevron-right': ChevronRight,
  'chevron-left': ChevronLeft,
  search: Search,
  check: Check,
  copy: Copy,
  download: Download,
  plus: Plus,
  trash: Trash2,
  x: X,
  alert: AlertTriangle,
  plug: Plug,
  monitor: Monitor,
  folder: Folder,
  exchange: ArrowLeftRight,
  power: Power,
}

defineProps<{
  name: IconName
  size?: number
  spin?: boolean
}>()
</script>

<template>
  <component
    :is="ICON_MAP[name]"
    :size="size ?? 16"
    :stroke-width="1.65"
    class="shrink-0"
    :class="spin ? 'animate-spin' : ''"
    aria-hidden="true"
  />
</template>

import '@fontsource-variable/geist'
import './styles/tokens.css'

import { createApp } from 'vue'
import App from './App.vue'
import TrayPopoverView from './views/TrayPopoverView.vue'

const isTrayPopover =
  typeof window !== 'undefined' &&
  new URLSearchParams(window.location.search).get('mode') === 'tray-popover'

if (isTrayPopover && typeof document !== 'undefined') {
  document.documentElement.classList.add('tray-popover-mode')
}

createApp(isTrayPopover ? TrayPopoverView : App).mount('#app')

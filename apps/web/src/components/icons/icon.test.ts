import { describe, expect, it } from 'vitest'
import { createApp, h, nextTick } from 'vue'
import Icon, { type IconName } from './Icon.vue'

async function renderIconSvg(name: IconName) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({
    render() {
      return h(Icon, { name })
    },
  })
  app.mount(el)
  await nextTick()
  const html = el.innerHTML
  app.unmount()
  el.remove()
  return html
}

describe('Icon', () => {
  it('renders crisp Lucide icons for settings, share, folder, exchange, and power', async () => {
    const settingsHtml = await renderIconSvg('settings')
    const sunHtml = await renderIconSvg('sun')
    const shareHtml = await renderIconSvg('share')
    const folderHtml = await renderIconSvg('folder')
    const exchangeHtml = await renderIconSvg('exchange')
    const powerHtml = await renderIconSvg('power')

    expect(settingsHtml).not.toBe(sunHtml)
    expect(shareHtml).toContain('viewBox="0 0 24 24"')
    expect(folderHtml).toContain('<svg')
    expect(exchangeHtml).toContain('<svg')
    expect(powerHtml).toContain('<svg')
  })
})

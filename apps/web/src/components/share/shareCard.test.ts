import { describe, expect, it } from 'vitest'
import type { ComponentPublicInstance } from 'vue'
import { createApp, h, nextTick } from 'vue'
import ShareCardSvg from './ShareCardSvg.vue'

type ShareCardProps = Omit<InstanceType<typeof ShareCardSvg>['$props'], keyof ComponentPublicInstance['$props']>

async function mountCard(props: ShareCardProps) {
  const el = document.createElement('div')
  document.body.appendChild(el)
  const app = createApp({
    render() {
      return h(ShareCardSvg, props)
    },
  })
  app.mount(el)
  await nextTick()
  const html = el.innerHTML
  app.unmount()
  el.remove()
  return html
}

describe('ShareCardSvg', () => {
  const baseProps = {
    periodLabel: 'Last 30 days',
    dateRangeLabel: '2026-11-11 — 2026-12-10',
    deviceCount: 3,
    totalCostFormatted: '$27.94',
    totalTokensFormatted: '38.15M',
    cacheHitRate: 91.1,
    hasEstimated: true,
    recentHeatmapDays: [
      { day_key: '2026-12-09', cost_usd: 4.1, total_tokens: 1_000_000, event_count: 10, level: 2, has_estimated: false },
      { day_key: '2026-12-10', cost_usd: 12.2, total_tokens: 4_000_000, event_count: 25, level: 4, has_estimated: true },
    ],
    topModels: [
      { model: 'gemini-3-pro', sharePct: 62, costFormatted: '$17.32' },
      { model: 'minimax-m2.5', sharePct: 24, costFormatted: '$6.70' },
      { model: 'claude-sonnet-4-5', sharePct: 14, costFormatted: '$3.92' },
    ],
    generatedDate: '2026-12-10',
  }

  it('renders 1200x630 landscape and 1080x1350 portrait SVG without device names or paths', async () => {
    const landscape = await mountCard({ ...baseProps, layout: 'landscape', theme: 'light' })
    expect(landscape).toContain('viewBox="0 0 1200 630"')
    expect(landscape).toContain('$27.94')
    expect(landscape).toContain('38.15M')
    expect(landscape).toContain('gemini-3-pro')
    expect(landscape).toContain('includes ~est')
    expect(landscape).not.toContain('win-workstation')
    expect(landscape).not.toContain('C:\\Users')

    const portrait = await mountCard({ ...baseProps, layout: 'portrait', theme: 'dark', hasEstimated: false })
    expect(portrait).toContain('viewBox="0 0 1080 1350"')
    expect(portrait).toContain('91.1%')
    expect(portrait).not.toContain('includes ~est')
  })

  it('applies custom color palette when palette prop is set', async () => {
    const paper = await mountCard({ ...baseProps, layout: 'landscape', theme: 'light', palette: 'paper' })
    expect(paper).toContain('fill="#f5f2eb"')
    expect(paper).toContain('#c96442')
  })
})

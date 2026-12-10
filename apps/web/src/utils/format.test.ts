import { describe, expect, it } from 'vitest'
import { computePeriodRange, formatCost, formatDuration, formatTokens } from './format'

describe('format utilities', () => {
  it('formats USD and CNY costs cleanly including sub-cent amounts', () => {
    expect(formatCost(12.345, 'USD', 7.25)).toBe('$12.35')
    expect(formatCost(10, 'CNY', 7.25)).toBe('¥72.50')
    expect(formatCost(0.0042, 'USD', 7.25)).toBe('$0.0042')
    expect(formatCost(3.2, 'USD', 7.25, true)).toBe('$3.20~')
  })

  it('formats tokens and durations compactly', () => {
    expect(formatTokens(0)).toBe('0')
    expect(formatTokens(842)).toBe('842')
    expect(formatTokens(12_400)).toBe('12.4K')
    expect(formatTokens(38_150_461)).toBe('38.15M')
    expect(formatTokens(1_250_000_000)).toBe('1.25B')

    expect(formatDuration(16198)).toBe('4h 29m')
    expect(formatDuration(900)).toBe('15m')
    expect(formatDuration(20)).toBe('<1m')
  })

  it('computes period ranges and custom day drilldown accurately', () => {
    const fixedNow = new Date(2026, 11, 10, 15, 30, 0, 0)
    const today = computePeriodRange('today', null, fixedNow)
    expect(today.granularity).toBe('hour')
    expect(new Date(today.fromMS).getHours()).toBe(0)

    const d30 = computePeriodRange('30d', null, fixedNow)
    expect(d30.granularity).toBe('day')
    expect(d30.toMS).toBe(fixedNow.getTime())

    const custom = computePeriodRange('30d', '2026-12-08', fixedNow)
    expect(custom.granularity).toBe('hour')
    expect(new Date(custom.fromMS).getDate()).toBe(8)
    expect(new Date(custom.toMS).getHours()).toBe(23)

    const all = computePeriodRange('all', null, fixedNow)
    expect(all.fromMS).toBe(0)
    expect(all.toMS).toBe(fixedNow.getTime())
    expect(all.granularity).toBe('month')
    expect(all.labelKey).toBe('filter.all')
  })
})

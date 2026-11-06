import { describe, expect, it } from 'vitest'
import {
  accountId,
  categoryColor,
  changeText,
  columnScale,
  convertPeriod,
  money,
  moneyAxis,
  moneyShort,
  percentText,
  periodAt,
  periodLabel,
  periodMonths,
  periodStart,
  printTitle,
  readReport,
  reportHref,
  reportQuery,
  segmentPath,
  shiftPeriod,
  stackColumns,
  timeUnitLabel,
} from './finops'

const NOW = Date.UTC(2026, 10, 5, 15) // 5 November 2026

describe('periods', () => {
  it('addresses and labels the period holding a time', () => {
    expect(periodAt('month', NOW)).toBe('2026-11')
    expect(periodAt('quarter', NOW)).toBe('2026-Q4')
    expect(periodAt('year', NOW)).toBe('2026')
    expect(periodLabel('month', '2026-10')).toBe('October 2026')
    expect(periodLabel('quarter', '2026-Q1')).toBe('Q1 2026')
    expect(periodLabel('year', '2025')).toBe('2025')
  })
  it('parses only real addresses', () => {
    expect(periodStart('month', '2026-02')).toBe(Date.UTC(2026, 1, 1))
    expect(periodStart('quarter', '2026-q3')).toBe(Date.UTC(2026, 6, 1))
    expect(periodStart('month', '2026-13')).toBeUndefined()
    expect(periodStart('quarter', '2026-Q5')).toBeUndefined()
    expect(periodStart('year', '26')).toBeUndefined()
  })
  it('steps across year ends', () => {
    expect(shiftPeriod('month', '2026-01', -1)).toBe('2025-12')
    expect(shiftPeriod('quarter', '2026-Q4', 1)).toBe('2027-Q1')
    expect(shiftPeriod('year', '2026', -2)).toBe('2024')
    expect(periodMonths('quarter', '2026-Q4')).toEqual(['2026-10', '2026-12'])
    expect(periodMonths('year', '2025')).toEqual(['2025-01', '2025-12'])
    expect(convertPeriod('month', '2026-08', 'quarter')).toBe('2026-Q3')
    expect(convertPeriod('quarter', '2026-Q3', 'month')).toBe('2026-07')
  })
})

describe('the address', () => {
  it('reads a report, falling back on defaults', () => {
    expect(readReport(new URLSearchParams(''), NOW)).toEqual({ kind: 'month', at: '2026-11', compare: 'previous', by: 'category' })
    expect(readReport(new URLSearchParams('period=quarter&at=2026-q2&compare=year&by=service'), NOW)).toEqual({ kind: 'quarter', at: '2026-Q2', compare: 'year', by: 'service' })
    expect(readReport(new URLSearchParams('period=week&at=nope&by=tag'), NOW)).toEqual({ kind: 'month', at: '2026-11', compare: 'previous', by: 'category' })
    // A month address under quarter is not a quarter: this quarter instead.
    expect(readReport(new URLSearchParams('period=quarter&at=2026-10'), NOW).at).toBe('2026-Q4')
  })
  it('leaves defaults out of the address', () => {
    expect(reportHref({ kind: 'month', at: '2026-11', compare: 'previous', by: 'category' }, NOW)).toBe('#/costs')
    expect(reportHref({ kind: 'year', at: '2025', compare: 'year', by: 'region' }, NOW)).toBe('#/costs?period=year&at=2025&compare=year&by=region')
    expect(reportQuery({ kind: 'quarter', at: '2026-Q4', compare: 'previous', by: 'service' })).toBe('period=quarter&at=2026-Q4&compare=previous')
  })
})

describe('money', () => {
  it('formats amounts', () => {
    expect(money(4812.4)).toBe('$4,812.40')
    expect(money(-5)).toBe('-$5.00')
    expect(money(0)).toBe('$0.00')
    expect(money(0.000036)).toBe('<$0.01')
    expect(money(undefined)).toBe('—')
    expect(money(12.5, 'EUR')).toBe('€12.50')
    expect(moneyShort(58601.18)).toBe('$58,601')
    expect(moneyShort(78.12)).toBe('$78.12')
  })
  it('labels axes compactly', () => {
    expect(moneyAxis(0)).toBe('$0')
    expect(moneyAxis(500)).toBe('$500')
    expect(moneyAxis(1500)).toBe('$1.5K')
    expect(moneyAxis(20000)).toBe('$20K')
    expect(moneyAxis(2.5)).toBe('$2.50')
  })
})

describe('change', () => {
  it('says which way and by how much', () => {
    expect(changeText(88.2, 0.144)).toEqual({ text: '+$88.20 (+14.4%)', direction: 'up', words: 'up 14.4%' })
    expect(changeText(-450.45, -0.132)).toEqual({ text: '−$450.45 (−13.2%)', direction: 'down', words: 'down 13.2%' })
    expect(changeText(5, undefined)).toEqual({ text: '+$5.00', direction: 'up', words: 'up' })
    expect(changeText(0, 0).direction).toBe('flat')
    expect(changeText(undefined, undefined).text).toBe('—')
    expect(percentText(1.2)).toBe('120%')
    expect(percentText(0.003)).toBe('0.3%')
  })
})

describe('charts', () => {
  it('stacks positive values bottom up', () => {
    const cols = stackColumns([[10, 0], [5, 3], [-2, 1]], 2)
    expect(cols[0]).toEqual({ top: 15, segments: [{ series: 0, y0: 0, y1: 10 }, { series: 1, y0: 10, y1: 15 }] })
    expect(cols[1].top).toBe(4)
    expect(cols[1].segments.map((s) => s.series)).toEqual([1, 2])
  })
  it('makes room for budget and forecast marks', () => {
    const cols = stackColumns([[70, 120]], 2)
    expect(columnScale(cols, [90, null, 150]).max).toBeGreaterThanOrEqual(150)
    // The axis always reaches above the tallest mark.
    for (const top of [7643, 8000, 9000, 4.2, 129]) {
      const { max, ticks } = columnScale(stackColumns([[top]], 1), [])
      expect(max).toBeGreaterThanOrEqual(top)
      expect(ticks[ticks.length - 1]).toBe(max)
    }
    expect(columnScale([], []).max).toBe(1)
  })
  it('rounds only the data end', () => {
    expect(segmentPath(0, 20, 10, 50, false)).toBe('M0,50V10H20V50Z')
    expect(segmentPath(0, 20, 10, 50, true)).toContain('Q')
    expect(segmentPath(0, 20, 49, 50, true)).toContain('Q0,49') // radius capped by the height
  })
  it('colours categories by fixed slot, other grey', () => {
    expect(categoryColor('compute')).toBe('var(--cat1)')
    expect(categoryColor('management')).toBe('var(--cat8)')
    expect(categoryColor('other')).toBe('var(--cat-other)')
    expect(categoryColor('nope')).toBe('var(--cat-other)')
  })
})

describe('labels', () => {
  it('names accounts, budgets and printouts', () => {
    expect(accountId('111122223333')).toBe('1111-2222-3333')
    expect(accountId('x')).toBe('x')
    expect(timeUnitLabel('ANNUALLY')).toBe('Yearly')
    expect(timeUnitLabel('MONTHLY')).toBe('Monthly')
    expect(printTitle('October 2026', '111122223333')).toBe('KUnion cost report, October 2026, 1111-2222-3333')
  })
})

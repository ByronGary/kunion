// The cost reports' logic, kept free of React so it is testable: calendar
// periods and their addresses, money and change formatting, category colours,
// stacked-column geometry and the page's address state.

import { niceTicks } from './chartMath'
import type { BudgetState, CompareHow, CostGroup, PeriodKind } from './types'

// ---- Periods ----

/** UTC midnight of the first day of a month. */
function utc(y: number, m0: number): number {
  return Date.UTC(y, m0, 1)
}

/** The address of the period of kind holding t: "2026-10", "2026-Q4" or "2026". */
export function periodAt(kind: PeriodKind, t: number): string {
  const d = new Date(t)
  const y = d.getUTCFullYear()
  if (kind === 'year') return String(y)
  if (kind === 'quarter') return `${y}-Q${Math.floor(d.getUTCMonth() / 3) + 1}`
  return `${y}-${String(d.getUTCMonth() + 1).padStart(2, '0')}`
}

/** The first instant of a period address, or undefined when it is not one. */
export function periodStart(kind: PeriodKind, at: string): number | undefined {
  let m: RegExpMatchArray | null
  if (kind === 'month' && (m = at.match(/^(\d{4})-(\d{2})$/))) {
    const mo = Number(m[2])
    return mo >= 1 && mo <= 12 ? utc(Number(m[1]), mo - 1) : undefined
  }
  if (kind === 'quarter' && (m = at.match(/^(\d{4})-[Qq]([1-4])$/))) return utc(Number(m[1]), (Number(m[2]) - 1) * 3)
  if (kind === 'year' && (m = at.match(/^(\d{4})$/))) return utc(Number(m[1]), 0)
  return undefined
}

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December']
const SHORT = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

/** "October 2026", "Q4 2026", "2026". */
export function periodLabel(kind: PeriodKind, at: string): string {
  const t = periodStart(kind, at)
  if (t === undefined) return at
  const d = new Date(t)
  if (kind === 'year') return String(d.getUTCFullYear())
  if (kind === 'quarter') return `Q${Math.floor(d.getUTCMonth() / 3) + 1} ${d.getUTCFullYear()}`
  return `${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`
}

/** The period n steps after at (n < 0: before). */
export function shiftPeriod(kind: PeriodKind, at: string, n: number): string {
  const t = periodStart(kind, at)
  if (t === undefined) return at
  const d = new Date(t)
  const months = kind === 'year' ? 12 : kind === 'quarter' ? 3 : 1
  return periodAt(kind, utc(d.getUTCFullYear(), d.getUTCMonth() + n * months))
}

/** The months [first, last] a period spans, as "YYYY-MM". */
export function periodMonths(kind: PeriodKind, at: string): [string, string] {
  const t = periodStart(kind, at) ?? Date.now()
  const d = new Date(t)
  const n = kind === 'year' ? 12 : kind === 'quarter' ? 3 : 1
  return [periodAt('month', t), periodAt('month', utc(d.getUTCFullYear(), d.getUTCMonth() + n - 1))]
}

/** "Oct", or "Oct 2026" when withYear; for a month's first instant (ISO or ms). */
export function monthShort(iso: string | number, withYear = false): string {
  const d = new Date(iso)
  return withYear ? `${SHORT[d.getUTCMonth()]} ${d.getUTCFullYear()}` : SHORT[d.getUTCMonth()]
}

/** "5 Oct" for a day's instant. */
export function dayShort(iso: string | number): string {
  const d = new Date(iso)
  return `${d.getUTCDate()} ${SHORT[d.getUTCMonth()]}`
}

/** Converting from the kind of one period to another keeps the time it starts at. */
export function convertPeriod(from: PeriodKind, at: string, to: PeriodKind): string {
  const t = periodStart(from, at)
  return t === undefined ? at : periodAt(to, t)
}

// ---- The page's address ----

export interface ReportState {
  kind: PeriodKind
  at: string
  compare: CompareHow
  by: CostGroup
}

const KINDS: PeriodKind[] = ['month', 'quarter', 'year']

/** The report the address asks for; anything unreadable falls back to this month, compared with the previous one, by category. */
export function readReport(q: URLSearchParams, now: number): ReportState {
  const k = q.get('period') as PeriodKind
  const kind = KINDS.includes(k) ? k : 'month'
  const rawAt = q.get('at') ?? ''
  const at = periodStart(kind, rawAt) !== undefined ? rawAt.toUpperCase().replace(/^(\d{4})-Q/, '$1-Q') : periodAt(kind, now)
  const compare: CompareHow = q.get('compare') === 'year' ? 'year' : 'previous'
  const b = q.get('by')
  const by: CostGroup = b === 'service' || b === 'region' ? b : 'category'
  return { kind, at, compare, by }
}

/** The address of a report; defaults are left out. */
export function reportHref(s: ReportState, now: number): string {
  const p = new URLSearchParams()
  if (s.kind !== 'month') p.set('period', s.kind)
  if (s.at !== periodAt(s.kind, now)) p.set('at', s.at)
  if (s.compare !== 'previous') p.set('compare', s.compare)
  if (s.by !== 'category') p.set('by', s.by)
  const q = p.toString()
  return `#/costs${q ? `?${q}` : ''}`
}

/** The query string the report routes take. */
export function reportQuery(s: ReportState): string {
  return new URLSearchParams({ period: s.kind, at: s.at, compare: s.compare }).toString()
}

// ---- Money ----

const formatters = new Map<string, Intl.NumberFormat>()

function fmt(currency: string, digits: number, compact = false): Intl.NumberFormat {
  const key = `${currency}/${digits}/${compact}`
  let f = formatters.get(key)
  if (!f) {
    try {
      f = new Intl.NumberFormat('en-US', {
        style: 'currency',
        currency: currency || 'USD',
        minimumFractionDigits: compact ? 0 : digits,
        maximumFractionDigits: digits,
        ...(compact ? { notation: 'compact' as const } : {}),
      })
    } catch {
      f = new Intl.NumberFormat('en-US', { minimumFractionDigits: digits, maximumFractionDigits: digits })
    }
    formatters.set(key, f)
  }
  return f
}

/** "$4,812.40"; amounts under a cent show as "<$0.01" rather than $0.00. */
export function money(v: number | null | undefined, currency = 'USD'): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  if (v !== 0 && Math.abs(v) < 0.005) return v < 0 ? `-<${fmt(currency, 2).format(0.01)}` : `<${fmt(currency, 2).format(0.01)}`
  return fmt(currency, 2).format(v)
}

/** Whole units for big amounts ("$58,601"), cents below 1,000. */
export function moneyShort(v: number | null | undefined, currency = 'USD'): string {
  if (v === null || v === undefined || !Number.isFinite(v)) return '—'
  return Math.abs(v) >= 1000 ? fmt(currency, 0).format(v) : money(v, currency)
}

/** Axis labels: "$0", "$500", "$1.5K", "$20K". */
export function moneyAxis(v: number, currency = 'USD'): string {
  if (v === 0) return fmt(currency, 0).format(0)
  if (Math.abs(v) < 1000) return fmt(currency, v % 1 === 0 ? 0 : 2).format(v)
  return fmt(currency, 1, true).format(v)
}

// ---- Change ----

export type Direction = 'up' | 'down' | 'flat'

export interface ChangeText {
  /** "+$88.20 (+14.4%)", or "—" when unknown. */
  text: string
  direction: Direction
  /** "up 14.4%" or "down", for screen readers and the glyph's label. */
  words: string
}

/** How a change reads. Cost going up is the direction to watch, so the glyph says which way, never a colour alone. */
export function changeText(change: number | undefined, pct: number | undefined, currency = 'USD'): ChangeText {
  if (change === undefined || !Number.isFinite(change)) return { text: '—', direction: 'flat', words: 'no comparison' }
  const direction: Direction = Math.abs(change) < 0.005 ? 'flat' : change > 0 ? 'up' : 'down'
  const sign = direction === 'up' ? '+' : direction === 'down' ? '−' : ''
  const amt = `${sign}${money(Math.abs(change), currency)}`
  const p = pct !== undefined && Number.isFinite(pct) ? ` (${sign}${percentText(Math.abs(pct))})` : ''
  const words = direction === 'flat' ? 'no change' : `${direction}${p ? ` ${percentText(Math.abs(pct!))}` : ''}`
  return { text: amt + p, direction, words }
}

/** "14.4%", "0.3%", "120%". */
export function percentText(ratio: number): string {
  const v = ratio * 100
  if (!Number.isFinite(v)) return '—'
  if (v >= 100) return `${Math.round(v)}%`
  return `${v.toFixed(1).replace(/\.0$/, '')}%`
}

export const DIRECTION_GLYPH: Record<Direction, string> = { up: '▲', down: '▼', flat: '●' }

// ---- Budgets ----

export const BUDGET_LABEL: Record<BudgetState, string> = { under: 'Under budget', 'forecast-over': 'Forecast over', over: 'Over budget' }
/** The status glyph a budget state wears (shape plus label, never colour alone). */
export const BUDGET_GLYPH: Record<BudgetState, 'ok' | 'warn' | 'crit'> = { under: 'ok', 'forecast-over': 'warn', over: 'crit' }

/** "Monthly", "Quarterly", "Yearly". */
export function timeUnitLabel(u: string): string {
  switch (u) {
    case 'MONTHLY':
      return 'Monthly'
    case 'QUARTERLY':
      return 'Quarterly'
    case 'ANNUALLY':
      return 'Yearly'
    case 'DAILY':
      return 'Daily'
    default:
      return u.charAt(0) + u.slice(1).toLowerCase()
  }
}

// ---- Category colours ----

/**
 * The categorical slot of each category, in the category table's order
 * (validated as a set: adjacent pairs clear the colour-blind and normal-vision
 * floors in both themes). Other is neutral grey. Tax is not stacked: it is in
 * the net total with credits and refunds.
 */
const CATEGORY_SLOT: Record<string, number> = {
  compute: 1,
  database: 2,
  storage: 3,
  networking: 4,
  containers: 5,
  ai: 6,
  analytics: 7,
  management: 8,
}

/** The CSS colour of a category's marks. */
export function categoryColor(key: string): string {
  const slot = CATEGORY_SLOT[key]
  return slot ? `var(--cat${slot})` : 'var(--cat-other)'
}

/** Whether a series is stacked in the charts (tax is a separate line). */
export function stacked(key: string): boolean {
  return key !== 'tax'
}

// ---- Stacked columns ----

export interface Segment {
  series: number
  /** Bottom and top, in value units, from the baseline. */
  y0: number
  y1: number
}

export interface Column {
  segments: Segment[]
  /** The stack's top (gross). */
  top: number
}

/**
 * Stacks series (each one value per bucket) into columns, bottom up in series
 * order. Negative values (offsets such as Savings Plans negation) are not
 * stacked: they reach the net total, which is drawn as its own mark.
 */
export function stackColumns(series: readonly (readonly number[])[], buckets: number): Column[] {
  const out: Column[] = []
  for (let i = 0; i < buckets; i++) {
    let y = 0
    const segments: Segment[] = []
    series.forEach((vals, s) => {
      const v = vals[i] ?? 0
      if (!(v > 0)) return
      segments.push({ series: s, y0: y, y1: y + v })
      y += v
    })
    out.push({ segments, top: y })
  }
  return out
}

/** The value axis for columns, with room for budget, forecast and net marks. */
export function columnScale(cols: Column[], extras: readonly (number | null | undefined)[]): { max: number; ticks: number[] } {
  let max = 0
  for (const c of cols) max = Math.max(max, c.top)
  for (const e of extras) if (e !== null && e !== undefined && Number.isFinite(e)) max = Math.max(max, e)
  const ticks = niceTicks(max > 0 ? max : 1)
  // niceTicks stops at the last tick under max: add one above it.
  const step = ticks.length > 1 ? ticks[1] - ticks[0] : max || 1
  while (ticks[ticks.length - 1] < max - 1e-9) ticks.push(ticks[ticks.length - 1] + step)
  return { max: ticks[ticks.length - 1] || 1, ticks }
}

/** The SVG path of a column segment: 4px rounded data end on top, square at the baseline (or at the segment below). */
export function segmentPath(x: number, w: number, yTop: number, yBottom: number, roundTop: boolean): string {
  const h = Math.max(0, yBottom - yTop)
  const r = roundTop ? Math.min(4, w / 2, h) : 0
  if (r <= 0) return `M${x},${yBottom}V${yTop}H${x + w}V${yBottom}Z`
  return `M${x},${yBottom}V${yTop + r}Q${x},${yTop} ${x + r},${yTop}H${x + w - r}Q${x + w},${yTop} ${x + w},${yTop + r}V${yBottom}Z`
}

// ---- Breakdown ----

/** A breakdown row's share as a width percentage for its bar. */
export function shareWidth(share: number): string {
  if (!(share > 0)) return '0%'
  return `${Math.max(0.5, Math.min(100, share * 100)).toFixed(1)}%`
}

/** What to call a grouping's rows. */
export const GROUP_NOUN: Record<CostGroup, string> = { category: 'Category', service: 'Service', region: 'Region' }

/** Twelve digits as AWS prints them: "1111-2222-3333". */
export function accountId(id: string): string {
  return /^\d{12}$/.test(id) ? `${id.slice(0, 4)}-${id.slice(4, 8)}-${id.slice(8)}` : id
}

/** The title a saved PDF takes: "KUnion cost report, October 2026, 1111-2222-3333". */
export function printTitle(label: string, account: string | undefined): string {
  return `KUnion cost report, ${label}${account ? `, ${accountId(account)}` : ''}`
}

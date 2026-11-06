import { useId, useState, type KeyboardEvent } from 'react'
import { columnScale, money, moneyAxis, segmentPath, stackColumns } from '../finops'
import { useWidth } from './TimeChart'

export interface CostSeries {
  key: string
  label: string
  values: number[]
  /** A CSS colour (a category's var(--catN)). */
  color: string
}

interface Props {
  title: string
  /** One bucket per column: a month's or a day's first instant (ISO). */
  buckets: string[]
  /** The axis label under column i (empty to skip it). */
  axisLabel: (iso: string, i: number) => string
  /** The tooltip's and the table's name for column i. */
  bucketName: (iso: string, i: number) => string
  series: CostSeries[]
  /** Net total per column (after credits, refunds and tax); null: not read. */
  net?: (number | null)[]
  /** Forecast still to come, drawn as a dashed outline above the stack. */
  forecast?: (number | null)[]
  /** A budget limit per column, drawn as a step across the column's band. */
  budget?: (number | null)[]
  budgetName?: string
  currency: string
  /** The column of the period the page shows. */
  selected?: number
  /** Choosing a column (click or Enter). */
  onPick?: (i: number) => void
  pickHint?: string
  height?: number
  note?: string
}

const M = { left: 58, right: 12, top: 14, bottom: 26 }
const GAP = 2 // surface gap between stacked segments

/**
 * Stacked columns of cost per month or day: one segment per category,
 * the net total as a ringed dot, the budget as a step and the forecast as a
 * dashed outline. Every column is one hit target whose tooltip lists every
 * series; arrow keys move between columns. The data table is a toggle on
 * screen and always printed.
 */
export function CostColumns(p: Props) {
  const [wrap, w] = useWidth(720, 300)
  const [hover, setHover] = useState<number | null>(null)
  const [table, setTable] = useState(false)
  const hintId = useId()
  const height = p.height ?? 240
  const n = p.buckets.length
  const cols = stackColumns(
    p.series.map((s) => s.values),
    n,
  )
  const tops = cols.map((c, i) => c.top + (p.forecast?.[i] ?? 0))
  const { max, ticks } = columnScale(cols, [...tops, ...(p.budget ?? []), ...(p.net ?? [])])
  const plotW = Math.max(1, w - M.left - M.right)
  const plotH = Math.max(1, height - M.top - M.bottom)
  const band = plotW / Math.max(1, n)
  const colW = Math.max(3, Math.min(24, band * 0.62))
  const xOf = (i: number) => M.left + i * band + (band - colW) / 2
  const yOf = (v: number) => M.top + plotH * (1 - Math.max(0, v) / max)
  const base = yOf(0)
  const labelEvery = Math.max(1, Math.ceil(n / Math.max(1, Math.floor(plotW / 44))))

  const onKey = (e: KeyboardEvent<SVGSVGElement>) => {
    if (n === 0) return
    const cur = hover ?? p.selected ?? n - 1
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      e.preventDefault()
      setHover(Math.min(n - 1, Math.max(0, cur + (e.key === 'ArrowRight' ? 1 : -1))))
    } else if (e.key === 'Home' || e.key === 'End') {
      e.preventDefault()
      setHover(e.key === 'Home' ? 0 : n - 1)
    } else if ((e.key === 'Enter' || e.key === ' ') && p.onPick && hover !== null) {
      e.preventDefault()
      p.onPick(hover)
    } else if (e.key === 'Escape') {
      setHover(null)
    }
  }

  const hasForecast = (p.forecast ?? []).some((v) => v !== null && v !== undefined && v > 0)
  const hasBudget = (p.budget ?? []).some((v) => v !== null && v !== undefined)
  const hasNet = (p.net ?? []).some((v) => v !== null && v !== undefined)

  const legend = (
    <ul className="chart-legend">
      {p.series.map((s) => (
        <li key={s.key}>
          <svg width="12" height="12" aria-hidden="true">
            <rect x="0" y="0" width="12" height="12" rx="2" style={{ fill: s.color }} />
          </svg>
          <span>{s.label}</span>
        </li>
      ))}
      {hasNet && (
        <li>
          <svg width="12" height="12" aria-hidden="true">
            <circle className="cost-net" cx="6" cy="6" r="4" />
          </svg>
          <span>Net total, where credits, refunds or tax change it</span>
        </li>
      )}
      {hasBudget && (
        <li>
          <svg width="22" height="8" aria-hidden="true">
            <line className="cost-budget" x1="1" x2="21" y1="4" y2="4" />
          </svg>
          <span>{p.budgetName ? `Budget: ${p.budgetName}` : 'Budget'}</span>
        </li>
      )}
      {hasForecast && (
        <li>
          <svg width="12" height="12" aria-hidden="true">
            <rect className="cost-forecast" x="1" y="1" width="10" height="10" rx="2" />
          </svg>
          <span>Forecast, still to come</span>
        </li>
      )}
    </ul>
  )

  const dataTable = (
    <div className="table-wrap chart-table">
      <table className="cost-data">
        <caption className="sr-only">{p.title}</caption>
        <thead>
          <tr>
            <th scope="col">Period</th>
            {p.series.map((s) => (
              <th key={s.key} scope="col" className="num">
                {s.label}
              </th>
            ))}
            {hasNet && (
              <th scope="col" className="num">
                Net total
              </th>
            )}
            {hasForecast && (
              <th scope="col" className="num">
                Forecast to come
              </th>
            )}
            {hasBudget && (
              <th scope="col" className="num">
                Budget
              </th>
            )}
          </tr>
        </thead>
        <tbody>
          {p.buckets.map((b, i) => (
            <tr key={b}>
              <th scope="row">{p.bucketName(b, i)}</th>
              {p.series.map((s) => (
                <td key={s.key} className="num">
                  {money(s.values[i] ?? 0, p.currency)}
                </td>
              ))}
              {hasNet && <td className="num">{p.net?.[i] === null || p.net?.[i] === undefined ? 'not read' : money(p.net[i], p.currency)}</td>}
              {hasForecast && <td className="num">{p.forecast?.[i] ? money(p.forecast[i], p.currency) : ''}</td>}
              {hasBudget && <td className="num">{p.budget?.[i] ? money(p.budget[i], p.currency) : ''}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )

  const at = hover
  // The tooltip sits beside the column, on the side with room.
  const tipX = at === null ? 0 : xOf(at) + colW / 2
  const tipStyle = tipX < w / 2 ? { left: tipX + 14, top: 0 } : { right: w - tipX + 14, top: 0 }
  return (
    <div className="chart cost-chart" ref={wrap}>
      <div className="chart-bar">
        <span className="chart-title">{p.title}</span>
        <button type="button" className="linklike no-print" onClick={() => setTable((t) => !t)} aria-pressed={table}>
          {table ? 'Show chart' : 'Show data'}
        </button>
      </div>
      {legend}
      {!table && (
        <div className="chart-plot">
          <svg
            viewBox={`0 0 ${w} ${height}`}
            width={w}
            height={height}
            role="img"
            aria-label={`${p.title}. ${p.pickHint ?? ''}`}
            aria-describedby={hintId}
            tabIndex={0}
            onKeyDown={onKey}
            onBlur={() => setHover(null)}
            onPointerLeave={() => setHover(null)}
          >
            {ticks.map((t) => (
              <g key={t}>
                <line className="grid" x1={M.left} x2={w - M.right} y1={yOf(t)} y2={yOf(t)} />
                <text className="axis" x={M.left - 8} y={yOf(t) + 4} textAnchor="end">
                  {moneyAxis(t, p.currency)}
                </text>
              </g>
            ))}
            {p.selected !== undefined && p.selected >= 0 && p.selected < n && (
              <rect className="cost-selected" x={M.left + p.selected * band} y={M.top} width={band} height={plotH} />
            )}
            {cols.map((c, i) => (
              <g key={p.buckets[i]} className={hover === i ? 'cost-col hover' : 'cost-col'}>
                {c.segments.map((s, k) => {
                  const yTop = yOf(s.y1)
                  const yBottom = yOf(s.y0) - (k > 0 ? GAP : 0)
                  if (yBottom - yTop < 0.5) return null
                  return <path key={s.series} d={segmentPath(xOf(i), colW, yTop, yBottom, k === c.segments.length - 1)} style={{ fill: p.series[s.series].color }} />
                })}
                {(p.forecast?.[i] ?? 0) > 0 && (
                  <path
                    className="cost-forecast"
                    d={segmentPath(xOf(i) + 0.75, colW - 1.5, yOf(c.top + (p.forecast![i] ?? 0)) + 0.75, yOf(c.top) - (c.segments.length ? GAP : 0), true)}
                  />
                )}
                {p.budget?.[i] !== null && p.budget?.[i] !== undefined && (
                  <line className="cost-budget" x1={M.left + i * band + 1} x2={M.left + (i + 1) * band - 1} y1={yOf(p.budget[i]!)} y2={yOf(p.budget[i]!)} />
                )}
                {/* The net mark where credits, refunds or tax move it off the stack's top. */}
                {p.net?.[i] !== null && p.net?.[i] !== undefined && Math.abs(yOf(p.net[i]!) - yOf(c.top)) >= 3 && (
                  <circle className="cost-net" cx={xOf(i) + colW / 2} cy={yOf(p.net[i]!)} r={4} />
                )}
              </g>
            ))}
            <line className="cost-base" x1={M.left} x2={w - M.right} y1={base} y2={base} />
            {p.buckets.map((b, i) =>
              i % labelEvery === 0 || i === n - 1 ? (
                <text key={b} className="axis" x={xOf(i) + colW / 2} y={height - 8} textAnchor="middle">
                  {p.axisLabel(b, i)}
                </text>
              ) : null,
            )}
            {p.buckets.map((b, i) => (
              <rect
                key={b}
                className="cost-hit"
                x={M.left + i * band}
                y={M.top}
                width={band}
                height={plotH + M.bottom}
                onPointerEnter={() => setHover(i)}
                onPointerMove={() => hover !== i && setHover(i)}
                onClick={p.onPick ? () => p.onPick!(i) : undefined}
                style={p.onPick ? { cursor: 'pointer' } : undefined}
              />
            ))}
          </svg>
          <span id={hintId} className="sr-only">
            Arrow keys move between columns{p.onPick ? '; Enter opens one' : ''}. Show data lists every value.
          </span>
          {at !== null && (
            <div className="tip cost-tip" style={tipStyle} role="status">
              <span>{p.bucketName(p.buckets[at], at)}</span>
              <strong>{p.net?.[at] === null || p.net?.[at] === undefined ? (p.net ? 'not read' : money(cols[at].top, p.currency)) : money(p.net[at], p.currency)}</strong>
              {p.series
                .map((s) => ({ s, v: s.values[at] ?? 0 }))
                .filter(({ v }) => Math.abs(v) >= 0.005)
                .reverse()
                .map(({ s, v }) => (
                  <span key={s.key} className="tip-row">
                    <span className="tip-key">
                      <svg width="14" height="4" aria-hidden="true">
                        <line x1="0" x2="14" y1="2" y2="2" style={{ stroke: s.color }} strokeWidth="3" />
                      </svg>
                      {s.label}
                    </span>
                    <strong>{money(v, p.currency)}</strong>
                  </span>
                ))}
              {(p.forecast?.[at] ?? 0) > 0 && (
                <span className="tip-row">
                  <span>Forecast to come</span> <strong>{money(p.forecast![at], p.currency)}</strong>
                </span>
              )}
              {p.budget?.[at] !== null && p.budget?.[at] !== undefined && (
                <span className="tip-row">
                  <span>Budget</span> <strong>{money(p.budget[at], p.currency)}</strong>
                </span>
              )}
            </div>
          )}
        </div>
      )}
      {table ? dataTable : <div className="print-only">{dataTable}</div>}
      {p.note && <p className="chart-note">{p.note}</p>}
    </div>
  )
}

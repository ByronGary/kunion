import { useEffect, useState, type ReactNode } from 'react'
import { ApiError } from '../api'
import { CostColumns, type CostSeries } from '../components/CostColumns'
import { Async, Empty, GlyphShape, PageHead, Segmented } from '../components/ui'
import { ago, formatDateTime } from '../format'
import {
  accountId,
  BUDGET_GLYPH,
  BUDGET_LABEL,
  categoryColor,
  changeText,
  convertPeriod,
  dayShort,
  DIRECTION_GLYPH,
  GROUP_NOUN,
  money,
  moneyShort,
  monthShort,
  percentText,
  periodAt,
  periodLabel,
  periodMonths,
  printTitle,
  readReport,
  reportHref,
  reportQuery,
  shareWidth,
  shiftPeriod,
  stacked,
  timeUnitLabel,
  type ReportState,
} from '../finops'
import type { Route } from '../router'
import type {
  CompareHow,
  CostGroup,
  FinOpsBreakdown,
  FinOpsBudgets,
  FinOpsBudgetStatus,
  FinOpsDaily,
  FinOpsItem,
  FinOpsPeriod,
  FinOpsSources,
  FinOpsSummary,
  FinOpsTrend,
  PeriodKind,
} from '../types'
import { useApi, type ApiState } from '../useApi'

const KIND_OPTIONS: { value: PeriodKind; label: string }[] = [
  { value: 'month', label: 'Month' },
  { value: 'quarter', label: 'Quarter' },
  { value: 'year', label: 'Year' },
]

const GROUP_OPTIONS: { value: CostGroup; label: string }[] = [
  { value: 'category', label: 'Category' },
  { value: 'service', label: 'Service' },
  { value: 'region', label: 'Region' },
]

function go(s: ReportState) {
  window.location.hash = reportHref(s, Date.now())
}

/**
 * The months the trend shows: 13 to a month (the same month last year
 * included), 15 to a quarter's last month (5 quarters), and a year with the
 * year before.
 */
function trendRange(s: ReportState): [string, string] {
  const [first, last] = periodMonths(s.kind, s.at)
  if (s.kind === 'year') return [shiftPeriod('month', first, -12), last]
  return [shiftPeriod('month', last, s.kind === 'quarter' ? -14 : -12), last]
}

/**
 * Reports: the cloud account's cost by calendar month, quarter or year, with
 * the trend, where it went, what changed, budgets and daily detail. Export PDF
 * prints the same page laid out for paper.
 */
export function Costs({ route }: { route: Route }) {
  const s = readReport(route.query, Date.now())
  const q = reportQuery(s)
  const summary = useApi<FinOpsSummary>(`/api/v1/finops/summary?${q}`)
  const breakdown = useApi<FinOpsBreakdown>(`/api/v1/finops/breakdown?${q}&by=${s.by}`)
  const [from, to] = trendRange(s)
  const trend = useApi<FinOpsTrend>(`/api/v1/finops/trend?from=${from}&to=${to}&by=category`)
  const daily = useApi<FinOpsDaily>(s.kind === 'month' ? `/api/v1/finops/daily?month=${s.at}&by=category` : null)
  const budgets = useApi<FinOpsBudgets>('/api/v1/finops/budgets')
  const sources = useApi<FinOpsSources>('/api/v1/finops/sources', 60_000)

  const label = periodLabel(s.kind, s.at)
  const account = summary.data?.meta.account ?? sources.data?.identity?.account
  usePrintTitle(printTitle(label, account))

  const notReady = summary.error instanceof ApiError && summary.error.status === 503
  const lede = account ? (
    <>
      AWS account <span className="id">{accountId(account)}</span>, unblended cost
      {summary.data?.meta.lastRefresh && <>, read {ago(summary.data.meta.lastRefresh)}</>}.
    </>
  ) : (
    'The cloud account’s cost, unblended.'
  )

  return (
    <div className="costs">
      <PageHead title="Reports" lede={lede}>
        <button type="button" className="btn no-print" onClick={() => window.print()} disabled={!summary.data}>
          Export PDF
        </button>
      </PageHead>
      <p className="print-only print-cover">
        KUnion cost report · {label} · {account ? `AWS account ${accountId(account)}` : 'AWS account'} · generated {formatDateTime(Date.now())}
        {summary.data?.meta.through && <> · data through {dayShort(new Date(Date.parse(summary.data.meta.through) - 86_400_000).toISOString())}</>}
      </p>
      <PeriodBar s={s} label={label} />
      {notReady ? (
        <NotReady sources={sources} message={summary.error!.message} />
      ) : (
        <>
          <Async state={summary} what="the summary">
            {(d) => <SummaryTiles d={d} />}
          </Async>
          <section className="report-section" aria-labelledby="cost-trend">
            <h2 id="cost-trend">Spend by month</h2>
            <Async state={trend} what="the trend">
              {(t) => <Trend t={t} s={s} />}
            </Async>
          </section>
          <section className="report-section" aria-labelledby="cost-breakdown">
            <div className="section-head">
              <h2 id="cost-breakdown">Where it went</h2>
              <Segmented label="Group by" value={s.by} options={GROUP_OPTIONS} onChange={(by) => go({ ...s, by })} />
            </div>
            <Async state={breakdown} what="the breakdown">
              {(b) => <Breakdown b={b} />}
            </Async>
          </section>
          <section className="report-section" aria-labelledby="cost-movers">
            <h2 id="cost-movers">Biggest changes</h2>
            <Async state={breakdown} what="the changes">
              {(b) => <Movers b={b} />}
            </Async>
          </section>
          <section className="report-section" aria-labelledby="cost-budgets">
            <h2 id="cost-budgets">Budgets</h2>
            <Async state={budgets} what="the budgets">
              {(b) => <Budgets b={b} warning={sources.data?.state.warnings?.find((w) => w.startsWith('budgets:'))} />}
            </Async>
          </section>
          <section className="report-section" aria-labelledby="cost-daily">
            <h2 id="cost-daily">Daily detail</h2>
            {s.kind === 'month' ? (
              <Async state={daily} what="the daily detail">
                {(d) => <Daily d={d} />}
              </Async>
            ) : (
              <p className="muted">
                Daily detail is shown for one month at a time:{' '}
                <a href={reportHref({ ...s, kind: 'month', at: convertPeriod(s.kind, s.at, 'month') }, Date.now())}>open {periodLabel('month', convertPeriod(s.kind, s.at, 'month'))}</a>.
              </p>
            )}
          </section>
        </>
      )}
      <SourceNote sources={sources} />
    </div>
  )
}

/** While the page is open, a saved PDF is named after the report. */
function usePrintTitle(title: string) {
  useEffect(() => {
    const before = () => {
      const prev = document.title
      document.title = title
      const after = () => {
        document.title = prev
        window.removeEventListener('afterprint', after)
      }
      window.addEventListener('afterprint', after)
    }
    window.addEventListener('beforeprint', before)
    return () => window.removeEventListener('beforeprint', before)
  }, [title])
}

function PeriodBar({ s, label }: { s: ReportState; label: string }) {
  const now = Date.now()
  const current = periodAt(s.kind, now)
  const atEnd = s.at >= current
  const compareOptions: { value: CompareHow; label: string }[] = [
    { value: 'previous', label: `Previous ${s.kind}` },
    { value: 'year', label: s.kind === 'year' ? 'Year before' : `Same ${s.kind} last year` },
  ]
  return (
    <div className="period-bar no-print" role="toolbar" aria-label="Report period">
      <Segmented label="Period length" value={s.kind} options={KIND_OPTIONS} onChange={(kind) => go({ ...s, kind, at: convertPeriod(s.kind, s.at, kind) })} />
      <div className="period-step">
        <button type="button" className="icon-btn" aria-label={`Previous ${s.kind}`} onClick={() => go({ ...s, at: shiftPeriod(s.kind, s.at, -1) })}>
          ‹
        </button>
        <span className="period-label" aria-live="polite">
          {label}
        </span>
        <button type="button" className="icon-btn" aria-label={`Next ${s.kind}`} disabled={atEnd} onClick={() => go({ ...s, at: shiftPeriod(s.kind, s.at, 1) })}>
          ›
        </button>
        {s.at !== current && (
          <button type="button" className="linklike" onClick={() => go({ ...s, at: current })}>
            This {s.kind}
          </button>
        )}
      </div>
      <label className="compare-pick">
        <span>Compare with</span>
        <select value={s.compare} onChange={(e) => go({ ...s, compare: e.target.value as CompareHow })}>
          {compareOptions.map((o) => (
            <option key={o.value} value={o.value}>
              {o.label}
            </option>
          ))}
        </select>
      </label>
    </div>
  )
}

/** What a period's amounts cover: to date, partly read, or not read. */
function coverage(p: FinOpsPeriod, days?: number): string | undefined {
  if (p.noData) return 'not read: before the history KUnion has'
  if (p.current) return days ? `to date (${days} ${days === 1 ? 'day' : 'days'})` : 'to date'
  if (p.partial) return 'partly read: the history starts within it'
  return undefined
}

function Change({ change, pct, currency }: { change?: number; pct?: number; currency: string }) {
  const c = changeText(change, pct, currency)
  return (
    <span className={`cost-change dir-${c.direction}`}>
      <span aria-hidden="true">{DIRECTION_GLYPH[c.direction]}</span> {c.text}
      <span className="sr-only">, {c.words}</span>
    </span>
  )
}

function SummaryTiles({ d }: { d: FinOpsSummary }) {
  const cur = d.currency
  const cover = coverage(d.period, d.days)
  const budget = d.budgets.find((b) => !b.filtered) ?? d.budgets[0]
  return (
    <div className="cost-tiles">
      <div className="tile">
        <span className="tile-title">Spend, {d.period.label}</span>
        <p className="tile-total">{d.period.noData ? '—' : moneyShort(d.total, cur)}</p>
        {cover && <span className="muted small">{cover}</span>}
        <ul className="tile-lines">
          {d.lines.credits !== 0 && <li>Credits {money(d.lines.credits, cur)}</li>}
          {d.lines.refunds !== 0 && <li>Refunds {money(d.lines.refunds, cur)}</li>}
          {d.lines.tax !== 0 && <li>Tax {money(d.lines.tax, cur)}</li>}
        </ul>
      </div>
      <div className="tile">
        <span className="tile-title">Compared with {d.compare.label}</span>
        {d.compareTotal === undefined ? (
          <p className="muted">{d.compare.label} was not read: KUnion’s history starts later.</p>
        ) : d.compare.partial && d.change === undefined ? (
          <p className="muted small">
            {d.compare.label} was read only in part ({moneyShort(d.compareTotal, cur)} from {d.meta.from ? monthShort(d.meta.from, true) : 'the start of the history'}), so there is no like-for-like change.
          </p>
        ) : d.period.current && d.compareToDate !== undefined ? (
          <>
            <p className="tile-total tile-change">
              <Change change={d.changeToDate} pct={d.changeToDatePct} currency={cur} />
            </p>
            <span className="muted small">
              Against its first {d.days} {d.days === 1 ? 'day' : 'days'}: {moneyShort(d.compareToDate, cur)}. {d.compare.label} came to {moneyShort(d.compareTotal, cur)} in all.
            </span>
          </>
        ) : (
          <>
            <p className="tile-total tile-change">
              <Change change={d.change} pct={d.changePct} currency={cur} />
            </p>
            <span className="muted small">
              {d.compare.label}: {moneyShort(d.compareTotal, cur)}
              {d.compare.partial ? ', partly read' : ''}
            </span>
          </>
        )}
      </div>
      {d.period.current && (
        <div className="tile">
          <span className="tile-title">Forecast for {d.period.label}</span>
          {d.forecast ? (
            <>
              <p className="tile-total">{moneyShort(d.forecast.total, cur)}</p>
              <span className="muted small">
                {money(d.forecast.remaining, cur)} still to come; likely {moneyShort(d.forecast.low, cur)} to {moneyShort(d.forecast.high, cur)}
              </span>
            </>
          ) : (
            <p className="muted">No forecast yet: the provider needs more history.</p>
          )}
        </div>
      )}
      {budget ? <BudgetTile b={budget} currency={cur} more={d.budgets.length - 1} /> : <NoBudgetTile kind={d.period.kind} />}
    </div>
  )
}

function BudgetGlyph({ state }: { state: FinOpsBudgetStatus['state'] }) {
  return (
    <span className={`glyph glyph-${BUDGET_GLYPH[state]}`}>
      <svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
        <GlyphShape status={BUDGET_GLYPH[state]} />
      </svg>
      <span>{BUDGET_LABEL[state]}</span>
    </span>
  )
}

function Meter({ used }: { used: number }) {
  const pct = Math.max(0, Math.min(1, used))
  return (
    <span className={`meter${used > 1 ? ' over' : used > 0.85 ? ' near' : ''}`} aria-hidden="true">
      <span style={{ width: `${(pct * 100).toFixed(1)}%` }} />
    </span>
  )
}

function BudgetTile({ b, currency, more }: { b: FinOpsBudgetStatus; currency: string; more: number }) {
  return (
    <div className="tile">
      <span className="tile-title">
        Budget: {b.name}
        {b.filtered ? ' (part of the account)' : ''}
      </span>
      <BudgetGlyph state={b.state} />
      <span>
        {moneyShort(b.actual, currency)} of {moneyShort(b.limit, currency)} ({percentText(b.used)})
      </span>
      <Meter used={b.used} />
      {b.forecast !== undefined && <span className="muted small">AWS Budgets forecasts {moneyShort(b.forecast, currency)}</span>}
      {more > 0 && (
        <a className="small" href="#cost-budgets">
          {more} more {more === 1 ? 'budget' : 'budgets'}
        </a>
      )}
    </div>
  )
}

function NoBudgetTile({ kind }: { kind: PeriodKind }) {
  return (
    <div className="tile">
      <span className="tile-title">Budget</span>
      <p className="muted small">No {timeUnitLabel(kind === 'year' ? 'ANNUALLY' : kind === 'quarter' ? 'QUARTERLY' : 'MONTHLY').toLowerCase()} cost budget covers this period. Budgets are set in AWS Budgets; KUnion only reads them.</p>
    </div>
  )
}

function Trend({ t, s }: { t: FinOpsTrend; s: ReportState }) {
  const series: CostSeries[] = t.series.filter((x) => stacked(x.key)).map((x) => ({ key: x.key, label: x.label, values: x.values, color: categoryColor(x.key) }))
  const months = t.months
  const [first, last] = periodMonths(s.kind, s.at)
  const selected = s.kind === 'month' ? months.findIndex((m) => periodAt('month', Date.parse(m)) === s.at) : undefined
  const inPeriod = (m: string) => {
    const a = periodAt('month', Date.parse(m))
    return a >= first && a <= last
  }
  const note = s.kind !== 'month' ? `${periodLabel(s.kind, s.at)} is ${months.filter(inPeriod).map((m) => monthShort(m)).join(', ')}.` : undefined
  return (
    <CostColumns
      title={`Monthly cost by category, ${monthShort(months[0], true)} to ${monthShort(months[months.length - 1], true)}`}
      buckets={months}
      axisLabel={(m, i) => (i === 0 || new Date(m).getUTCMonth() === 0 ? monthShort(m, true) : monthShort(m))}
      bucketName={(m) => periodLabel('month', periodAt('month', Date.parse(m)))}
      series={series}
      net={t.net}
      forecast={t.forecast}
      budget={t.budget}
      budgetName={t.budgetName}
      currency={t.currency}
      selected={selected !== undefined && selected >= 0 ? selected : undefined}
      onPick={(i) => go({ ...s, kind: 'month', at: periodAt('month', Date.parse(months[i])) })}
      pickHint="Choose a month to open its report."
      note={note}
    />
  )
}

function Breakdown({ b }: { b: FinOpsBreakdown }) {
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set())
  const cur = b.currency
  const hasCompare = b.compareTotal !== undefined
  const toggle = (k: string) => setOpen((o) => (o.has(k) ? new Set([...o].filter((x) => x !== k)) : new Set([...o, k])))
  const shares = b.by === 'category' ? b.rows.filter((r) => stacked(r.key) && r.share > 0) : []
  if (b.rows.length === 0) {
    return <p className="muted">{b.period.noData ? `${b.period.label} was not read.` : `Nothing was spent in ${b.period.label}.`}</p>
  }
  // A category's services (a service's usage types) show when it is opened;
  // the first level below is printed either way. Deeper levels only open.
  const row = (it: FinOpsItem, depth: number, path: string, collapsed: boolean): ReactNode[] => {
    const key = `${path}/${it.key}`
    const kids = it.children ?? []
    const expanded = !collapsed && open.has(key)
    const ch = changeText(it.change, it.changePct, cur)
    const out: ReactNode[] = [
      <tr key={key} className={`depth-${depth}${collapsed ? ' collapsed' : ''}`}>
        <th scope="row">
          <span className="bd-name" style={{ paddingLeft: depth * 18 }}>
            {kids.length > 0 && !collapsed ? (
              <button type="button" className="bd-toggle no-print" aria-expanded={expanded} onClick={() => toggle(key)} aria-label={`${expanded ? 'Hide' : 'Show'} what ${it.label} is made of`}>
                {expanded ? '▾' : '▸'}
              </button>
            ) : (
              <span className="bd-toggle-space" />
            )}
            {depth === 0 && b.by === 'category' && (
              <svg width="10" height="10" aria-hidden="true">
                <rect width="10" height="10" rx="2" style={{ fill: stacked(it.key) ? categoryColor(it.key) : 'transparent' }} />
              </svg>
            )}
            <span className={depth > 0 ? 'id brk' : undefined}>{it.label}</span>
            {it.category && b.by !== 'category' && depth === 0 && <span className="tag">{categoryLabelOf(it.category)}</span>}
          </span>
        </th>
        <td className="num">{money(it.amount, cur)}</td>
        <td className="share-cell">
          <span className="share-bar" aria-hidden="true">
            <span style={{ width: shareWidth(it.share) }} />
          </span>
          <span className="share-num">{percentText(it.share)}</span>
        </td>
        {hasCompare && <td className="num muted">{money(it.compare ?? 0, cur)}</td>}
        {hasCompare && (
          <td className={`num cost-change dir-${ch.direction}`}>
            <span aria-hidden="true">{ch.direction === 'flat' ? '' : DIRECTION_GLYPH[ch.direction]}</span> {ch.text}
          </td>
        )}
      </tr>,
    ]
    if (kids.length > 0 && (expanded || (depth === 0 && !collapsed))) {
      for (const k of kids) out.push(...row(k, depth + 1, key, !expanded))
    }
    return out
  }
  return (
    <>
      {shares.length > 0 && (
        <div className="seg-bar" role="img" aria-label={`Share of ${b.period.label}: ${shares.map((r) => `${r.label} ${percentText(r.share)}`).join(', ')}`}>
          {shares.map((r) => (
            <span key={r.key} title={`${r.label}: ${money(r.amount, cur)} (${percentText(r.share)})`} style={{ width: shareWidth(r.share), background: categoryColor(r.key) }} />
          ))}
        </div>
      )}
      <div className="table-wrap">
        <table className="cost-table">
          <caption className="sr-only">
            {b.period.label} by {GROUP_NOUN[b.by].toLowerCase()}
            {hasCompare ? `, compared with ${b.compare.label}` : ''}
          </caption>
          <thead>
            <tr>
              <th scope="col">{GROUP_NOUN[b.by]}</th>
              <th scope="col" className="num">
                {b.period.label}
              </th>
              <th scope="col">Share</th>
              {hasCompare && (
                <th scope="col" className="num">
                  {b.compare.label}
                  {b.compareToDate ? `, first ${b.days} ${b.days === 1 ? 'day' : 'days'}` : ''}
                </th>
              )}
              {hasCompare && (
                <th scope="col" className="num">
                  Change
                </th>
              )}
            </tr>
          </thead>
          <tbody>{b.rows.flatMap((r) => row(r, 0, '', false))}</tbody>
          <tfoot>
            {(b.credits !== 0 || (b.compareCredits ?? 0) !== 0) && <FootRow label="Credits" v={b.credits} c={b.compareCredits} cur={cur} hasCompare={hasCompare} />}
            {(b.refunds !== 0 || (b.compareRefunds ?? 0) !== 0) && <FootRow label="Refunds" v={b.refunds} c={b.compareRefunds} cur={cur} hasCompare={hasCompare} />}
            <FootRow label="Total" v={b.total} c={b.compareTotal} cur={cur} hasCompare={hasCompare} strong />
          </tfoot>
        </table>
      </div>
      {b.compare.noData && <p className="chart-note">{b.compare.label} was not read, so there is no comparison.</p>}
      {b.noCompare && <p className="chart-note">No comparison yet: {b.noCompare}.</p>}
      {b.compareToDate && (
        <p className="chart-note">
          {b.period.label} so far against the first {b.days} {b.days === 1 ? 'day' : 'days'} of {b.compare.label}. Usage types are compared once the period is over.
        </p>
      )}
    </>
  )
}

const CATEGORY_LABELS: Record<string, string> = {
  compute: 'Compute',
  database: 'Database',
  storage: 'Storage',
  networking: 'Networking',
  containers: 'Containers',
  ai: 'AI and ML',
  analytics: 'Analytics',
  management: 'Management and security',
  other: 'Other',
  tax: 'Tax',
}

function categoryLabelOf(key: string): string {
  return CATEGORY_LABELS[key] ?? key
}

function FootRow({ label, v, c, cur, hasCompare, strong }: { label: string; v: number; c?: number; cur: string; hasCompare: boolean; strong?: boolean }) {
  const ch = c !== undefined ? changeText(v - c, c !== 0 ? (v - c) / Math.abs(c) : undefined, cur) : undefined
  return (
    <tr className={strong ? 'total' : undefined}>
      <th scope="row">{label}</th>
      <td className="num">{money(v, cur)}</td>
      <td />
      {hasCompare && <td className="num muted">{money(c ?? 0, cur)}</td>}
      {hasCompare && <td className={`num cost-change dir-${ch?.direction ?? 'flat'}`}>{ch && ch.direction !== 'flat' ? `${DIRECTION_GLYPH[ch.direction]} ${ch.text}` : ch?.text}</td>}
    </tr>
  )
}

function Movers({ b }: { b: FinOpsBreakdown }) {
  if (b.compareTotal === undefined) {
    return <p className="muted">{b.noCompare ? `No comparison yet: ${b.noCompare}.` : `${b.compare.label} was not read, so there is nothing to compare with.`}</p>
  }
  const list = (items: FinOpsItem[], dir: 'up' | 'down') => (
    <div className="movers">
      <h3>
        <span aria-hidden="true">{DIRECTION_GLYPH[dir]}</span> {dir === 'up' ? 'Went up' : 'Went down'}
      </h3>
      {items.length === 0 ? (
        <p className="muted small">Nothing {dir === 'up' ? 'rose' : 'fell'} by a cent or more.</p>
      ) : (
        <ol>
          {items.map((it) => {
            const ch = changeText(it.change, it.changePct, b.currency)
            return (
              <li key={it.key}>
                <span className={b.by === 'category' ? undefined : 'id'}>{it.label}</span>
                <span className={`num cost-change dir-${ch.direction}`}>{ch.text}</span>
                <span className="muted small">
                  {money(it.compare ?? 0, b.currency)} → {money(it.amount, b.currency)}
                </span>
              </li>
            )
          })}
        </ol>
      )}
    </div>
  )
  return (
    <>
      <p className="muted small">
        By {GROUP_NOUN[b.by].toLowerCase()}, {b.period.label}
        {b.compareToDate ? ` so far against the first ${b.days} ${b.days === 1 ? 'day' : 'days'} of ${b.compare.label}` : ` against ${b.compare.label}`}.
      </p>
      <div className="movers-grid">
        {list(b.movers.up, 'up')}
        {list(b.movers.down, 'down')}
      </div>
    </>
  )
}

function Budgets({ b, warning }: { b: FinOpsBudgets; warning?: string }) {
  const note = warning && (
    <div className="notice warn" role="status">
      The last refresh could not read the budgets{b.asOf ? '; these are from before' : ''}: {warning.replace(/^budgets:\s*/, '')}
    </div>
  )
  if (b.budgets.length === 0) {
    return note || <p className="muted">This account has no budgets. Budgets are set in AWS Budgets; KUnion only reads them.</p>
  }
  return (
    <div className="table-wrap">
      {note}
      <table className="cost-table">
        <caption className="sr-only">Budgets in AWS Budgets</caption>
        <thead>
          <tr>
            <th scope="col">Budget</th>
            <th scope="col">Period</th>
            <th scope="col">Status</th>
            <th scope="col" className="num">
              This period
            </th>
            <th scope="col" className="num">
              Limit
            </th>
            <th scope="col">Used</th>
            <th scope="col" className="num">
              <abbr title="The forecast AWS Budgets keeps for the budget, which can differ from Cost Explorer's forecast in the tiles above">Budgets forecast</abbr>
            </th>
            <th scope="col">Recent periods</th>
          </tr>
        </thead>
        <tbody>
          {b.budgets.map((x) => {
            const cost = x.type === 'COST'
            const amt = (v: number) => (cost ? money(v, x.currency || b.currency) : `${v.toLocaleString('en-US')} ${x.currency}`)
            const last = [...(x.history ?? [])].reverse().find((h) => h.budgeted > 0 && h.actual > h.budgeted)
            return (
              <tr key={x.name}>
                <th scope="row">
                  {x.name}
                  {x.filtered && <span className="tag">part of the account</span>}
                  {!cost && <span className="tag">{x.type.toLowerCase().replace(/_/g, ' ')}</span>}
                </th>
                <td>{timeUnitLabel(x.timeUnit)}</td>
                <td>
                  <BudgetGlyph state={x.state} />
                </td>
                <td className="num">{amt(x.actual)}</td>
                <td className="num">{amt(x.limit)}</td>
                <td>
                  <Meter used={x.used} /> <span className="small">{percentText(x.used)}</span>
                </td>
                <td className="num">{x.hasForecast ? amt(x.forecast) : '—'}</td>
                <td className="small">
                  {x.history && x.history.length > 0
                    ? x.breaches === 0
                      ? 'never over'
                      : `over ${x.breaches} ${x.breaches === 1 ? 'time' : 'times'}${last ? `, last ${monthShort(last.start, true)}` : ''}`
                    : '—'}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
      {b.asOf && <p className="chart-note">As AWS Budgets reported them {ago(b.asOf)}.</p>}
    </div>
  )
}

function Daily({ d }: { d: FinOpsDaily }) {
  const before = d.dailyFrom && Date.parse(d.month.end) <= Date.parse(d.dailyFrom)
  if (d.days.length === 0 || before || d.net.every((v) => v === null)) {
    return (
      <p className="muted">
        {d.month.label} has monthly totals only.
        {d.dailyFrom ? ` Daily detail starts on ${dayShort(d.dailyFrom)} ${new Date(d.dailyFrom).getUTCFullYear()} and is kept for 13 months.` : ' Daily detail starts with the first refresh.'}
      </p>
    )
  }
  const series: CostSeries[] = d.series.filter((x) => stacked(x.key)).map((x) => ({ key: x.key, label: x.label, values: x.values, color: categoryColor(x.key) }))
  return (
    <CostColumns
      title={`Daily cost by category, ${d.month.label}`}
      buckets={d.days}
      axisLabel={(day, i) => (i === 0 || new Date(day).getUTCDate() % 5 === 0 ? dayShort(day) : '')}
      bucketName={(day) => `${dayShort(day)} ${new Date(day).getUTCFullYear()}`}
      series={series}
      net={d.net}
      currency={d.currency}
      height={200}
      note={d.month.current ? 'Today’s amounts are still arriving: providers add usage over the next day.' : undefined}
    />
  )
}

function NotReady({ sources, message }: { sources: ApiState<FinOpsSources>; message: string }) {
  return (
    <Empty title="No cost data yet">
      {message}. {sources.data?.state.lastError ? `The last refresh said: ${sources.data.state.lastError}` : 'The first refresh reads about 14 months of history; it takes a minute.'}
    </Empty>
  )
}

function SourceNote({ sources }: { sources: ApiState<FinOpsSources> }) {
  const s = sources.data
  if (!s) return null
  const id = s.identity
  return (
    <footer className="report-source">
      {id?.root && (
        <div className="notice warn" role="status">
          KUnion reads these costs as the account’s root user. A read-only role (Cost Explorer and Budgets read access) is enough; see the setup guide in docs/finops.md.
        </div>
      )}
      {s.state.lastError && (
        <div className="notice warn" role="status">
          The last refresh {s.state.lastAttempt ? ago(s.state.lastAttempt) : ''} did not finish: {s.state.lastError}. The reports show what was read before
          {s.nextRefresh ? `; the next try is ${untilText(s.nextRefresh)}` : ''}.
        </div>
      )}
      {s.state.warnings
        ?.filter((w) => !w.startsWith('budgets:'))
        .map((w) => (
          <div key={w} className="notice warn" role="status">
            The last refresh read the costs but not the {w.replace(/:.*$/, '')}: {w.replace(/^[^:]*:\s*/, '')}
          </div>
        ))}
      {s.meta?.otherCurrencies && s.meta.otherCurrencies.length > 0 && (
        <div className="notice warn" role="status">
          Some costs are billed in {s.meta.otherCurrencies.join(', ')}; the reports leave them out rather than mix currencies.
        </div>
      )}
      <p className="muted small">
        Read from AWS Cost Explorer and AWS Budgets{id ? ` for account ${accountId(id.account)}` : ''}
        {s.state.lastRefresh ? `, last refreshed ${ago(s.state.lastRefresh)}` : ''}
        {s.nextRefresh ? `, next ${untilText(s.nextRefresh)}` : ''}. History from{' '}
        {s.state.from ? monthShort(s.state.from, true) : '—'}
        {s.state.historyMonths ? ` (the account serves ${s.state.historyMonths} months; turn on multi-year data in Cost Explorer for more)` : ''}. Cost Explorer requests this month:{' '}
        {s.requestsMonth} ({money(s.requestCostMonth)}), at most {s.maxRequestsPerDay} a day.
      </p>
    </footer>
  )
}

/** "in 6 hours" for a time ahead. */
function untilText(iso: string): string {
  const mins = (Date.parse(iso) - Date.now()) / 60000
  if (!Number.isFinite(mins) || mins < 1) return 'soon'
  if (mins < 90) return `in ${Math.round(mins)} minutes`
  return `in ${Math.round(mins / 60)} hours`
}

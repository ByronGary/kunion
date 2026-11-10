package finops

import (
	"cmp"
	"math"
	"slices"
	"strconv"
	"time"
)

// Record types with their own lines; every other record type (usage,
// fees, Savings Plans and RI charges, support) is a charge.
const (
	RecordCredit = "Credit"
	RecordRefund = "Refund"
	RecordTax    = "Tax"
)

// PeriodInfo describes a report period and how much of it was read.
type PeriodInfo struct {
	Kind  PeriodKind `json:"kind"`
	At    string     `json:"at"`
	Label string     `json:"label"`
	Start time.Time  `json:"start"`
	End   time.Time  `json:"end"`
	// Current: the period is still running; amounts are to date.
	Current bool `json:"current"`
	// Covered: every month of it was read. Partial: some were. NoData: none
	// was, so its amounts are unknown (not zero).
	Covered bool `json:"covered"`
	Partial bool `json:"partial,omitempty"`
	NoData  bool `json:"noData,omitempty"`
}

func periodInfo(d *Dataset, p Period, now time.Time) PeriodInfo {
	have, missing := d.covered(p)
	if p.Start.After(now) {
		missing = p.Months() // the future was not read
		have = nil
	}
	// A running period counts as covered once its months so far are.
	if p.Current(now) {
		missing = slices.DeleteFunc(missing, func(m time.Time) bool { return m.After(now) })
	}
	return PeriodInfo{
		Kind: p.Kind, At: p.At(), Label: p.Label(), Start: p.Start, End: p.End, Current: p.Current(now),
		Covered: len(missing) == 0 && len(have) > 0, Partial: len(have) > 0 && len(missing) > 0, NoData: len(have) == 0,
	}
}

// Lines splits a total into its charges, credits, refunds and tax.
type Lines struct {
	Charges float64 `json:"charges"`
	Credits float64 `json:"credits"` // negative
	Refunds float64 `json:"refunds"` // negative
	Tax     float64 `json:"tax"`
}

// Total is the net amount.
func (l Lines) Total() float64 { return l.Charges + l.Credits + l.Refunds + l.Tax }

func (l Lines) rounded() Lines {
	return Lines{Charges: round2(l.Charges), Credits: round2(l.Credits), Refunds: round2(l.Refunds), Tax: round2(l.Tax)}
}

func linesOf(rows []Row) Lines {
	var l Lines
	for _, r := range rows {
		switch r.Dim1 {
		case RecordCredit:
			l.Credits += r.Amount
		case RecordRefund:
			l.Refunds += r.Amount
		case RecordTax:
			l.Tax += r.Amount
		default:
			l.Charges += r.Amount
		}
	}
	return l
}

// Forecast is the period's spend to date plus the provider's forecast for
// the rest of it.
type Forecast struct {
	Total     float64   `json:"total"`
	Low       float64   `json:"low"`
	High      float64   `json:"high"`
	Remaining float64   `json:"remaining"`
	AsOf      time.Time `json:"asOf"`
}

// BudgetStatus is a budget against one period.
type BudgetStatus struct {
	Name     string   `json:"name"`
	TimeUnit string   `json:"timeUnit"`
	Limit    float64  `json:"limit"`
	Actual   float64  `json:"actual"`
	Forecast *float64 `json:"forecast,omitempty"`
	// Used is Actual / Limit (0 when there is no limit).
	Used float64 `json:"used"`
	// State is BudgetOver, BudgetForecastOver or BudgetUnder.
	State    string `json:"state"`
	Filtered bool   `json:"filtered,omitempty"`
}

// Budget states.
const (
	BudgetUnder        = "under"
	BudgetForecastOver = "forecast-over"
	BudgetOver         = "over"
)

// Summary is the Summary report.
type Summary struct {
	Currency   string     `json:"currency"`
	Period     PeriodInfo `json:"period"`
	Compare    PeriodInfo `json:"compare"`
	CompareHow string     `json:"compareHow"`
	Total      float64    `json:"total"`
	Lines      Lines      `json:"lines"`
	// CompareTotal is the comparison period's total (nil: not read).
	CompareTotal *float64 `json:"compareTotal,omitempty"`
	Change       *float64 `json:"change,omitempty"`
	// ChangePct is Change over CompareTotal (nil when that is unknown or 0).
	ChangePct *float64 `json:"changePct,omitempty"`
	// For a running period: the comparison period over as many days as
	// have passed (nil: no daily rows for it). Days is that count.
	CompareToDate   *float64 `json:"compareToDate,omitempty"`
	ChangeToDate    *float64 `json:"changeToDate,omitempty"`
	ChangeToDatePct *float64 `json:"changeToDatePct,omitempty"`
	Days            int      `json:"days,omitempty"`
	// Forecast is set for a running period when the provider forecast it.
	Forecast *Forecast      `json:"forecast,omitempty"`
	Budgets  []BudgetStatus `json:"budgets"`
}

// Summarize builds the Summary report for p, compared as how says.
func Summarize(d *Dataset, p Period, how string, now time.Time) Summary {
	c := p.Compare(how)
	s := Summary{Currency: d.Currency, Period: periodInfo(d, p, now), Compare: periodInfo(d, c, now), CompareHow: compareHow(how), Budgets: []BudgetStatus{}}
	l := linesOf(d.Rows(CubeRecordType, Month, p.Start, p.End))
	s.Lines, s.Total = l.rounded(), round2(l.Total())
	if !s.Compare.NoData {
		ct := round2(linesOf(d.Rows(CubeRecordType, Month, c.Start, c.End)).Total())
		s.CompareTotal = &ct
		// A comparison period read only in part is no like-for-like base.
		if !s.Compare.Partial {
			s.Change, s.ChangePct = change(s.Total, ct)
		}
	}
	if s.Period.Current {
		s.CompareToDate, s.Days = d.toDate(p, c)
		if s.CompareToDate != nil {
			s.ChangeToDate, s.ChangeToDatePct = change(s.Total, *s.CompareToDate)
		}
		s.Forecast = d.forecast(p, l.Total())
	}
	s.Budgets = d.budgetStatus(p, now, s.Total)
	return s
}

func compareHow(how string) string {
	if how == CompareYear {
		return CompareYear
	}
	return ComparePrevious
}

// toDate sums c over as many days as p has run (through the last day
// read): whole months from monthly rows, a partial month from daily rows.
// nil when that partial month was not read daily.
func (d *Dataset) toDate(p, c Period) (*float64, int) {
	end, days, ok := d.compareWindow(p, c)
	if days == 0 {
		return nil, 0
	}
	if !ok {
		return nil, days
	}
	l, ok := d.windowLines(c.Start, end)
	if !ok {
		return nil, days
	}
	v := round2(l.Total())
	return &v, days
}

// compareWindow is the part of c as long as p has run: [c.Start, end) and
// its length in days. ok is false when p has not started.
func (d *Dataset) compareWindow(p, c Period) (end time.Time, days int, ok bool) {
	through := d.Through()
	if p.End.Before(through) {
		through = p.End
	}
	if !through.After(p.Start) {
		return time.Time{}, 0, false
	}
	days = int(math.Round(through.Sub(p.Start).Hours() / 24))
	end = c.Start.AddDate(0, 0, days)
	if end.After(c.End) {
		end = c.End
	}
	return end, days, true
}

// windowLines sums the record types over [from, to): whole months from
// monthly rows, the rest from daily rows (ok false when not read daily).
func (d *Dataset) windowLines(from, to time.Time) (Lines, bool) {
	var rows []Row
	ok := d.window(from, to, func(m time.Time, whole bool, start, end time.Time) bool {
		if whole {
			rows = append(rows, d.Rows(CubeRecordType, Month, m, m.AddDate(0, 1, 0))...)
			return true
		}
		if !d.coveredDay(start) || !d.coveredDay(end.AddDate(0, 0, -1)) {
			return false
		}
		rows = append(rows, d.Rows(CubeRecordType, Day, start, end)...)
		return true
	})
	return linesOf(rows), ok
}

// window calls part for each month overlapping [from, to): whole when the
// month lies inside, else with the overlap [start, end). It stops at the
// first part that returns false.
func (d *Dataset) window(from, to time.Time, part func(m time.Time, whole bool, start, end time.Time) bool) bool {
	for m := MonthStart(from); m.Before(to); m = m.AddDate(0, 1, 0) {
		if f := d.From(); f.IsZero() || m.Before(f) || !m.Before(d.Through()) {
			return false // a month that was not read is unknown, not zero
		}
		next := m.AddDate(0, 1, 0)
		start, end := m, next
		if from.After(start) {
			start = from
		}
		if to.Before(end) {
			end = to
		}
		whole := start.Equal(m) && end.Equal(next)
		if !part(m, whole, start, end) {
			return false
		}
	}
	return true
}

// forecast adds the forecast for the rest of p to actual.
func (d *Dataset) forecast(p Period, actual float64) *Forecast {
	if len(d.Forecast) == 0 || d.ForecastAt.IsZero() || !p.Contains(d.ForecastAt) {
		return nil
	}
	f := Forecast{AsOf: d.ForecastAt}
	n := 0
	for _, m := range d.Forecast {
		if !p.Contains(m.Start) || m.Currency != "" && m.Currency != d.Currency {
			continue
		}
		mean, low, high := d.toCome(m)
		f.Remaining += mean
		f.Low += low
		f.High += high
		n++
	}
	if n == 0 {
		return nil
	}
	f.Total, f.Low, f.High, f.Remaining = round2(actual+f.Remaining), round2(actual+f.Low), round2(actual+f.High), round2(f.Remaining)
	return &f
}

// toCome is what a forecast month still expects: the forecast itself, or,
// when it is the month's total (IncludesActual), the total less what the
// month has cost so far (never below zero).
func (d *Dataset) toCome(m ForecastMonth) (mean, low, high float64) {
	if !m.IncludesActual {
		return m.Mean, m.Low, m.High
	}
	ms := MonthStart(m.Start)
	spent := linesOf(d.Rows(CubeRecordType, Month, ms, ms.AddDate(0, 1, 0))).Total()
	return max(0, m.Mean-spent), max(0, m.Low-spent), max(0, m.High-spent)
}

// timeUnit is the budget time unit matching a period kind.
func timeUnit(k PeriodKind) string {
	switch k {
	case KindQuarter:
		return "QUARTERLY"
	case KindYear:
		return "ANNUALLY"
	default:
		return "MONTHLY"
	}
}

// budgetStatus compares the account's cost budgets of p's length with p:
// a running period from the provider's own figures, a past one from the
// budget's history.
func (d *Dataset) budgetStatus(p Period, now time.Time, total float64) []BudgetStatus {
	out := []BudgetStatus{}
	unit := timeUnit(p.Kind)
	for _, b := range d.Budgets {
		if b.Type != "COST" || b.TimeUnit != unit {
			continue
		}
		st := BudgetStatus{Name: b.Name, TimeUnit: b.TimeUnit, Limit: round2(b.Limit), Filtered: b.Filtered}
		if p.Current(now) {
			st.Actual = round2(b.Actual)
			if b.HasForecast {
				f := round2(b.Forecast)
				st.Forecast = &f
			}
		} else {
			i := slices.IndexFunc(b.History, func(h BudgetPeriod) bool { return h.Start.Equal(p.Start) })
			if i < 0 {
				continue
			}
			st.Limit, st.Actual = round2(b.History[i].Budgeted), round2(b.History[i].Actual)
		}
		st.State = budgetState(st.Actual, st.Forecast, st.Limit)
		if st.Limit > 0 {
			st.Used = round4(st.Actual / st.Limit)
		}
		out = append(out, st)
	}
	slices.SortFunc(out, func(a, b BudgetStatus) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

func budgetState(actual float64, forecast *float64, limit float64) string {
	switch {
	case limit > 0 && actual > limit:
		return BudgetOver
	case limit > 0 && forecast != nil && *forecast > limit:
		return BudgetForecastOver
	default:
		return BudgetUnder
	}
}

// change is the difference and its ratio (nil when the base is 0).
func change(now, base float64) (*float64, *float64) {
	ch := round2(now - base)
	if math.Abs(base) < 0.005 {
		return &ch, nil
	}
	pct := round4(ch / math.Abs(base))
	return &ch, &pct
}

func round2(v float64) float64 {
	r := math.Round(v*100) / 100
	if r == 0 {
		return 0 // no -0
	}
	return r
}

func round4(v float64) float64 {
	r := math.Round(v*10000) / 10000
	if r == 0 {
		return 0
	}
	return r
}

// Groupings of the Breakdown report.
const (
	GroupCategory = "category"
	GroupService  = "service"
	GroupRegion   = "region"
)

// Item is one row of a breakdown: a category, service, region or usage
// type, with its children one level down.
type Item struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	// Category is a service's category.
	Category  string   `json:"category,omitempty"`
	Amount    float64  `json:"amount"`
	Compare   *float64 `json:"compare,omitempty"`
	Change    *float64 `json:"change,omitempty"`
	ChangePct *float64 `json:"changePct,omitempty"`
	// Share is Amount over the breakdown's gross total (before credits).
	Share    float64 `json:"share"`
	Children []Item  `json:"children,omitempty"`
}

// Movers are the largest changes against the comparison period.
type Movers struct {
	Up   []Item `json:"up"`
	Down []Item `json:"down"`
}

// BreakdownReport is the Breakdown report.
type BreakdownReport struct {
	Currency   string     `json:"currency"`
	Period     PeriodInfo `json:"period"`
	Compare    PeriodInfo `json:"compare"`
	CompareHow string     `json:"compareHow"`
	By         string     `json:"by"`
	Rows       []Item     `json:"rows"`
	// Gross is the rows' sum; Credits and Refunds (negative) bring it to
	// Total, the period's net total.
	Gross          float64  `json:"gross"`
	Credits        float64  `json:"credits"`
	Refunds        float64  `json:"refunds"`
	Total          float64  `json:"total"`
	CompareCredits *float64 `json:"compareCredits,omitempty"`
	CompareRefunds *float64 `json:"compareRefunds,omitempty"`
	CompareTotal   *float64 `json:"compareTotal,omitempty"`
	// CompareToDate: the period is running, so it is compared with the
	// comparison period's first Days days. Usage types are then not
	// compared (daily rows stop at services).
	CompareToDate bool `json:"compareToDate,omitempty"`
	Days          int  `json:"days,omitempty"`
	// NoCompare says why there is no comparison although the comparison
	// period was read.
	NoCompare string `json:"noCompare,omitempty"`
	Movers    Movers `json:"movers"`
}

// MaxChildren bounds an item's children; the rest are summed into one
// "others" child.
const MaxChildren = 12

// moverCount is how many movers each direction lists.
const moverCount = 5

// Breakdown builds the Breakdown report for p by category, service or
// region.
func Breakdown(d *Dataset, p Period, how, by string, now time.Time) BreakdownReport {
	c := p.Compare(how)
	r := BreakdownReport{Currency: d.Currency, Period: periodInfo(d, p, now), Compare: periodInfo(d, c, now), CompareHow: compareHow(how), By: by, Rows: []Item{},
		Movers: Movers{Up: []Item{}, Down: []Item{}}}
	cur := tree(d, p, by)
	var prev *node
	var cl Lines
	switch {
	case r.Compare.NoData:
	case r.Period.Current:
		// A running period against the same span of the other one.
		end, days, ok := d.compareWindow(p, c)
		r.Days = days
		var lok bool
		if ok {
			prev, ok = windowTree(d, c.Start, end, by)
			cl, lok = d.windowLines(c.Start, end)
			ok = ok && lok
		}
		switch {
		case ok:
			r.CompareToDate = true
		case by == GroupRegion:
			prev, r.NoCompare = nil, "regions are read by month, so a running period is compared once it is over"
		default:
			prev, r.NoCompare = nil, "the comparison period was not read by day, so a running period is compared once it is over"
		}
	case r.Compare.Partial:
		r.NoCompare = c.Label() + " was read only in part (the history starts within it)"
	default:
		prev = tree(d, c, by)
		cl = linesOf(d.Rows(CubeRecordType, Month, c.Start, c.End))
	}
	r.Rows = items(cur, prev, sumTree(cur), by == GroupCategory)
	l := linesOf(d.Rows(CubeRecordType, Month, p.Start, p.End))
	r.Gross, r.Credits, r.Refunds = round2(sumTree(cur)), round2(l.Credits), round2(l.Refunds)
	r.Total = round2(l.Total())
	if prev != nil {
		cc, cr, ct := round2(cl.Credits), round2(cl.Refunds), round2(cl.Total())
		r.CompareCredits, r.CompareRefunds, r.CompareTotal = &cc, &cr, &ct
		r.Movers = movers(r.Rows)
	}
	return r
}

// windowTree folds [from, to) like tree: whole months from monthly rows, a
// partial month from daily rows, which hold services and their categories
// but no usage types or regions (ok false for regions, or a partial month
// not read daily). Levels below services are then unknown (leaf).
func windowTree(d *Dataset, from, to time.Time, by string) (*node, bool) {
	root := newNode()
	ok := d.window(from, to, func(m time.Time, whole bool, start, end time.Time) bool {
		if whole {
			merge(root, tree(d, PeriodOf(KindMonth, m), by))
			return true
		}
		if by == GroupRegion || !d.coveredDay(start) || !d.coveredDay(end.AddDate(0, 0, -1)) {
			return false
		}
		for _, r := range d.Rows(CubeServiceCategory, Day, start, end) {
			if by == GroupService {
				root.add(r.Amount, r.Dim1)
				root.category[r.Dim1] = serviceCategory(r.Dim1)
				root.leaf = true
			} else {
				root.add(r.Amount, r.Dim2, r.Dim1)
				root.children[r.Dim2].category[r.Dim1] = r.Dim2
				root.children[r.Dim2].leaf = true
			}
		}
		return true
	})
	return root, ok
}

// merge adds src's amounts into dst, level by level.
func merge(dst, src *node) {
	for k, v := range src.amount {
		dst.amount[k] += v
	}
	for k, c := range src.category {
		dst.category[k] = c
	}
	dst.leaf = dst.leaf || src.leaf
	for k, ch := range src.children {
		if dst.children[k] == nil {
			dst.children[k] = newNode()
		}
		merge(dst.children[k], ch)
	}
}

// node is a level of the breakdown tree: amounts by key, and the level
// below.
type node struct {
	amount   map[string]float64
	children map[string]*node
	category map[string]string // service → category
	// leaf: what lies below these keys is not known (daily rows), so
	// their children are not compared.
	leaf bool
}

func newNode() *node {
	return &node{amount: map[string]float64{}, children: map[string]*node{}, category: map[string]string{}}
}

func (n *node) add(amount float64, keys ...string) {
	for len(keys) > 0 {
		n.amount[keys[0]] += amount
		if len(keys) == 1 {
			return
		}
		ch, ok := n.children[keys[0]]
		if !ok {
			ch = newNode()
			n.children[keys[0]] = ch
		}
		n, keys = ch, keys[1:]
	}
}

// tree folds p's rows into the levels a grouping shows: category → service
// → usage type, service → usage type, or region → service.
func tree(d *Dataset, p Period, by string) *node {
	root := newNode()
	switch by {
	case GroupRegion:
		for _, r := range d.Rows(CubeServiceRegion, Month, p.Start, p.End) {
			reg := regionLabel(r.Dim2)
			root.add(r.Amount, reg, r.Dim1)
			root.children[reg].category[r.Dim1] = serviceCategory(r.Dim1)
		}
	case GroupService:
		for _, r := range d.Rows(CubeServiceUsage, Month, p.Start, p.End) {
			u := usageLabel(r.Dim2)
			root.add(r.Amount, r.Dim1, u)
			root.category[r.Dim1] = serviceCategory(r.Dim1)
			root.children[r.Dim1].category[u] = CategoryOf(r.Dim1, r.Dim2)
		}
	default:
		for _, r := range d.Rows(CubeServiceUsage, Month, p.Start, p.End) {
			cat := CategoryOf(r.Dim1, r.Dim2)
			u := usageLabel(r.Dim2)
			root.add(r.Amount, cat, r.Dim1, u)
			root.children[cat].category[r.Dim1] = cat
		}
	}
	return root
}

// serviceCategory is a service's own category; "" for EC2 - Other, whose
// usage types fall in several.
func serviceCategory(service string) string {
	if service == ServiceEC2Other {
		return ""
	}
	return CategoryOf(service, "")
}

func regionLabel(r string) string {
	if r == "" || r == "NoRegion" {
		return "global"
	}
	return r
}

func usageLabel(u string) string {
	if u == "" {
		return "(no usage type)"
	}
	return u
}

func sumTree(n *node) float64 {
	var t float64
	for _, v := range n.amount {
		t += v
	}
	return t
}

// items turns a level into rows, largest first (categories in table order
// when byCategory, tax last), each with its children.
func items(cur, prev *node, gross float64, byCategory bool) []Item {
	keys := sortedKeys(cur.amount)
	if prev != nil {
		for k := range prev.amount { // things that stopped costing are movers too
			if _, ok := cur.amount[k]; !ok {
				keys = append(keys, k)
			}
		}
	}
	if byCategory {
		slices.SortStableFunc(keys, categoryOrder)
	} else {
		// Tax is its own line, last.
		slices.SortStableFunc(keys, func(a, b string) int { return cmp.Compare(boolInt(a == ServiceTax), boolInt(b == ServiceTax)) })
	}
	out := make([]Item, 0, len(keys))
	for _, k := range keys {
		it := Item{Key: k, Label: k, Amount: round2(cur.amount[k])}
		if byCategory {
			it.Label = CategoryLabel(k)
		}
		if c := cur.category[k]; c != "" {
			it.Category = c
		} else if prev != nil && prev.category[k] != "" {
			it.Category = prev.category[k]
		}
		if gross > 0 {
			it.Share = round4(cur.amount[k] / gross)
		}
		if prev != nil {
			pv := round2(prev.amount[k])
			it.Compare = &pv
			it.Change, it.ChangePct = change(it.Amount, pv)
		}
		var pch *node
		if prev != nil && !prev.leaf {
			pch = prev.children[k]
			if pch == nil {
				pch = newNode()
			}
		}
		if ch := cur.children[k]; ch != nil || pch != nil {
			if ch == nil {
				ch = newNode()
			}
			it.Children = capChildren(items(ch, pch, gross, false))
		}
		// Rows that round to nothing in both periods are noise.
		if it.Amount == 0 && (it.Compare == nil || *it.Compare == 0) {
			continue
		}
		out = append(out, it)
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// capChildren keeps the MaxChildren largest and sums the rest.
func capChildren(in []Item) []Item {
	if len(in) <= MaxChildren {
		return in
	}
	keep, rest := in[:MaxChildren-1], in[MaxChildren-1:]
	o := Item{Key: "__others", Label: plural(len(rest), "other")}
	var cmpSum float64
	hasCmp := false
	for _, it := range rest {
		o.Amount += it.Amount
		o.Share += it.Share
		if it.Compare != nil {
			cmpSum += *it.Compare
			hasCmp = true
		}
	}
	o.Amount, o.Share = round2(o.Amount), round4(o.Share)
	if hasCmp {
		c := round2(cmpSum)
		o.Compare = &c
		o.Change, o.ChangePct = change(o.Amount, c)
	}
	return append(slices.Clone(keep), o)
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// movers picks the largest increases and decreases among rows (one level).
func movers(rows []Item) Movers {
	var up, down []Item
	for _, it := range rows {
		if it.Change == nil {
			continue
		}
		flat := it
		flat.Children = nil
		switch {
		case *it.Change >= 0.01:
			up = append(up, flat)
		case *it.Change <= -0.01:
			down = append(down, flat)
		}
	}
	slices.SortFunc(up, func(a, b Item) int { return cmp.Compare(*b.Change, *a.Change) })
	slices.SortFunc(down, func(a, b Item) int { return cmp.Compare(*a.Change, *b.Change) })
	return Movers{Up: nonNil(up[:min(len(up), moverCount)]), Down: nonNil(down[:min(len(down), moverCount)])}
}

func nonNil(s []Item) []Item {
	if s == nil {
		return []Item{}
	}
	return s
}

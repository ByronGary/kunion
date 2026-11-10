package finops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Lease is a held leadership (a Postgres advisory lock): only the replica
// holding it reads from the provider.
type Lease interface {
	Lost() <-chan struct{}
	Release(ctx context.Context) error
}

// Elector tries to take the leadership without waiting; ok is false when
// another replica holds it.
type Elector func(ctx context.Context) (l Lease, ok bool, err error)

// Collector defaults.
const (
	DefaultRefresh           = 8 * time.Hour
	MinRefresh               = time.Hour
	DefaultMaxRequestsPerDay = 100
	// ErrorRetry is how soon a failed refresh is tried again.
	ErrorRetry = time.Hour
)

// Refresh results (OnRefresh), for kunion_finops_refreshes_total{result}.
const (
	ResultOK     = "ok"
	ResultError  = "error"
	ResultCapped = "capped"
)

// Collector reads the account's cost on a schedule (on the replica that
// leads) and keeps its Dataset loaded (on every replica).
type Collector struct {
	Source Source
	Store  Store
	// Elect takes the leadership; nil means this replica always leads.
	Elect Elector
	// Refresh is the time between refreshes (DefaultRefresh).
	Refresh time.Duration
	// MaxRequestsPerDay caps provider requests per UTC day
	// (DefaultMaxRequestsPerDay).
	MaxRequestsPerDay int
	// MaxHistory is the most months the first read reaches back
	// (DefaultHistoryMonths).
	MaxHistory int
	// Follow is how often a replica that does not lead checks the store for
	// a newer refresh and tries for the lock (default 1 minute).
	Follow time.Duration
	Now    func() time.Time
	Logger *slog.Logger
	// OnRequests is told of the provider requests each query took; OnRefresh
	// of each refresh's result; OnLeader of leadership changes.
	OnRequests func(n int)
	OnRefresh  func(result string)
	OnLeader   func(leading bool)

	initOnce sync.Once
	mu       sync.Mutex // serializes refreshes and loads
	dataset  atomic.Pointer[Dataset]
	identity atomic.Pointer[Identity]
	idErr    atomic.Pointer[string]
	leading  atomic.Bool
	next     atomic.Int64 // Unix nanoseconds of the next refresh; 0 unknown
}

func (c *Collector) init() {
	c.initOnce.Do(func() {
		if c.Refresh <= 0 {
			c.Refresh = DefaultRefresh
		}
		if c.MaxRequestsPerDay <= 0 {
			c.MaxRequestsPerDay = DefaultMaxRequestsPerDay
		}
		if c.MaxHistory <= 0 {
			c.MaxHistory = DefaultHistoryMonths
		}
		if c.Follow <= 0 {
			c.Follow = time.Minute
		}
		if c.Logger == nil {
			c.Logger = slog.Default()
		}
	})
}

func (c *Collector) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

// Dataset is the account's data as last loaded (nil before the first load).
func (c *Collector) Dataset() *Dataset { return c.dataset.Load() }

// Status is what the sources route shows.
type Status struct {
	Identity *Identity `json:"identity,omitempty"`
	// IdentityError says why the account is not known yet.
	IdentityError string    `json:"identityError,omitempty"`
	Leader        bool      `json:"leader"`
	State         State     `json:"state"`
	NextRefresh   time.Time `json:"nextRefresh,omitzero"`
	Refresh       string    `json:"refresh"`
	// Requests today and this month (UTC), the daily cap, and what this
	// month's requests cost.
	RequestsToday     int     `json:"requestsToday"`
	RequestsMonth     int     `json:"requestsMonth"`
	MaxRequestsPerDay int     `json:"maxRequestsPerDay"`
	RequestCostMonth  float64 `json:"requestCostMonth"`
}

// Status reports the collector's state.
func (c *Collector) Status() Status {
	c.init()
	now := c.now()
	s := Status{Leader: c.leading.Load(), Refresh: c.Refresh.String(), MaxRequestsPerDay: c.MaxRequestsPerDay}
	if id := c.identity.Load(); id != nil {
		s.Identity = id
	}
	if e := c.idErr.Load(); e != nil {
		s.IdentityError = *e
	}
	if d := c.Dataset(); d != nil {
		s.State = d.State
		s.State.Requests = nil
		s.RequestsToday, s.RequestsMonth = d.State.requestsOn(now), d.State.RequestsThisMonth(now)
		s.RequestCostMonth = round2(float64(s.RequestsMonth) * RequestCost)
	}
	if n := c.next.Load(); n > 0 && s.Leader {
		s.NextRefresh = time.Unix(0, n).UTC()
	}
	return s
}

// Run reads (leading) or follows until ctx ends.
func (c *Collector) Run(ctx context.Context) {
	c.init()
	for ctx.Err() == nil && c.identify(ctx) != nil {
		if !sleepCtx(ctx, c.Follow) {
			return
		}
	}
	for ctx.Err() == nil {
		if c.Elect == nil {
			c.lead(ctx, nil)
			return
		}
		l, ok, err := c.Elect(ctx)
		switch {
		case err != nil:
			c.Logger.Warn("finops: could not try for the lock", "err", err)
		case ok:
			c.lead(ctx, l)
			continue
		}
		c.follow(ctx, c.Follow)
	}
}

// identify learns who the credentials are, once.
func (c *Collector) identify(ctx context.Context) error {
	if c.identity.Load() != nil {
		return nil
	}
	id, err := c.Source.Identity(ctx)
	if err != nil {
		msg := err.Error()
		c.idErr.Store(&msg)
		if ctx.Err() == nil {
			c.Logger.Warn("finops: cannot tell which account the credentials are for; retrying", "err", err)
		}
		return err
	}
	c.idErr.Store(nil)
	c.identity.Store(&id)
	if id.Root {
		c.Logger.Warn("finops: the AWS credentials are the account's root user; a read-only role is enough (docs/finops.md)", "account", id.Account)
	}
	_ = c.Load(ctx)
	return nil
}

// follow reloads the dataset when the store changed, for d.
func (c *Collector) follow(ctx context.Context, d time.Duration) {
	if err := c.reloadIfChanged(ctx); err != nil && ctx.Err() == nil {
		c.Logger.Warn("finops: reading the cost store failed", "err", err)
	}
	sleepCtx(ctx, d)
}

func (c *Collector) reloadIfChanged(ctx context.Context) error {
	id := c.identity.Load()
	if id == nil {
		return nil
	}
	v, err := c.Store.Version(ctx, id.Key())
	if err != nil {
		return err
	}
	if d := c.Dataset(); d != nil && d.Version == v {
		return nil
	}
	return c.Load(ctx)
}

// lead refreshes on schedule while l is held (always, when l is nil).
func (c *Collector) lead(ctx context.Context, l Lease) {
	lctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if l != nil {
		go func() {
			select {
			case <-l.Lost():
				cancel()
			case <-lctx.Done():
			}
		}()
	}
	c.setLeading(true)
	defer func() {
		c.setLeading(false)
		c.next.Store(0)
		if l != nil {
			rctx, rcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_ = l.Release(rctx)
			rcancel()
			if ctx.Err() == nil {
				c.Logger.Warn("finops: leadership ended; another replica reads the costs")
			}
		}
	}()
	c.Logger.Info("finops: this replica reads the account's costs", "refresh", c.Refresh, "maxRequestsPerDay", c.MaxRequestsPerDay)
	for lctx.Err() == nil {
		_ = c.reloadIfChanged(lctx)
		due := c.due()
		c.next.Store(due.UnixNano())
		if wait := due.Sub(c.now()); wait > 0 {
			if !sleepCtx(lctx, min(wait, c.Follow)) {
				return
			}
			continue
		}
		if err := c.RefreshNow(lctx); err != nil && lctx.Err() == nil {
			c.Logger.Warn("finops: refresh failed", "err", err)
		}
	}
}

func (c *Collector) setLeading(on bool) {
	c.leading.Store(on)
	if c.OnLeader != nil {
		c.OnLeader(on)
	}
}

// due is when the next refresh should run: Refresh after the last one, or
// ErrorRetry after a failed one; the first one at once.
func (c *Collector) due() time.Time {
	d := c.Dataset()
	if d == nil || d.State.LastAttempt.IsZero() {
		return c.now()
	}
	if d.State.LastError != "" {
		// ErrorRetry, doubling with each failure in a row, at most Refresh.
		wait := min(ErrorRetry, c.Refresh)
		for i := 1; i < d.State.Failures && wait < c.Refresh; i++ {
			wait *= 2
		}
		return d.State.LastAttempt.Add(min(wait, c.Refresh))
	}
	return d.State.LastRefresh.Add(c.Refresh)
}

// Load reads the account's rows and documents from the store into a new
// Dataset.
func (c *Collector) Load(ctx context.Context) error {
	id := c.identity.Load()
	if id == nil {
		return errors.New("finops: the account is not known yet")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load(ctx, *id)
}

func (c *Collector) load(ctx context.Context, id Identity) error {
	key := id.Key()
	v, err := c.Store.Version(ctx, key)
	if err != nil {
		return err
	}
	rows, err := c.Store.Load(ctx, key)
	if err != nil {
		return err
	}
	d := NewDataset(id, rows)
	d.Version, d.LoadedAt = v, c.now()
	if st, err := c.getState(ctx, key); err == nil {
		d.State = st
	} else {
		return err
	}
	var fc forecastDoc
	if err := c.getDoc(ctx, key, DocForecast, &fc); err == nil {
		d.Forecast, d.ForecastAt = fc.Months, fc.At
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	var bd budgetsDoc
	if err := c.getDoc(ctx, key, DocBudgets, &bd); err == nil {
		d.Budgets, d.BudgetsAt = bd.Budgets, bd.At
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	c.dataset.Store(d)
	return nil
}

type forecastDoc struct {
	At     time.Time       `json:"at"`
	Months []ForecastMonth `json:"months"`
}

type budgetsDoc struct {
	At      time.Time `json:"at"`
	Budgets []Budget  `json:"budgets"`
}

func (c *Collector) getDoc(ctx context.Context, key, doc string, v any) error {
	b, err := c.Store.GetDoc(ctx, key, doc)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (c *Collector) putDoc(ctx context.Context, key, doc string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return c.Store.PutDoc(ctx, key, doc, b)
}

func (c *Collector) getState(ctx context.Context, key string) (State, error) {
	var st State
	err := c.getDoc(ctx, key, DocState, &st)
	if errors.Is(err, ErrNotFound) {
		return State{V: 1}, nil
	}
	return st, err
}

// RefreshNow reads what is due from the provider and reloads the dataset.
// Run calls it on schedule; tests and tools call it directly.
func (c *Collector) RefreshNow(ctx context.Context) error {
	c.init()
	if err := c.identify(ctx); err != nil {
		return err
	}
	id := *c.identity.Load()
	c.mu.Lock()
	defer c.mu.Unlock()
	key := id.Key()
	st, err := c.getState(ctx, key)
	if err != nil {
		return err
	}
	now := c.now()
	st.V, st.LastAttempt = 1, now
	err = c.refresh(ctx, key, &st, now)
	result := ResultOK
	switch {
	case err == nil:
		st.LastError, st.LastRefresh, st.Failures = "", c.now(), 0
	case errors.Is(err, ErrRequestCap):
		result = ResultCapped
		st.LastError = fmt.Sprintf("stopped at the daily request cap (%d requests); the rest is read tomorrow", c.MaxRequestsPerDay)
		st.Failures++
	default:
		result = ResultError
		st.LastError = err.Error()
		st.Failures++
	}
	if c.OnRefresh != nil && ctx.Err() == nil {
		c.OnRefresh(result)
	}
	for _, w := range st.Warnings {
		c.Logger.Warn("finops: refresh incomplete", "warning", w)
	}
	if perr := c.putDoc(context.WithoutCancel(ctx), key, DocState, st); perr != nil && err == nil {
		err = perr
	}
	if lerr := c.load(context.WithoutCancel(ctx), id); lerr != nil && err == nil {
		err = lerr
	}
	return err
}

// refresh runs one plan. Each query's rows replace what was stored for its
// range, so a failure part-way keeps everything read before it.
func (c *Collector) refresh(ctx context.Context, key string, st *State, now time.Time) error {
	p := planRefresh(now, *st, c.MaxHistory)
	cost := func(q Query) (Result, error) {
		left := c.MaxRequestsPerDay - st.requestsOn(now)
		if left <= 0 {
			return Result{}, ErrRequestCap
		}
		q.MaxRequests = left
		res, err := c.Source.Costs(ctx, q)
		st.countRequests(now, res.Requests)
		if c.OnRequests != nil {
			c.OnRequests(res.Requests)
		}
		return res, err
	}

	// Monthly: record types first (the totals), then the breakdowns.
	for i, t := range p.monthly {
		res, err := cost(Query{Group: t.group, Granularity: Month, Start: t.from, End: t.to, ExcludeCredits: t.group != ByRecordType})
		if errors.Is(err, ErrHistoryLimit) && i == 0 && p.history > ProviderHistoryMonths {
			// The account serves less history: remember, and read what it serves.
			st.HistoryMonths, st.HistoryCheckedAt = ProviderHistoryMonths, now
			c.Logger.Info("finops: the account serves 14 months of history (turn on multi-year data in Cost Explorer for more)")
			return c.refresh(ctx, key, st, now)
		}
		if err != nil {
			return fmt.Errorf("monthly %s: %w", t.group, err)
		}
		if err := c.Store.Replace(ctx, key, t.cube, Month, t.from, t.replaceEnd, rowsOf(res.Lines, t.cube, Month)); err != nil {
			return err
		}
		if i == 0 {
			if st.From.IsZero() || t.from.Before(st.From) {
				st.From = t.from
			}
			st.Through = p.tomorrow
			if p.history >= c.MaxHistory {
				// Served all it was asked for: no limit known.
				st.HistoryMonths, st.HistoryCheckedAt = 0, now
			}
		}
	}
	if p.recheck != "" {
		st.Recheck = p.recheck
	}

	// Daily: totals, then services by category.
	for i, t := range p.daily {
		res, err := cost(Query{Group: t.group, Granularity: Day, Start: t.from, End: t.to, ExcludeCredits: t.group != ByRecordType})
		if err != nil {
			return fmt.Errorf("daily %s: %w", t.group, err)
		}
		if err := c.Store.Replace(ctx, key, t.cube, Day, t.from, t.replaceEnd, rowsOf(res.Lines, t.cube, Day)); err != nil {
			return err
		}
		if i == len(p.daily)-1 {
			if st.DailyFrom.IsZero() || t.from.Before(st.DailyFrom) {
				st.DailyFrom = t.from
			}
			st.DailyThrough = p.tomorrow
			st.CategoryVersion = CategoryVersion
		}
	}
	if err := c.Store.PruneDays(ctx, key, p.pruneBefore); err != nil {
		return err
	}
	if st.DailyFrom.Before(p.pruneBefore) && !st.DailyFrom.IsZero() {
		st.DailyFrom = p.pruneBefore
	}
	st.FinalThrough = p.finalThrough

	// The forecast to the year's end (one request), then the budgets (free).
	// Neither failing spoils the cost data: each is a warning, the previous
	// one is kept, and nothing is retried before the next refresh.
	st.Warnings = nil
	if st.requestsOn(now) >= c.MaxRequestsPerDay {
		return ErrRequestCap
	}
	months, n, err := c.Source.Forecast(ctx, p.forecastFrom, p.forecastTo)
	st.countRequests(now, n)
	if c.OnRequests != nil {
		c.OnRequests(n)
	}
	switch {
	case errors.Is(err, ErrNoForecast):
		if err := c.putDoc(ctx, key, DocForecast, forecastDoc{At: now}); err != nil {
			return err
		}
	case err != nil:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st.Warnings = append(st.Warnings, "forecast: "+err.Error())
	default:
		if err := c.putDoc(ctx, key, DocForecast, forecastDoc{At: now, Months: months}); err != nil {
			return err
		}
	}
	budgets, err := c.Source.Budgets(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		st.Warnings = append(st.Warnings, "budgets: "+err.Error())
		return nil
	}
	return c.putDoc(ctx, key, DocBudgets, budgetsDoc{At: now, Budgets: budgets})
}

// rowsOf turns a query's lines into rows of cube; service × usage type
// lines are folded into service × category for the daily cube.
func rowsOf(lines []Line, cube Cube, g Granularity) []Row {
	if cube != CubeServiceCategory {
		out := make([]Row, 0, len(lines))
		for _, l := range lines {
			out = append(out, Row{Cube: cube, Granularity: g, Start: l.Start.UTC(), Dim1: l.Dim1, Dim2: l.Dim2, Amount: l.Amount, Currency: l.Currency})
		}
		return out
	}
	type k struct {
		start        time.Time
		service, cat string
		currency     string
	}
	sum := map[k]float64{}
	var order []k
	for _, l := range lines {
		key := k{l.Start.UTC(), l.Dim1, CategoryOf(l.Dim1, l.Dim2), l.Currency}
		if _, ok := sum[key]; !ok {
			order = append(order, key)
		}
		sum[key] += l.Amount
	}
	out := make([]Row, 0, len(order))
	for _, key := range order {
		out = append(out, Row{Cube: cube, Granularity: g, Start: key.start, Dim1: key.service, Dim2: key.cat, Amount: sum[key], Currency: key.currency})
	}
	return out
}

// sleepCtx waits d or until ctx ends, reporting whether it waited.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

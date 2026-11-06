package api

// The cost reports' routes (docs/finops.md): summary, breakdown, trend and
// daily detail of the whole cloud account by calendar month, quarter or
// year, its budgets, the category table and the source's state. Every route
// needs ViewCosts cluster-wide: the reports cover the account, not a
// namespace.

import (
	"net/http"
	"time"

	"github.com/ByronGary/kunion/internal/auth"
	"github.com/ByronGary/kunion/internal/finops"
)

// FinOpsService is the cost reports' data: cmd/server's finops.Collector,
// or the demo's static account.
type FinOpsService interface {
	// Dataset is the account's data as last loaded (nil before the first
	// load).
	Dataset() *finops.Dataset
	Status() finops.Status
}

const (
	finopsSummaryRoute    = "GET /api/v1/finops/summary"
	finopsBreakdownRoute  = "GET /api/v1/finops/breakdown"
	finopsTrendRoute      = "GET /api/v1/finops/trend"
	finopsDailyRoute      = "GET /api/v1/finops/daily"
	finopsBudgetsRoute    = "GET /api/v1/finops/budgets"
	finopsCategoriesRoute = "GET /api/v1/finops/categories"
	finopsSourcesRoute    = "GET /api/v1/finops/sources"
)

// maxTrendMonths bounds a trend's range.
const maxTrendMonths = 60

func (s *Server) finopsRoutes(mux *http.ServeMux, t time.Duration) {
	s.route(mux, finopsSummaryRoute, "finops_summary", t, s.finopsSummary)
	s.route(mux, finopsBreakdownRoute, "finops_breakdown", t, s.finopsBreakdown)
	s.route(mux, finopsTrendRoute, "finops_trend", t, s.finopsTrend)
	s.route(mux, finopsDailyRoute, "finops_daily", t, s.finopsDaily)
	s.route(mux, finopsBudgetsRoute, "finops_budgets", t, s.finopsBudgets)
	s.route(mux, finopsCategoriesRoute, "finops_categories", t, s.finopsCategories)
	s.route(mux, finopsSourcesRoute, "finops_sources", t, s.finopsSources)
}

// infoFinOps is /info's finops field.
type infoFinOps struct {
	Provider string `json:"provider,omitempty"`
	// Ready: cost data has been read and the reports have something to show.
	Ready bool `json:"ready"`
}

func (s *Server) infoFinOps() *infoFinOps {
	if s.FinOps == nil {
		return nil
	}
	i := &infoFinOps{}
	if d := s.FinOps.Dataset(); d != nil {
		i.Provider, i.Ready = d.Identity.Provider, !d.Empty()
	}
	return i
}

// finopsMeta tells every report which account and how fresh it is.
type finopsMeta struct {
	Provider        string    `json:"provider"`
	Account         string    `json:"account"`
	LastRefresh     time.Time `json:"lastRefresh,omitzero"`
	From            time.Time `json:"from,omitzero"`
	Through         time.Time `json:"through,omitzero"`
	OtherCurrencies []string  `json:"otherCurrencies,omitempty"`
}

func metaOf(d *finops.Dataset) finopsMeta {
	return finopsMeta{Provider: d.Identity.Provider, Account: d.Identity.Account, LastRefresh: d.State.LastRefresh,
		From: d.From(), Through: d.Through(), OtherCurrencies: d.Others}
}

// mayCosts answers 403 unless the caller holds ViewCosts.
func (s *Server) mayCosts(w http.ResponseWriter, r *http.Request) bool {
	if !s.can(r, auth.ViewCosts) {
		writeError(w, http.StatusForbidden, "cost reports need get on costs.kunion.io (the KUnion costs viewer role)")
		return false
	}
	return true
}

// finopsData returns the dataset, or answers 403 or 503.
func (s *Server) finopsData(w http.ResponseWriter, r *http.Request) (*finops.Dataset, bool) {
	if !s.mayCosts(w, r) {
		return nil, false
	}
	w.Header().Set("Cache-Control", "private, no-cache")
	d := s.FinOps.Dataset()
	if d == nil {
		body := map[string]any{"error": "cost data is not loaded yet"}
		if st := s.FinOps.Status(); st.IdentityError != "" {
			body["error"] = "cannot read the cloud account's costs: " + st.IdentityError
		}
		retryAfter(w, 30*time.Second)
		writeJSON(w, http.StatusServiceUnavailable, body)
		return nil, false
	}
	return d, true
}

// periodParams reads period, at and compare.
func (s *Server) periodParams(w http.ResponseWriter, r *http.Request) (finops.Period, string, bool) {
	q := r.URL.Query()
	p, err := finops.ParsePeriod(q.Get("period"), q.Get("at"), s.now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return finops.Period{}, "", false
	}
	how := q.Get("compare")
	switch how {
	case "":
		how = finops.ComparePrevious
	case finops.ComparePrevious, finops.CompareYear:
	default:
		writeError(w, http.StatusBadRequest, "compare must be previous or year")
		return finops.Period{}, "", false
	}
	return p, how, true
}

// groupParam reads by, one of allowed (the first is the default).
func groupParam(w http.ResponseWriter, r *http.Request, allowed ...string) (string, bool) {
	by := r.URL.Query().Get("by")
	if by == "" {
		return allowed[0], true
	}
	for _, a := range allowed {
		if by == a {
			return by, true
		}
	}
	msg := "by must be one of"
	for i, a := range allowed {
		if i > 0 {
			msg += ","
		}
		msg += " " + a
	}
	writeError(w, http.StatusBadRequest, msg)
	return "", false
}

// monthParam reads a "2026-10" month parameter (def when empty).
func monthParam(w http.ResponseWriter, r *http.Request, name string, def time.Time) (time.Time, bool) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return finops.MonthStart(def), true
	}
	p, err := finops.ParsePeriod("month", raw, def)
	if err != nil {
		writeError(w, http.StatusBadRequest, name+": "+err.Error())
		return time.Time{}, false
	}
	return p.Start, true
}

type summaryResponse struct {
	finops.Summary
	Meta finopsMeta `json:"meta"`
}

func (s *Server) finopsSummary(w http.ResponseWriter, r *http.Request) {
	d, ok := s.finopsData(w, r)
	if !ok {
		return
	}
	p, how, ok := s.periodParams(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, summaryResponse{Summary: finops.Summarize(d, p, how, s.now()), Meta: metaOf(d)})
}

type breakdownResponse struct {
	finops.BreakdownReport
	Meta finopsMeta `json:"meta"`
}

func (s *Server) finopsBreakdown(w http.ResponseWriter, r *http.Request) {
	d, ok := s.finopsData(w, r)
	if !ok {
		return
	}
	p, how, ok := s.periodParams(w, r)
	if !ok {
		return
	}
	by, ok := groupParam(w, r, finops.GroupCategory, finops.GroupService, finops.GroupRegion)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, breakdownResponse{BreakdownReport: finops.Breakdown(d, p, how, by, s.now()), Meta: metaOf(d)})
}

type trendResponse struct {
	finops.TrendReport
	Meta finopsMeta `json:"meta"`
}

// finopsTrend serves months from..to (default: the 13 months to this one).
func (s *Server) finopsTrend(w http.ResponseWriter, r *http.Request) {
	d, ok := s.finopsData(w, r)
	if !ok {
		return
	}
	now := s.now()
	to, ok := monthParam(w, r, "to", now)
	if !ok {
		return
	}
	from, ok := monthParam(w, r, "from", to.AddDate(0, -12, 0))
	if !ok {
		return
	}
	if to.Before(from) {
		writeError(w, http.StatusBadRequest, "from must not be after to")
		return
	}
	if from.AddDate(0, maxTrendMonths, 0).Before(to.AddDate(0, 1, 0)) {
		writeError(w, http.StatusBadRequest, "a trend covers at most 60 months")
		return
	}
	by, ok := groupParam(w, r, finops.GroupCategory, finops.GroupService)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, trendResponse{TrendReport: finops.Trend(d, from, to, by, now), Meta: metaOf(d)})
}

type dailyResponse struct {
	finops.DailyReport
	Meta finopsMeta `json:"meta"`
}

func (s *Server) finopsDaily(w http.ResponseWriter, r *http.Request) {
	d, ok := s.finopsData(w, r)
	if !ok {
		return
	}
	now := s.now()
	m, ok := monthParam(w, r, "month", now)
	if !ok {
		return
	}
	by, ok := groupParam(w, r, finops.GroupCategory, finops.GroupService)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, dailyResponse{DailyReport: finops.Daily(d, finops.PeriodOf(finops.KindMonth, m), by, now), Meta: metaOf(d)})
}

type budgetsResponse struct {
	finops.BudgetsReport
	Meta finopsMeta `json:"meta"`
}

func (s *Server) finopsBudgets(w http.ResponseWriter, r *http.Request) {
	d, ok := s.finopsData(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, budgetsResponse{BudgetsReport: finops.BudgetReport(d), Meta: metaOf(d)})
}

// categoriesResponse mirrors web/src/types.ts FinOpsCategories.
type categoriesResponse struct {
	Version    int                `json:"version"`
	Categories []finops.Category  `json:"categories"`
	UsageRules []finops.UsageRule `json:"usageRules"`
}

func (s *Server) finopsCategories(w http.ResponseWriter, r *http.Request) {
	if !s.mayCosts(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, categoriesResponse{Version: finops.CategoryVersion, Categories: finops.Categories, UsageRules: finops.UsageRules})
}

// sourcesResponse mirrors web/src/types.ts FinOpsSources.
type sourcesResponse struct {
	finops.Status
	// Meta is left out before the first load.
	Meta *finopsMeta `json:"meta,omitempty"`
}

func (s *Server) finopsSources(w http.ResponseWriter, r *http.Request) {
	if !s.mayCosts(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	resp := sourcesResponse{Status: s.FinOps.Status()}
	if d := s.FinOps.Dataset(); d != nil {
		m := metaOf(d)
		resp.Meta = &m
	}
	writeJSON(w, http.StatusOK, resp)
}

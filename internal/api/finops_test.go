package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ByronGary/kunion/internal/finops"
)

var finopsNow = time.Date(2026, 11, 5, 15, 0, 0, 0, time.UTC)

// testCosts is a small account: September to November 5, monthly, and
// November daily.
func testCosts() finops.Static {
	m := func(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }
	row := func(cube finops.Cube, g finops.Granularity, start, d1, d2 string, v float64) finops.Row {
		return finops.Row{Cube: cube, Granularity: g, Start: m(start), Dim1: d1, Dim2: d2, Amount: v, Currency: "USD"}
	}
	var rows []finops.Row
	for _, x := range []struct {
		month          string
		ec2, ebs, cred float64
	}{{"2026-09-01", 115.06, 9.76, 0}, {"2026-10-01", 61.83, 9.82, -5}, {"2026-11-01", 6.96, 1.06, 0}} {
		rows = append(rows,
			row(finops.CubeRecordType, finops.Month, x.month, "Usage", "", x.ec2+x.ebs),
			row(finops.CubeServiceUsage, finops.Month, x.month, finops.ServiceEC2Compute, "BoxUsage:t3.large", x.ec2),
			row(finops.CubeServiceUsage, finops.Month, x.month, finops.ServiceEC2Other, "EBS:VolumeUsage.gp3", x.ebs),
			row(finops.CubeServiceRegion, finops.Month, x.month, finops.ServiceEC2Compute, "us-east-1", x.ec2),
			row(finops.CubeServiceRegion, finops.Month, x.month, finops.ServiceEC2Other, "us-east-1", x.ebs))
		if x.cred != 0 {
			rows = append(rows, row(finops.CubeRecordType, finops.Month, x.month, finops.RecordCredit, "", x.cred))
		}
	}
	for d := 1; d <= 5; d++ {
		day := m("2026-11-01").AddDate(0, 0, d-1).Format("2006-01-02")
		rows = append(rows, row(finops.CubeRecordType, finops.Day, day, "Usage", "", 1.6),
			row(finops.CubeServiceCategory, finops.Day, day, finops.ServiceEC2Compute, finops.CatCompute, 1.39),
			row(finops.CubeServiceCategory, finops.Day, day, finops.ServiceEC2Other, finops.CatStorage, 0.21))
	}
	d := finops.NewDataset(finops.Identity{Provider: "aws", Account: "111122223333", ARN: "arn:aws:iam::111122223333:role/kunion"}, rows)
	d.State = finops.State{From: m("2026-09-01"), Through: m("2026-11-06"), DailyFrom: m("2026-11-01"), DailyThrough: m("2026-11-06"), LastRefresh: finopsNow}
	d.Budgets = []finops.Budget{{Name: "Overall", Type: "COST", TimeUnit: "MONTHLY", Limit: 90, Actual: 8.02, Forecast: 81, HasForecast: true,
		History: []finops.BudgetPeriod{{Start: m("2026-09-01"), End: m("2026-10-01"), Budgeted: 90, Actual: 124.82}}}}
	return finops.Static{D: d, S: finops.Status{Identity: &d.Identity, MaxRequestsPerDay: 100}}
}

func finopsServer(svc FinOpsService) *Server {
	return &Server{FinOps: svc, Now: func() time.Time { return finopsNow }}
}

func fetch(t *testing.T, h http.Handler, path string, out any) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if out != nil && rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	return rec
}

func TestFinOpsRoutes(t *testing.T) {
	h := finopsServer(testCosts()).Handler()

	var sum summaryResponse
	if rec := fetch(t, h, "/api/v1/finops/summary?period=month&at=2026-10", &sum); rec.Code != 200 {
		t.Fatalf("summary %d %s", rec.Code, rec.Body)
	}
	// October has no budget history in this account: no budget line.
	if sum.Total != 66.65 || sum.CompareTotal == nil || *sum.CompareTotal != 124.82 || sum.Meta.Account != "111122223333" || len(sum.Budgets) != 0 {
		t.Errorf("summary %+v", sum)
	}
	var sep summaryResponse
	if fetch(t, h, "/api/v1/finops/summary?at=2026-09", &sep); len(sep.Budgets) != 1 || sep.Budgets[0].State != finops.BudgetOver {
		t.Errorf("September budgets %+v", sep.Budgets)
	}
	if rec := fetch(t, h, "/api/v1/finops/summary", &sum); rec.Code != 200 || !sum.Period.Current || sum.Period.At != "2026-11" {
		t.Errorf("default period %+v", sum.Period)
	}
	var q summaryResponse
	if fetch(t, h, "/api/v1/finops/summary?period=quarter&compare=year", &q); q.Period.At != "2026-Q4" || q.Compare.At != "2025-Q4" || !q.Compare.NoData {
		t.Errorf("quarter %+v vs %+v", q.Period, q.Compare)
	}

	var b breakdownResponse
	if rec := fetch(t, h, "/api/v1/finops/breakdown?at=2026-10&by=service", &b); rec.Code != 200 || len(b.Rows) != 2 || b.Credits != -5 || b.Total != 66.65 {
		t.Errorf("breakdown %d %+v", rec.Code, b)
	}
	if fetch(t, h, "/api/v1/finops/breakdown?at=2026-10", &b); b.By != finops.GroupCategory || b.Rows[0].Key != finops.CatCompute {
		t.Errorf("by category %+v", b.Rows)
	}

	var tr trendResponse
	if rec := fetch(t, h, "/api/v1/finops/trend?from=2026-08&to=2026-11&by=service", &tr); rec.Code != 200 || len(tr.Months) != 4 || tr.Net[0] != nil || tr.Net[1] == nil {
		t.Errorf("trend %d %+v", rec.Code, tr)
	}
	if fetch(t, h, "/api/v1/finops/trend", &tr); len(tr.Months) != 13 {
		t.Errorf("default trend %d months", len(tr.Months))
	}

	var dy dailyResponse
	if rec := fetch(t, h, "/api/v1/finops/daily?month=2026-11", &dy); rec.Code != 200 || len(dy.Days) != 5 || len(dy.Series) != 2 {
		t.Errorf("daily %d %+v", rec.Code, dy)
	}

	var bud budgetsResponse
	if fetch(t, h, "/api/v1/finops/budgets", &bud); len(bud.Budgets) != 1 || bud.Budgets[0].Breaches != 1 {
		t.Errorf("budgets %+v", bud)
	}
	var cats categoriesResponse
	if fetch(t, h, "/api/v1/finops/categories", &cats); len(cats.Categories) < 9 || len(cats.UsageRules) == 0 {
		t.Errorf("categories %+v", cats)
	}
	var src sourcesResponse
	if rec := fetch(t, h, "/api/v1/finops/sources", &src); rec.Code != 200 || src.Identity == nil || src.Meta == nil || src.MaxRequestsPerDay != 100 {
		t.Errorf("sources %d %+v", rec.Code, src)
	}
	var info infoResponse
	if fetch(t, h, "/api/v1/info", &info); info.FinOps == nil || !info.FinOps.Ready || info.FinOps.Provider != "aws" || !info.Capabilities["costs"] {
		t.Errorf("info %+v caps %v", info.FinOps, info.Capabilities)
	}

	for _, bad := range []string{
		"/api/v1/finops/summary?period=week", "/api/v1/finops/summary?at=2026-13", "/api/v1/finops/summary?compare=last",
		"/api/v1/finops/breakdown?by=tag", "/api/v1/finops/trend?by=region", "/api/v1/finops/trend?from=2026-11&to=2026-01",
		"/api/v1/finops/trend?from=2020-01&to=2026-01", "/api/v1/finops/daily?month=nope",
	} {
		if rec := fetch(t, h, bad, nil); rec.Code != 400 {
			t.Errorf("%s = %d, want 400", bad, rec.Code)
		}
	}
}

func TestFinOpsNotLoaded(t *testing.T) {
	msg := "STS GetCallerIdentity: no credentials"
	h := finopsServer(finops.Static{S: finops.Status{IdentityError: msg}}).Handler()
	rec := fetch(t, h, "/api/v1/finops/summary", nil)
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), msg) || rec.Header().Get("Retry-After") == "" {
		t.Errorf("summary before load: %d %s", rec.Code, rec.Body)
	}
	if rec := fetch(t, h, "/api/v1/finops/sources", nil); rec.Code != 200 {
		t.Errorf("sources before load: %d", rec.Code)
	}
	var info infoResponse
	if fetch(t, h, "/api/v1/info", &info); info.FinOps == nil || info.FinOps.Ready {
		t.Errorf("info %+v", info.FinOps)
	}
	// Off: no routes, no info.
	off := (&Server{}).Handler()
	if rec := fetch(t, off, "/api/v1/finops/summary", nil); rec.Code != 404 {
		t.Errorf("off: %d", rec.Code)
	}
}

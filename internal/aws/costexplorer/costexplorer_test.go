package costexplorer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"

	"github.com/ByronGary/kunion/internal/finops"
)

// fakeAWS answers Cost Explorer, Budgets and STS on one server, checking
// each request is signed for its service.
type fakeAWS struct {
	t        *testing.T
	mu       sync.Mutex
	arn      string
	ceCalls  []map[string]any
	pages    []string // GetCostAndUsage answers in order
	errFirst string   // error body (with code) for the first CE call
	errCode  int
	// histWindows are the [start, end) epoch seconds of each budget history
	// request.
	histWindows [][2]float64
}

func (f *fakeAWS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	auth := r.Header.Get("Authorization")
	target := r.Header.Get("X-Amz-Target")
	signedFor := func(service string) {
		if !strings.Contains(auth, "/us-east-1/"+service+"/aws4_request") {
			f.t.Errorf("%s: not signed for %s: %q", target, service, auth)
		}
	}
	switch {
	case strings.HasPrefix(target, TargetPrefix+"."):
		signedFor(SigningName)
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		f.ceCalls = append(f.ceCalls, in)
		if f.errFirst != "" {
			w.WriteHeader(f.errCode)
			_, _ = io.WriteString(w, f.errFirst)
			f.errFirst = ""
			return
		}
		switch strings.TrimPrefix(target, TargetPrefix+".") {
		case "GetCostAndUsage":
			if len(f.pages) == 0 {
				f.t.Error("unexpected GetCostAndUsage")
				_, _ = io.WriteString(w, `{}`)
				return
			}
			_, _ = io.WriteString(w, f.pages[0])
			f.pages = f.pages[1:]
		case "GetCostForecast":
			_, _ = io.WriteString(w, `{"Total":{"Amount":"100","Unit":"USD"},"ForecastResultsByTime":[
				{"TimePeriod":{"Start":"2026-11-01","End":"2026-12-01"},"MeanValue":"60.5","PredictionIntervalLowerBound":"50","PredictionIntervalUpperBound":"70"},
				{"TimePeriod":{"Start":"2026-12-01","End":"2027-01-01"},"MeanValue":"39.5"}]}`)
		}
	case strings.HasPrefix(target, BudgetsTarget+"."):
		signedFor(BudgetsSigningName)
		switch strings.TrimPrefix(target, BudgetsTarget+".") {
		case "DescribeBudgets":
			if !strings.Contains(string(body), `"AccountId":"111122223333"`) {
				f.t.Errorf("DescribeBudgets body %s", body)
			}
			_, _ = io.WriteString(w, `{"Budgets":[
				{"BudgetName":"Overall","BudgetType":"COST","TimeUnit":"MONTHLY","BudgetLimit":{"Amount":"90.0","Unit":"USD"},
				 "CalculatedSpend":{"ActualSpend":{"Amount":"12.5","Unit":"USD"},"ForecastedSpend":{"Amount":"81","Unit":"USD"}}},
				{"BudgetName":"Lab","BudgetType":"COST","TimeUnit":"MONTHLY","BudgetLimit":{"Amount":"10","Unit":"USD"},"CostFilters":{"TagKeyValue":["user:Project$lab"]}},
				{"BudgetName":"Hours","BudgetType":"USAGE","TimeUnit":"MONTHLY","BudgetLimit":{"Amount":"700","Unit":"Hrs"}}]}`)
		case "DescribeBudgetPerformanceHistory":
			var in struct {
				TimePeriod struct{ Start, End float64 }
			}
			_ = json.Unmarshal(body, &in)
			f.histWindows = append(f.histWindows, [2]float64{in.TimePeriod.Start, in.TimePeriod.End})
			_, _ = io.WriteString(w, `{"BudgetPerformanceHistory":{"BudgetedAndActualAmountsList":[
				{"BudgetedAmount":{"Amount":"90","Unit":"USD"},"ActualAmount":{"Amount":"128.6","Unit":"USD"},"TimePeriod":{"Start":1788220800,"End":1790812800}}]}}`)
		}
	default:
		signedFor(STSSigningName)
		form, _ := url.ParseQuery(string(body))
		if form.Get("Action") != "GetCallerIdentity" {
			f.t.Errorf("STS body %s", body)
		}
		_, _ = io.WriteString(w, `<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult>
			<Arn>`+f.arn+`</Arn><UserId>X</UserId><Account>111122223333</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`)
	}
}

func newTest(t *testing.T, f *fakeAWS) *Source {
	t.Helper()
	f.t = t
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	s, err := New(context.Background(), Options{Endpoint: srv.URL, BudgetsEndpoint: srv.URL, STSEndpoint: srv.URL,
		Credentials: credentials.NewStaticCredentialsProvider("AKIDTEST", "secret", ""), QPS: 1000,
		Now: func() time.Time { return now }, Sleep: func(ctx context.Context, d time.Duration) bool { return ctx.Err() == nil }})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIdentity(t *testing.T) {
	f := &fakeAWS{arn: "arn:aws:iam::111122223333:root"}
	s := newTest(t, f)
	id, err := s.Identity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if id.Account != "111122223333" || !id.Root || id.Key() != "aws:111122223333" {
		t.Errorf("identity %+v", id)
	}
	f.arn = "arn:aws:sts::111122223333:assumed-role/kunion/x"
	if id, _ := s.Identity(context.Background()); id.Root {
		t.Error("an assumed role is not root")
	}
}

func TestCostsPagesAndFilter(t *testing.T) {
	f := &fakeAWS{pages: []string{
		`{"ResultsByTime":[{"TimePeriod":{"Start":"2026-10-01","End":"2026-11-01"},"Groups":[
			{"Keys":["EC2 - Other","USE1-NatGateway-Hours"],"Metrics":{"UnblendedCost":{"Amount":"33.48","Unit":"USD"}}},
			{"Keys":["Amazon Elastic Compute Cloud - Compute","BoxUsage:t3.large"],"Metrics":{"UnblendedCost":{"Amount":"61.83","Unit":"USD"}}}]}],
		  "NextPageToken":"p2"}`,
		`{"ResultsByTime":[{"TimePeriod":{"Start":"2026-11-01","End":"2026-11-06"},"Groups":[
			{"Keys":["Amazon Elastic Compute Cloud - Compute","BoxUsage:t3.large"],"Metrics":{"UnblendedCost":{"Amount":"6.96","Unit":"USD"}}},
			{"Keys":["Bad","Amount"],"Metrics":{"UnblendedCost":{"Amount":"NaN","Unit":"USD"}}}]}]}`,
	}}
	s := newTest(t, f)
	res, err := s.Costs(context.Background(), finops.Query{Group: finops.ByServiceUsage, Granularity: finops.Month,
		Start: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), End: time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC), ExcludeCredits: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 2 || len(res.Lines) != 3 || res.Lines[0].Dim2 != "USE1-NatGateway-Hours" || res.Lines[2].Amount != 6.96 {
		t.Errorf("result %+v", res)
	}
	first := f.ceCalls[0]
	if first["Granularity"] != "MONTHLY" || first["TimePeriod"].(map[string]any)["End"] != "2026-11-06" {
		t.Errorf("request %v", first)
	}
	if b, _ := json.Marshal(first["Filter"]); string(b) != `{"Not":{"Dimensions":{"Key":"RECORD_TYPE","Values":["Credit","Refund"]}}}` {
		t.Errorf("filter %s", b)
	}
	if b, _ := json.Marshal(first["GroupBy"]); !strings.Contains(string(b), `"USAGE_TYPE"`) {
		t.Errorf("group by %s", b)
	}
	if f.ceCalls[1]["NextPageToken"] != "p2" {
		t.Errorf("second page %v", f.ceCalls[1])
	}
}

func TestCostsCapAndErrors(t *testing.T) {
	ctx := context.Background()
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	q := finops.Query{Group: finops.ByRecordType, Granularity: finops.Day, Start: day, End: day.AddDate(0, 0, 5), MaxRequests: 1}
	f := &fakeAWS{pages: []string{`{"ResultsByTime":[],"NextPageToken":"more"}`}}
	s := newTest(t, f)
	res, err := s.Costs(ctx, q)
	if !errors.Is(err, finops.ErrRequestCap) || res.Requests != 1 || f.ceCalls[0]["Granularity"] != "DAILY" || f.ceCalls[0]["Filter"] != nil {
		t.Errorf("cap: %v %+v %v", err, res, f.ceCalls)
	}

	f = &fakeAWS{errCode: 400, errFirst: `{"__type":"ValidationException","message":"You haven't enabled historical data beyond 14 months."}`}
	s = newTest(t, f)
	if _, err := s.Costs(ctx, finops.Query{Group: finops.ByRecordType, Granularity: finops.Month, Start: day.AddDate(-3, 0, 0), End: day}); !errors.Is(err, finops.ErrHistoryLimit) {
		t.Errorf("history: %v", err)
	}

	// Cost Explorer's rate limit is retried; each try is a request.
	f = &fakeAWS{errCode: 400, errFirst: `{"__type":"LimitExceededException","message":"Rate exceeded"}`,
		pages: []string{`{"ResultsByTime":[{"TimePeriod":{"Start":"2026-11-01","End":"2026-11-02"},"Groups":[{"Keys":["Usage"],"Metrics":{"UnblendedCost":{"Amount":"1","Unit":"USD"}}}]}]}`}}
	s = newTest(t, f)
	q.MaxRequests = 0
	res, err = s.Costs(ctx, q)
	if err != nil || res.Requests != 2 || len(res.Lines) != 1 || res.Lines[0].Dim1 != "Usage" {
		t.Errorf("rate limit: %v %+v", err, res)
	}

	f = &fakeAWS{errCode: 400, errFirst: `{"__type":"AccessDeniedException","message":"not authorized to perform: ce:GetCostAndUsage"}`}
	s = newTest(t, f)
	if _, err := s.Costs(ctx, q); err == nil || !strings.Contains(err.Error(), "ce:GetCostAndUsage") {
		t.Errorf("access denied: %v", err)
	}
}

func TestForecast(t *testing.T) {
	s := newTest(t, &fakeAWS{})
	months, n, err := s.Forecast(context.Background(), time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || n != 1 || len(months) != 2 {
		t.Fatalf("%v %d %+v", err, n, months)
	}
	if months[0].Mean != 60.5 || months[0].Low != 50 || months[0].High != 70 || !months[0].Start.Equal(time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)) || !months[0].IncludesActual {
		t.Errorf("November %+v", months[0])
	}
	if months[1].Low != 39.5 || months[1].High != 39.5 || months[1].Currency != "USD" || months[1].IncludesActual {
		t.Errorf("December %+v", months[1])
	}
	// Cost Explorer gives the first period from the month's first day, as the fake does.
	if months, _, err := s.Forecast(context.Background(), time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); err != nil || !months[0].IncludesActual || months[1].IncludesActual {
		t.Errorf("month-aligned answer: %v %+v", err, months)
	}
	// Asked from the 1st, the month holds no spend yet: a plain forecast.
	if months, _, _ := s.Forecast(context.Background(), time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)); months[0].IncludesActual {
		t.Errorf("from the 1st: %+v", months[0])
	}
	f := &fakeAWS{errCode: 400, errFirst: `{"__type":"DataUnavailableException","message":"Insufficient amount of historical data"}`}
	s = newTest(t, f)
	if _, _, err := s.Forecast(context.Background(), time.Now(), time.Now().AddDate(0, 1, 0)); !errors.Is(err, finops.ErrNoForecast) {
		t.Errorf("no forecast: %v", err)
	}
}

func TestBudgets(t *testing.T) {
	s := newTest(t, &fakeAWS{arn: "arn:aws:iam::111122223333:root"})
	bs, err := s.Budgets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(bs) != 3 || bs[2].Name != "Overall" {
		t.Fatalf("budgets %+v", bs)
	}
	o := bs[2]
	if o.Limit != 90 || o.Actual != 12.5 || !o.HasForecast || o.Forecast != 81 || o.Filtered || len(o.History) != 1 {
		t.Errorf("Overall %+v", o)
	}
	if h := o.History[0]; h.Actual != 128.6 || !h.Start.Equal(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("history %+v", h)
	}
	if !bs[1].Filtered || bs[0].Type != "USAGE" || bs[0].History != nil {
		t.Errorf("Lab %+v, Hours %+v", bs[1], bs[0])
	}
}

func TestBudgetHistoryWindow(t *testing.T) {
	f := &fakeAWS{arn: "arn:aws:iam::111122223333:root"}
	s := newTest(t, f) // now: 5 November 2026
	if _, err := s.Identity(context.Background()); err != nil {
		t.Fatal(err)
	}
	epoch := func(y int, m time.Month) float64 { return float64(time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).Unix()) }
	// AWS Budgets answers within the last 12 months only.
	cases := []struct {
		unit string
		want [][2]float64
	}{
		{"MONTHLY", [][2]float64{{epoch(2025, 11), epoch(2026, 11)}}},
		{"QUARTERLY", [][2]float64{{epoch(2026, 1), epoch(2026, 10)}}},
		{"ANNUALLY", nil}, // no whole year starts inside the window
		{"DAILY", nil},
	}
	for _, c := range cases {
		f.histWindows = nil
		if _, err := s.history(context.Background(), "b", c.unit); err != nil {
			t.Fatal(err)
		}
		if len(f.histWindows) != len(c.want) || (len(c.want) == 1 && f.histWindows[0] != c.want[0]) {
			t.Errorf("%s: windows %v, want %v", c.unit, f.histWindows, c.want)
		}
	}
}

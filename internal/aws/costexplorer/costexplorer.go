// Package costexplorer is KUnion's AWS cost source (finops.Source): AWS Cost
// Explorer for cost and forecasts, AWS Budgets for budgets and STS for the
// account's identity, each called as a SigV4-signed request (AWS JSON 1.1,
// or the query protocol for STS) so no service SDK module is needed. Every
// call is read-only.
//
// Cost Explorer charges for each request (a page counts as one), which is
// why every query reports the requests it made and stops at its cap.
package costexplorer

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/ByronGary/kunion/internal/aws/awsjson"
	"github.com/ByronGary/kunion/internal/awsauth"
	"github.com/ByronGary/kunion/internal/finops"
)

// Protocol constants.
const (
	SigningName        = "ce"
	TargetPrefix       = "AWSInsightsIndexService"
	BudgetsSigningName = "budgets"
	BudgetsTarget      = "AWSBudgetServiceGateway"
	STSSigningName     = "sts"
	// DefaultRegion is where Cost Explorer and Budgets answer for the aws
	// partition.
	DefaultRegion = "us-east-1"
	// DefaultQPS paces calls (Cost Explorer allows a few per second).
	DefaultQPS = 1.0
	// throttleRetries is how often a query is retried after Cost Explorer's
	// LimitExceededException (its rate limit).
	throttleRetries = 3
)

// Options configures New.
type Options struct {
	// Region signs and addresses the services: us-east-1 (default), or
	// cn-northwest-1 for the China partition.
	Region  string
	Profile string
	// Endpoint, BudgetsEndpoint and STSEndpoint override the service URLs
	// (VPC endpoints, tests).
	Endpoint, BudgetsEndpoint, STSEndpoint string
	// Credentials replaces the SDK's default chain (tests).
	Credentials aws.CredentialsProvider
	// Base sends the signed requests; default http.DefaultTransport.
	Base http.RoundTripper
	QPS  float64
	// Now and Sleep are the clock (tests).
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) bool
	// OnThrottle is told of each throttled answer.
	OnThrottle func()
}

// Source reads one account's cost. It implements finops.Source.
type Source struct {
	ce      *awsjson.Client
	budgets *awsjson.Client
	sts     *http.Client
	stsURL  string
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) bool
	account string // learned from Identity, for Budgets
}

var _ finops.Source = (*Source)(nil)

// New returns a source. Like awsauth.New it only reads local
// configuration; credentials are fetched by the first call.
func New(ctx context.Context, o Options) (*Source, error) {
	region := o.Region
	if region == "" {
		region = DefaultRegion
	}
	suffix := "amazonaws.com"
	if strings.HasPrefix(region, "cn-") {
		suffix = "amazonaws.com.cn"
	}
	signer := func(service, endpoint string) (*awsauth.Transport, error) {
		return awsauth.New(ctx, endpoint, awsauth.Options{Region: region, Profile: o.Profile, Service: service, Base: o.Base, Credentials: o.Credentials, Now: o.Now})
	}
	ceT, err := signer(SigningName, o.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("costexplorer: %w", err)
	}
	bT, err := signer(BudgetsSigningName, o.BudgetsEndpoint)
	if err != nil {
		return nil, fmt.Errorf("costexplorer: %w", err)
	}
	sT, err := signer(STSSigningName, o.STSEndpoint)
	if err != nil {
		return nil, fmt.Errorf("costexplorer: %w", err)
	}
	qps := o.QPS
	if qps <= 0 {
		qps = DefaultQPS
	}
	lim := awsjson.NewLimiter(qps)
	if o.Now != nil {
		lim.Now = o.Now
	}
	if o.Sleep != nil {
		lim.Sleep = o.Sleep
	}
	s := &Source{now: o.Now, sleep: o.Sleep}
	if s.now == nil {
		s.now = time.Now
	}
	if s.sleep == nil {
		s.sleep = awsjson.SleepCtx
	}
	endpoint := o.Endpoint
	if endpoint == "" {
		endpoint = "https://ce." + region + "." + suffix
	}
	s.ce = &awsjson.Client{Endpoint: endpoint, Target: TargetPrefix, ContentType: awsjson.JSON11,
		HTTP: &http.Client{Transport: ceT, Timeout: 60 * time.Second}, Limiter: lim, Sleep: o.Sleep, OnThrottle: o.OnThrottle}
	bEndpoint := o.BudgetsEndpoint
	if bEndpoint == "" {
		bEndpoint = "https://budgets." + suffix
		if suffix != "amazonaws.com" {
			bEndpoint = "https://budgets." + region + "." + suffix
		}
	}
	s.budgets = &awsjson.Client{Endpoint: bEndpoint, Target: BudgetsTarget, ContentType: awsjson.JSON11,
		HTTP: &http.Client{Transport: bT, Timeout: 30 * time.Second}, Sleep: o.Sleep, OnThrottle: o.OnThrottle}
	s.stsURL = o.STSEndpoint
	if s.stsURL == "" {
		s.stsURL = "https://sts." + region + "." + suffix
	}
	s.sts = &http.Client{Transport: sT, Timeout: 30 * time.Second}
	return s, nil
}

// ---- Identity ----

type callerIdentity struct {
	Result struct {
		Arn     string `xml:"Arn"`
		Account string `xml:"Account"`
	} `xml:"GetCallerIdentityResult"`
}

// Identity asks STS who the credentials are (free).
func (s *Source) Identity(ctx context.Context) (finops.Identity, error) {
	body := url.Values{"Action": {"GetCallerIdentity"}, "Version": {"2011-06-15"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.stsURL, "/")+"/", strings.NewReader(body))
	if err != nil {
		return finops.Identity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	resp, err := s.sts.Do(req)
	if err != nil {
		return finops.Identity{}, fmt.Errorf("STS GetCallerIdentity: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return finops.Identity{}, fmt.Errorf("STS GetCallerIdentity: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Code    string `xml:"Code"`
				Message string `xml:"Message"`
			} `xml:"Error"`
		}
		_ = xml.Unmarshal(b, &e)
		return finops.Identity{}, fmt.Errorf("STS GetCallerIdentity: HTTP %d %s: %s", resp.StatusCode, e.Error.Code, e.Error.Message)
	}
	var out callerIdentity
	if err := xml.Unmarshal(b, &out); err != nil || out.Result.Account == "" {
		return finops.Identity{}, fmt.Errorf("STS GetCallerIdentity: unreadable answer")
	}
	s.account = out.Result.Account
	return finops.Identity{Provider: "aws", Account: out.Result.Account, ARN: out.Result.Arn, Root: strings.HasSuffix(out.Result.Arn, ":root")}, nil
}

// ---- Costs ----

type dateInterval struct {
	Start string `json:"Start"`
	End   string `json:"End"`
}

type groupDef struct {
	Type string `json:"Type"`
	Key  string `json:"Key"`
}

type dimensionValues struct {
	Key    string   `json:"Key"`
	Values []string `json:"Values"`
}

type expression struct {
	Not        *expression      `json:"Not,omitempty"`
	Dimensions *dimensionValues `json:"Dimensions,omitempty"`
}

type getCostAndUsageInput struct {
	TimePeriod    dateInterval `json:"TimePeriod"`
	Granularity   string       `json:"Granularity"`
	Metrics       []string     `json:"Metrics"`
	GroupBy       []groupDef   `json:"GroupBy"`
	Filter        *expression  `json:"Filter,omitempty"`
	NextPageToken string       `json:"NextPageToken,omitempty"`
}

type metricValue struct {
	Amount string `json:"Amount"`
	Unit   string `json:"Unit"`
}

type getCostAndUsageOutput struct {
	ResultsByTime []struct {
		TimePeriod dateInterval `json:"TimePeriod"`
		Groups     []struct {
			Keys    []string               `json:"Keys"`
			Metrics map[string]metricValue `json:"Metrics"`
		} `json:"Groups"`
	} `json:"ResultsByTime"`
	NextPageToken string `json:"NextPageToken"`
}

const metric = "UnblendedCost"

var groupings = map[finops.Grouping][]groupDef{
	finops.ByRecordType:    {{Type: "DIMENSION", Key: "RECORD_TYPE"}},
	finops.ByServiceUsage:  {{Type: "DIMENSION", Key: "SERVICE"}, {Type: "DIMENSION", Key: "USAGE_TYPE"}},
	finops.ByServiceRegion: {{Type: "DIMENSION", Key: "SERVICE"}, {Type: "DIMENSION", Key: "REGION"}},
}

// Costs answers one query with GetCostAndUsage, page by page.
func (s *Source) Costs(ctx context.Context, q finops.Query) (finops.Result, error) {
	gb, ok := groupings[q.Group]
	if !ok {
		return finops.Result{}, fmt.Errorf("costexplorer: unknown grouping %q", q.Group)
	}
	in := getCostAndUsageInput{
		TimePeriod:  dateInterval{Start: q.Start.UTC().Format(time.DateOnly), End: q.End.UTC().Format(time.DateOnly)},
		Granularity: "MONTHLY", Metrics: []string{metric}, GroupBy: gb,
	}
	if q.Granularity == finops.Day {
		in.Granularity = "DAILY"
	}
	if q.ExcludeCredits {
		in.Filter = &expression{Not: &expression{Dimensions: &dimensionValues{Key: "RECORD_TYPE", Values: []string{finops.RecordCredit, finops.RecordRefund}}}}
	}
	var res finops.Result
	for {
		if q.MaxRequests > 0 && res.Requests >= q.MaxRequests {
			return res, finops.ErrRequestCap
		}
		var out getCostAndUsageOutput
		err := s.call(ctx, "GetCostAndUsage", in, &out, &res.Requests)
		if err != nil {
			return res, mapError("GetCostAndUsage", err)
		}
		for _, r := range out.ResultsByTime {
			start, err := time.Parse(time.DateOnly, r.TimePeriod.Start)
			if err != nil {
				return res, fmt.Errorf("costexplorer: GetCostAndUsage: bad period %q", r.TimePeriod.Start)
			}
			for _, g := range r.Groups {
				m, ok := g.Metrics[metric]
				if !ok {
					continue
				}
				amount, err := strconv.ParseFloat(m.Amount, 64)
				if err != nil || math.IsNaN(amount) || math.IsInf(amount, 0) {
					continue
				}
				l := finops.Line{Start: start, Amount: amount, Currency: m.Unit}
				if len(g.Keys) > 0 {
					l.Dim1 = g.Keys[0]
				}
				if len(g.Keys) > 1 {
					l.Dim2 = g.Keys[1]
				}
				res.Lines = append(res.Lines, l)
			}
		}
		if out.NextPageToken == "" {
			return res, nil
		}
		in.NextPageToken = out.NextPageToken
	}
}

// call makes one Cost Explorer request, counting it, and retries Cost
// Explorer's rate limit (LimitExceededException) with a doubling wait.
func (s *Source) call(ctx context.Context, op string, in, out any, requests *int) error {
	wait := 2 * time.Second
	for attempt := 0; ; attempt++ {
		*requests++
		err := s.ce.Do(ctx, op, in, out)
		if awsjson.Code(err) != "LimitExceededException" || attempt >= throttleRetries {
			return err
		}
		if s.ce.OnThrottle != nil {
			s.ce.OnThrottle()
		}
		if !s.sleep(ctx, wait) {
			return ctx.Err()
		}
		wait *= 2
	}
}

// mapError turns Cost Explorer's answers into finops errors.
func mapError(op string, err error) error {
	var e *awsjson.Error
	if errors.As(err, &e) {
		msg := strings.ToLower(e.Message)
		switch {
		case e.Code == "ValidationException" && (strings.Contains(msg, "historical data") || strings.Contains(msg, "beyond 14 months")):
			return fmt.Errorf("%w: %s", finops.ErrHistoryLimit, e.Message)
		case e.Code == "DataUnavailableException":
			return fmt.Errorf("%w: %s", finops.ErrNoForecast, e.Message)
		case awsjson.IsAccessDenied(err):
			return fmt.Errorf("costexplorer: %s: access denied (the role needs ce:%s): %w", op, op, err)
		}
	}
	return fmt.Errorf("costexplorer: %s: %w", op, err)
}

// ---- Forecast ----

type getCostForecastInput struct {
	TimePeriod              dateInterval `json:"TimePeriod"`
	Metric                  string       `json:"Metric"`
	Granularity             string       `json:"Granularity"`
	PredictionIntervalLevel int          `json:"PredictionIntervalLevel"`
}

type getCostForecastOutput struct {
	Total                 metricValue `json:"Total"`
	ForecastResultsByTime []struct {
		TimePeriod                   dateInterval `json:"TimePeriod"`
		MeanValue                    string       `json:"MeanValue"`
		PredictionIntervalLowerBound string       `json:"PredictionIntervalLowerBound"`
		PredictionIntervalUpperBound string       `json:"PredictionIntervalUpperBound"`
	} `json:"ForecastResultsByTime"`
}

// Forecast asks GetCostForecast for unblended cost per month (one request,
// an 80% prediction interval).
func (s *Source) Forecast(ctx context.Context, start, end time.Time) ([]finops.ForecastMonth, int, error) {
	in := getCostForecastInput{
		TimePeriod: dateInterval{Start: start.UTC().Format(time.DateOnly), End: end.UTC().Format(time.DateOnly)},
		Metric:     "UNBLENDED_COST", Granularity: "MONTHLY", PredictionIntervalLevel: 80,
	}
	var out getCostForecastOutput
	n := 0
	if err := s.call(ctx, "GetCostForecast", in, &out, &n); err != nil {
		return nil, n, mapError("GetCostForecast", err)
	}
	var months []finops.ForecastMonth
	for _, r := range out.ForecastResultsByTime {
		st, err := time.Parse(time.DateOnly, r.TimePeriod.Start)
		if err != nil {
			continue
		}
		mean := parseAmount(r.MeanValue)
		low, high := parseAmount(r.PredictionIntervalLowerBound), parseAmount(r.PredictionIntervalUpperBound)
		if r.PredictionIntervalLowerBound == "" {
			low = mean
		}
		if r.PredictionIntervalUpperBound == "" {
			high = mean
		}
		// The month the forecast starts in comes back as its whole total,
		// spend to date included (it matches AWS Budgets' month-end forecast).
		// Its period may be given from the request's start or from the
		// month's first day, so the month is matched, not the date.
		includes := finops.MonthStart(st).Equal(finops.MonthStart(start)) && start.UTC().Day() != 1
		months = append(months, finops.ForecastMonth{Start: finops.MonthStart(st), Mean: mean, Low: low, High: high, Currency: out.Total.Unit, IncludesActual: includes})
	}
	return months, n, nil
}

func parseAmount(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// ---- Budgets ----

type spend struct {
	Amount string `json:"Amount"`
	Unit   string `json:"Unit"`
}

type budget struct {
	BudgetName      string              `json:"BudgetName"`
	BudgetType      string              `json:"BudgetType"`
	TimeUnit        string              `json:"TimeUnit"`
	BudgetLimit     *spend              `json:"BudgetLimit"`
	CostFilters     map[string][]string `json:"CostFilters"`
	FilterExpress   map[string]any      `json:"FilterExpression"`
	CalculatedSpend *struct {
		ActualSpend     *spend `json:"ActualSpend"`
		ForecastedSpend *spend `json:"ForecastedSpend"`
	} `json:"CalculatedSpend"`
}

type describeBudgetsOutput struct {
	Budgets   []budget `json:"Budgets"`
	NextToken string   `json:"NextToken"`
}

type epochInterval struct {
	Start awsjson.Seconds `json:"Start"`
	End   awsjson.Seconds `json:"End"`
}

type performanceOutput struct {
	History struct {
		List []struct {
			Budgeted   *spend        `json:"BudgetedAmount"`
			Actual     *spend        `json:"ActualAmount"`
			TimePeriod epochInterval `json:"TimePeriod"`
		} `json:"BudgetedAndActualAmountsList"`
	} `json:"BudgetPerformanceHistory"`
	NextToken string `json:"NextToken"`
}

// budgetHistory is how far back a budget's performance is read: AWS
// Budgets answers only within the last 12 months.
const budgetHistory = 12

// Budgets lists the account's budgets (free), with each cost budget's
// performance over the last 13 periods.
func (s *Source) Budgets(ctx context.Context) ([]finops.Budget, error) {
	if s.account == "" {
		if _, err := s.Identity(ctx); err != nil {
			return nil, err
		}
	}
	var out []finops.Budget
	token := ""
	for page := 0; page < 20; page++ {
		in := map[string]any{"AccountId": s.account, "MaxResults": 100}
		if token != "" {
			in["NextToken"] = token
		}
		var resp describeBudgetsOutput
		if err := s.budgets.Do(ctx, "DescribeBudgets", in, &resp); err != nil {
			if awsjson.Code(err) == "NotFoundException" {
				return []finops.Budget{}, nil // no budgets
			}
			if awsjson.IsAccessDenied(err) {
				return nil, fmt.Errorf("budgets: DescribeBudgets: access denied (the role needs budgets:ViewBudget): %w", err)
			}
			return nil, fmt.Errorf("budgets: DescribeBudgets: %w", err)
		}
		for _, b := range resp.Budgets {
			fb := finops.Budget{Name: b.BudgetName, Type: b.BudgetType, TimeUnit: b.TimeUnit, Filtered: len(b.CostFilters) > 0 || len(b.FilterExpress) > 0}
			if b.BudgetLimit != nil {
				fb.Limit, fb.Currency = parseAmount(b.BudgetLimit.Amount), b.BudgetLimit.Unit
			}
			if cs := b.CalculatedSpend; cs != nil {
				if cs.ActualSpend != nil {
					fb.Actual = parseAmount(cs.ActualSpend.Amount)
				}
				if cs.ForecastedSpend != nil {
					fb.Forecast, fb.HasForecast = parseAmount(cs.ForecastedSpend.Amount), true
				}
			}
			if fb.Type == "COST" {
				h, err := s.history(ctx, b.BudgetName, b.TimeUnit)
				if err != nil {
					return nil, err
				}
				fb.History = h
			}
			out = append(out, fb)
		}
		if resp.NextToken == "" {
			break
		}
		token = resp.NextToken
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if out == nil {
		out = []finops.Budget{}
	}
	return out, nil
}

// history reads a budget's budgeted and actual amounts per period.
func (s *Source) history(ctx context.Context, name, unit string) ([]finops.BudgetPeriod, error) {
	now := s.now().UTC()
	earliest := finops.MonthStart(now).AddDate(0, -budgetHistory, 0)
	// From the first period of the budget's length that starts inside the
	// window, up to the current one (whose spend Describe already gave).
	var from, to time.Time
	switch unit {
	case "MONTHLY":
		from, to = earliest, finops.MonthStart(now)
	case "QUARTERLY":
		from, to = finops.PeriodOf(finops.KindQuarter, earliest).Start, finops.PeriodOf(finops.KindQuarter, now).Start
		if from.Before(earliest) {
			from = from.AddDate(0, 3, 0)
		}
	case "ANNUALLY":
		from, to = finops.PeriodOf(finops.KindYear, earliest).Start, finops.PeriodOf(finops.KindYear, now).Start
		if from.Before(earliest) {
			from = from.AddDate(1, 0, 0)
		}
	default:
		return nil, nil
	}
	if !from.Before(to) {
		return nil, nil
	}
	var out []finops.BudgetPeriod
	token := ""
	for page := 0; page < 10; page++ {
		in := map[string]any{"AccountId": s.account, "BudgetName": name, "MaxResults": 100,
			"TimePeriod": epochInterval{Start: awsjson.At(from), End: awsjson.At(to)}}
		if token != "" {
			in["NextToken"] = token
		}
		var resp performanceOutput
		if err := s.budgets.Do(ctx, "DescribeBudgetPerformanceHistory", in, &resp); err != nil {
			if awsjson.Code(err) == "NotFoundException" {
				return nil, nil
			}
			return nil, fmt.Errorf("budgets: DescribeBudgetPerformanceHistory %s: %w", name, err)
		}
		for _, p := range resp.History.List {
			bp := finops.BudgetPeriod{Start: finops.DayStart(p.TimePeriod.Start.Time()), End: finops.DayStart(p.TimePeriod.End.Time())}
			if p.Budgeted != nil {
				bp.Budgeted = parseAmount(p.Budgeted.Amount)
			}
			if p.Actual != nil {
				bp.Actual = parseAmount(p.Actual.Amount)
			}
			out = append(out, bp)
		}
		if resp.NextToken == "" {
			break
		}
		token = resp.NextToken
	}
	return out, nil
}

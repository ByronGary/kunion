package demo

import (
	"context"
	"hash/fnv"
	"math"
	"sort"
	"time"

	"github.com/ByronGary/kunion/internal/finops"
)

// DemoAccount is the demo's AWS account (AWS's documentation example ID).
const DemoAccount = "111122223333"

// demoMeter is one line of the demo account's bill: monthly cost at the
// account's start, growing by growth a month, from start months back to end
// months back (0: still running), spread over the days with a weekday
// pattern.
type demoMeter struct {
	service, usage, region, record string
	monthly, growth                float64
	from, to                       int // months before now; to 0: running
	weekday                        bool
	// spike adds monthly extra in the month spikeAt months back.
	spike   float64
	spikeAt int
}

// demoMonths is how much history the demo account has.
const demoMonths = 26

var demoMeters = []demoMeter{
	{service: finops.ServiceEC2Compute, usage: "BoxUsage:m6i.xlarge", region: "us-east-1", monthly: 1450, growth: 0.025, from: demoMonths, weekday: true},
	{service: finops.ServiceEC2Compute, usage: "SpotUsage:c6i.2xlarge", region: "us-east-1", monthly: 260, growth: 0.04, from: 18, weekday: true},
	{service: finops.ServiceEC2Compute, usage: "EU-BoxUsage:m6i.large", region: "eu-west-1", monthly: 180, growth: 0.02, from: 12},
	{service: finops.ServiceEC2Other, usage: "EBS:VolumeUsage.gp3", region: "us-east-1", monthly: 190, growth: 0.02, from: demoMonths},
	{service: finops.ServiceEC2Other, usage: "EBS:SnapshotUsage", region: "us-east-1", monthly: 45, growth: 0.03, from: demoMonths},
	{service: finops.ServiceEC2Other, usage: "NatGateway-Hours", region: "us-east-1", monthly: 98, growth: 0, from: demoMonths},
	{service: finops.ServiceEC2Other, usage: "NatGateway-Bytes", region: "us-east-1", monthly: 70, growth: 0.03, from: demoMonths, weekday: true, spike: 610, spikeAt: 2},
	{service: finops.ServiceEC2Other, usage: "DataTransfer-Regional-Bytes", region: "us-east-1", monthly: 60, growth: 0.03, from: demoMonths, weekday: true},
	{service: "Amazon Elastic Container Service for Kubernetes", usage: "USE1-AmazonEKS-Hours:perCluster", region: "us-east-1", monthly: 146, from: demoMonths},
	{service: "Amazon EC2 Container Registry (ECR)", usage: "USE1-TimedStorage-ByteHrs", region: "us-east-1", monthly: 18, growth: 0.03, from: demoMonths},
	{service: "Amazon Relational Database Service", usage: "USE1-Multi-AZUsage:db.r6g.large", region: "us-east-1", monthly: 620, from: demoMonths},
	{service: "Amazon Relational Database Service", usage: "USE1-RDS:Multi-AZ-GP3-Storage", region: "us-east-1", monthly: 95, growth: 0.02, from: demoMonths},
	{service: "Amazon ElastiCache", usage: "USE1-NodeUsage:cache.r6g.large", region: "us-east-1", monthly: 205, from: 20},
	{service: "Amazon DynamoDB", usage: "USE1-TimedStorage-ByteHrs", region: "us-east-1", monthly: 22, growth: 0.04, from: demoMonths},
	{service: "Amazon Simple Storage Service", usage: "USE1-TimedStorage-ByteHrs", region: "us-east-1", monthly: 120, growth: 0.035, from: demoMonths},
	{service: "Amazon Simple Storage Service", usage: "USE1-Requests-Tier1", region: "us-east-1", monthly: 24, growth: 0.03, from: demoMonths, weekday: true},
	{service: "Amazon CloudFront", usage: "US-DataTransfer-Out-Bytes", region: "global", monthly: 110, growth: 0.03, from: demoMonths, weekday: true},
	{service: "Elastic Load Balancing", usage: "USE1-LoadBalancerUsage", region: "us-east-1", monthly: 48, from: demoMonths},
	{service: "Elastic Load Balancing", usage: "USE1-LCUUsage", region: "us-east-1", monthly: 32, growth: 0.03, from: demoMonths, weekday: true},
	{service: "Amazon Virtual Private Cloud", usage: "USE1-PublicIPv4:InUseAddress", region: "us-east-1", monthly: 36, from: 21},
	{service: "Amazon Route 53", usage: "HostedZone", region: "global", monthly: 9, from: demoMonths},
	{service: "AmazonCloudWatch", usage: "USE1-TimedStorage-ByteHrs", region: "us-east-1", monthly: 85, growth: 0.025, from: demoMonths},
	{service: "AWS Key Management Service", usage: "USE1-KMS-Keys", region: "us-east-1", monthly: 11, from: demoMonths},
	{service: "AWS Secrets Manager", usage: "USE1-AWSSecretsManager-Secrets", region: "us-east-1", monthly: 7, from: demoMonths},
	{service: "Amazon GuardDuty", usage: "USE1-PaidEventsAnalyzed", region: "us-east-1", monthly: 38, growth: 0.02, from: 15},
	{service: "AWS Lambda", usage: "USE1-Lambda-GB-Second", region: "us-east-1", monthly: 28, growth: 0.04, from: demoMonths, weekday: true},
	{service: "Amazon Athena", usage: "USE1-DataScannedInTB", region: "us-east-1", monthly: 16, growth: 0.05, from: 14, weekday: true},
	{service: "AWS Glue", usage: "USE1-ETL-DPU-Hour", region: "us-east-1", monthly: 24, growth: 0.04, from: 14, weekday: true},
	{service: "Claude Sonnet 4.5 (Amazon Bedrock Edition)", usage: "USE1-MP:USE1_InputTokenCount-Units", region: "us-east-1", monthly: 70, growth: 0.32, from: 5, weekday: true},
	{service: "Amazon Bedrock", usage: "USE1-Guardrails-Units", region: "us-east-1", monthly: 6, growth: 0.2, from: 5, weekday: true},
	{service: "AWS Support (Business)", usage: "Dollar", region: "global", monthly: 290, growth: 0.02, from: demoMonths},
	{service: "Tax", usage: "Tax", region: "global", record: finops.RecordTax, monthly: 0},
	// Startup credits that ran out, and one refund.
	{service: finops.ServiceEC2Compute, usage: "BoxUsage:m6i.xlarge", region: "us-east-1", record: finops.RecordCredit, monthly: -500, from: demoMonths, to: demoMonths - 8},
	{service: "Amazon Relational Database Service", usage: "USE1-Multi-AZUsage:db.r6g.large", region: "us-east-1", record: finops.RecordRefund, monthly: 0, spike: -120, spikeAt: 5},
}

// demoCost is a synthetic Cost Explorer for the demo account.
type demoCost struct {
	now   time.Time // the demo's real now; queries never see past today
	start time.Time // first month of the account
}

func (s *demoCost) Identity(context.Context) (finops.Identity, error) {
	return finops.Identity{Provider: "aws", Account: DemoAccount, ARN: "arn:aws:sts::" + DemoAccount + ":assumed-role/kunion-costs/kunion"}, nil
}

// monthsBack is how many months before the demo's now day falls.
func (s *demoCost) monthsBack(day time.Time) int {
	n := finops.MonthStart(s.now)
	m := finops.MonthStart(day)
	return (n.Year()-m.Year())*12 + int(n.Month()-m.Month())
}

// amount is meter m's cost on day (tax is booked by taxFor).
func (s *demoCost) amount(i int, m demoMeter, day time.Time) float64 {
	if m.record == finops.RecordTax || day.Before(s.start) {
		return 0
	}
	back := s.monthsBack(day)
	monthly := 0.0
	if back <= m.from && (m.to == 0 || back > m.to) {
		monthly = m.monthly * math.Pow(1+m.growth, float64(m.from-back))
	}
	if m.spike != 0 && back == m.spikeAt {
		monthly += m.spike
	}
	if monthly == 0 {
		return 0
	}
	days := float64(time.Date(day.Year(), day.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day())
	v := monthly / days
	if m.weekday {
		switch day.Weekday() {
		case time.Saturday, time.Sunday:
			v *= 0.72
		default:
			v *= 1.11
		}
	}
	return v * (1 + costNoise(i, day)*0.06)
}

// taxFor is a month's sales tax, booked on its first day: 6% of the
// month's charges.
func (s *demoCost) taxFor(month time.Time) float64 {
	var v float64
	end := month.AddDate(0, 1, 0)
	for day := month; day.Before(end); day = day.AddDate(0, 0, 1) {
		for i, m := range demoMeters {
			if m.record == "" {
				v += s.amount(i, m, day)
			}
		}
	}
	return v * 0.06
}

// costNoise is a stable value in [-1, 1] for meter i on day.
func costNoise(i int, day time.Time) float64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte{byte(i), byte(day.Year() >> 8), byte(day.Year()), byte(day.Month()), byte(day.Day())})
	return float64(h.Sum32()%2001)/1000 - 1
}

func (s *demoCost) Costs(_ context.Context, q finops.Query) (finops.Result, error) {
	type key struct {
		start      time.Time
		dim1, dim2 string
	}
	sum := map[key]float64{}
	end := q.End
	if limit := finops.DayStart(s.now).AddDate(0, 0, 1); end.After(limit) {
		end = limit
	}
	taxed := map[time.Time]float64{}
	for day := q.Start; day.Before(end); day = day.AddDate(0, 0, 1) {
		bucket := day
		if q.Granularity == finops.Month {
			bucket = finops.MonthStart(day)
		}
		for i, m := range demoMeters {
			record := m.record
			if record == "" {
				record = "Usage"
			}
			if q.ExcludeCredits && (record == finops.RecordCredit || record == finops.RecordRefund) {
				continue
			}
			v := s.amount(i, m, day)
			if record == finops.RecordTax {
				if day.Day() != 1 || day.Before(s.start) {
					continue
				}
				if _, ok := taxed[day]; !ok {
					taxed[day] = s.taxFor(day)
				}
				v = taxed[day]
			}
			if v == 0 {
				continue
			}
			var k key
			switch q.Group {
			case finops.ByRecordType:
				k = key{bucket, record, ""}
			case finops.ByServiceUsage:
				k = key{bucket, m.service, m.usage}
			default:
				k = key{bucket, m.service, m.region}
			}
			sum[k] += v
		}
	}
	lines := make([]finops.Line, 0, len(sum))
	for k, v := range sum {
		lines = append(lines, finops.Line{Start: k.start, Dim1: k.dim1, Dim2: k.dim2, Amount: v, Currency: "USD"})
	}
	sort.Slice(lines, func(i, j int) bool {
		if !lines[i].Start.Equal(lines[j].Start) {
			return lines[i].Start.Before(lines[j].Start)
		}
		if lines[i].Dim1 != lines[j].Dim1 {
			return lines[i].Dim1 < lines[j].Dim1
		}
		return lines[i].Dim2 < lines[j].Dim2
	})
	return finops.Result{Lines: lines, Requests: 1 + len(lines)/2000}, nil
}

// Forecast projects the last two weeks' daily spend over the rest of each
// month, growing like the account does.
func (s *demoCost) Forecast(ctx context.Context, start, end time.Time) ([]finops.ForecastMonth, int, error) {
	res, _ := s.Costs(ctx, finops.Query{Group: finops.ByRecordType, Granularity: finops.Day, Start: start.AddDate(0, 0, -14), End: start})
	var last14 float64
	for _, l := range res.Lines {
		if l.Dim1 != finops.RecordCredit && l.Dim1 != finops.RecordRefund && l.Dim1 != finops.RecordTax {
			last14 += l.Amount
		}
	}
	daily := last14 / 14
	var out []finops.ForecastMonth
	for m := finops.MonthStart(start); m.Before(end); m = m.AddDate(0, 1, 0) {
		from := m
		if start.After(m) {
			from = start
		}
		days := m.AddDate(0, 1, 0).Sub(from).Hours() / 24
		k := s.monthsBack(m)
		mean := daily * days * math.Pow(1.025, float64(-k))
		if from.Equal(m) {
			mean *= 1.06 // tax on the 1st
		}
		out = append(out, finops.ForecastMonth{Start: m, Mean: mean, Low: mean * 0.93, High: mean * 1.08, Currency: "USD"})
	}
	return out, 1, nil
}

// Budgets: a monthly production budget the account sometimes breaks, a
// quarterly one, a team budget (filtered by tag) and a usage budget.
func (s *demoCost) Budgets(ctx context.Context) ([]finops.Budget, error) {
	cur := finops.MonthStart(s.now)
	monthTotal := func(m time.Time) float64 {
		res, _ := s.Costs(ctx, finops.Query{Group: finops.ByRecordType, Granularity: finops.Month, Start: m, End: m.AddDate(0, 1, 0)})
		var v float64
		for _, l := range res.Lines {
			v += l.Amount
		}
		return v
	}
	prod := finops.Budget{Name: "Production", Type: "COST", TimeUnit: "MONTHLY", Limit: 8000, Currency: "USD", HasForecast: true}
	for k := 13; k >= 1; k-- {
		m := cur.AddDate(0, -k, 0)
		prod.History = append(prod.History, finops.BudgetPeriod{Start: m, End: m.AddDate(0, 1, 0), Budgeted: 8000, Actual: monthTotal(m)})
	}
	prod.Actual = monthTotal(cur)
	fc, _, _ := s.Forecast(ctx, finops.DayStart(s.now), cur.AddDate(0, 1, 0))
	prod.Forecast = prod.Actual
	if len(fc) > 0 {
		prod.Forecast += fc[0].Mean
	}
	q := finops.PeriodOf(finops.KindQuarter, s.now)
	quarter := finops.Budget{Name: "Cloud, quarterly", Type: "COST", TimeUnit: "QUARTERLY", Limit: 24000, Currency: "USD"}
	for k := 4; k >= 1; k-- {
		qs := q.Start.AddDate(0, -3*k, 0)
		var v float64
		for i := 0; i < 3; i++ {
			v += monthTotal(qs.AddDate(0, i, 0))
		}
		quarter.History = append(quarter.History, finops.BudgetPeriod{Start: qs, End: qs.AddDate(0, 3, 0), Budgeted: 24000, Actual: v})
	}
	for m := q.Start; !m.After(cur); m = m.AddDate(0, 1, 0) {
		quarter.Actual += monthTotal(m)
	}
	data := finops.Budget{Name: "Data team", Type: "COST", TimeUnit: "MONTHLY", Limit: 150, Currency: "USD", Filtered: true, Actual: 96, Forecast: 141, HasForecast: true}
	hours := finops.Budget{Name: "EC2 instance hours", Type: "USAGE", TimeUnit: "MONTHLY", Limit: 9000, Currency: "Hrs", Actual: 1650}
	return []finops.Budget{quarter, data, hours, prod}, nil
}

// NewFinOps returns the demo account's cost reports: the real collector
// reading the synthetic Cost Explorer into a memory store, refreshed as if
// it had run on the 12th of each of the last 13 months (so daily detail
// reaches back a year) and once now.
func NewFinOps(ctx context.Context, now time.Time) (*finops.Collector, error) {
	now = now.UTC()
	src := &demoCost{now: now, start: finops.MonthStart(now).AddDate(0, -demoMonths, 0)}
	// The first refresh is a year back; its history reaches the account's
	// first month.
	history := demoMonths - (finops.DailyMonths - 1) + 1
	c := &finops.Collector{Source: src, Store: finops.NewMemoryStore(), MaxHistory: history, MaxRequestsPerDay: 1000}
	at := now
	c.Now = func() time.Time { return at }
	for k := finops.DailyMonths - 1; k >= 1; k-- {
		m := finops.MonthStart(now).AddDate(0, -k, 0)
		at = time.Date(m.Year(), m.Month(), 12, 9, 0, 0, 0, time.UTC)
		if err := c.RefreshNow(ctx); err != nil {
			return nil, err
		}
	}
	at = now
	if err := c.RefreshNow(ctx); err != nil {
		return nil, err
	}
	c.Now = nil
	return c, nil
}

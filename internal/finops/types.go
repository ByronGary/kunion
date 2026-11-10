// Package finops builds KUnion's cost reports: what a whole cloud account
// spent by month, quarter and year, by category, service and region, with
// forecasts and budgets (docs/finops.md).
//
// A Source (internal/aws/costexplorer for AWS) answers cost queries; the
// Collector reads them on a schedule into a Store (Postgres in production,
// so history outlives the provider's own window) and keeps the account's
// Dataset in memory; the report functions (Summarize, Breakdown, Trend,
// Daily, BudgetReport) derive every answer from a Dataset. The package is
// stdlib only and never writes to the cloud account.
//
// All amounts are unblended cost in the account's billing currency.
// Periods are calendar months, quarters (Q1 is January to March) and years,
// in UTC, as the providers bill them.
package finops

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Cube is one grouping of the account's cost that KUnion keeps. Providers
// group by at most two dimensions per query, so each report reads the cube
// that answers it.
type Cube string

const (
	// CubeServiceUsage is service × usage type, monthly, credits and
	// refunds left out: categories and the service drill-down.
	CubeServiceUsage Cube = "service_usage"
	// CubeServiceRegion is service × region, monthly, credits and refunds
	// left out: the region breakdown.
	CubeServiceRegion Cube = "service_region"
	// CubeRecordType is record type (usage, tax, credit, refund, fees …),
	// monthly and daily: the account's total, and its credits, refunds and
	// tax lines.
	CubeRecordType Cube = "record_type"
	// CubeServiceCategory is service × category, daily, credits and refunds
	// left out. It is read as service × usage type and folded into
	// categories when stored, so daily history stays small.
	CubeServiceCategory Cube = "service_category"
)

// Granularity is the length of one row's period.
type Granularity string

const (
	Day   Granularity = "day"
	Month Granularity = "month"
)

// Row is one stored amount: a cube's two dimensions over one day or month.
type Row struct {
	Cube        Cube        `json:"cube"`
	Granularity Granularity `json:"granularity"`
	// Start is UTC midnight of the day, or of the month's first day.
	Start    time.Time `json:"start"`
	Dim1     string    `json:"dim1"`
	Dim2     string    `json:"dim2,omitempty"`
	Amount   float64   `json:"amount"`
	Currency string    `json:"currency"`
}

// Grouping is what a cost query groups by.
type Grouping string

const (
	ByServiceUsage  Grouping = "service_usage"
	ByServiceRegion Grouping = "service_region"
	ByRecordType    Grouping = "record_type"
)

// Query asks a Source for unblended cost over [Start, End) (UTC dates).
type Query struct {
	Group       Grouping
	Granularity Granularity
	Start, End  time.Time
	// ExcludeCredits leaves credit and refund record types out.
	ExcludeCredits bool
	// MaxRequests caps the provider requests (pages) this query may make;
	// past it the Source answers ErrRequestCap. 0 does not cap.
	MaxRequests int
}

// Line is one amount a Source answered: Dim1 and Dim2 are the query's two
// dimensions (Dim2 is empty for ByRecordType).
type Line struct {
	Start    time.Time
	Dim1     string
	Dim2     string
	Amount   float64
	Currency string
}

// Result is a cost query's answer and how many provider requests it took.
type Result struct {
	Lines    []Line
	Requests int
}

// Identity is who KUnion is to the provider.
type Identity struct {
	Provider string `json:"provider"` // "aws"
	Account  string `json:"account"`  // the AWS account ID
	ARN      string `json:"arn,omitempty"`
	// Root is true when the credentials are the account's root user, which
	// KUnion warns about: a read-only role is enough.
	Root bool `json:"root,omitempty"`
}

// Key names the account in the store: "aws:123456789012".
func (id Identity) Key() string { return id.Provider + ":" + id.Account }

// ForecastMonth is the provider's forecast for one month: what is still to
// come, or (IncludesActual) the month's whole spend with what it has cost so
// far.
type ForecastMonth struct {
	Start    time.Time `json:"start"`
	Mean     float64   `json:"mean"`
	Low      float64   `json:"low"`
	High     float64   `json:"high"`
	Currency string    `json:"currency"`
	// IncludesActual: Mean, Low and High are the month's total, spend to
	// date included. Cost Explorer's forecast for the current month is (it
	// matches AWS Budgets' month-end forecast); the reports subtract the
	// month's spend to get what is still to come.
	IncludesActual bool `json:"includesActual,omitempty"`
}

// Budget is one of the account's budgets, as the provider tracks it.
type Budget struct {
	Name string `json:"name"`
	// Type is COST, USAGE, RI_UTILIZATION … ; only COST budgets are compared
	// with reports.
	Type string `json:"type"`
	// TimeUnit is MONTHLY, QUARTERLY, ANNUALLY or DAILY.
	TimeUnit string  `json:"timeUnit"`
	Limit    float64 `json:"limit"`
	Currency string  `json:"currency"`
	// Actual and Forecast are this period's spend and forecast spend, as the
	// provider computes them.
	Actual      float64 `json:"actual"`
	Forecast    float64 `json:"forecast"`
	HasForecast bool    `json:"hasForecast"`
	// Filtered is true when the budget covers only part of the account
	// (cost filters): it is listed, never compared with account totals.
	Filtered bool           `json:"filtered,omitempty"`
	History  []BudgetPeriod `json:"history,omitempty"`
}

// BudgetPeriod is one past period of a budget.
type BudgetPeriod struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Budgeted float64   `json:"budgeted"`
	Actual   float64   `json:"actual"`
}

// Source answers cost queries for one account. Implementations must be
// read-only.
type Source interface {
	// Identity says who the credentials are; it costs nothing.
	Identity(ctx context.Context) (Identity, error)
	// Costs answers one query.
	Costs(ctx context.Context, q Query) (Result, error)
	// Forecast forecasts unblended cost per month over [start, end): start
	// is today, end the first day of a later month. It reports the requests
	// it took.
	Forecast(ctx context.Context, start, end time.Time) ([]ForecastMonth, int, error)
	// Budgets lists the account's budgets with their recent history; it
	// costs nothing.
	Budgets(ctx context.Context) ([]Budget, error)
}

// Errors a Source maps its provider's answers to.
var (
	// ErrHistoryLimit: the provider does not serve history that far back
	// (Cost Explorer without multi-year data: 14 months).
	ErrHistoryLimit = errors.New("finops: the provider does not serve history that far back")
	// ErrRequestCap: the query would pass Query.MaxRequests.
	ErrRequestCap = errors.New("finops: the daily request cap is reached")
	// ErrNoForecast: the provider has too little history to forecast.
	ErrNoForecast = errors.New("finops: no forecast yet (too little history)")
	// ErrNotFound: the store has no such document.
	ErrNotFound = errors.New("finops: not found")
)

// Store keeps the rows and documents of each account (keyed by
// Identity.Key). Writes of one account bump its version, which followers
// poll.
type Store interface {
	// Replace replaces, atomically, every row of cube at granularity g with
	// Start in [from, to) by rows.
	Replace(ctx context.Context, source string, cube Cube, g Granularity, from, to time.Time, rows []Row) error
	// Load returns every row of source.
	Load(ctx context.Context, source string) ([]Row, error)
	// PruneDays deletes day rows of source that start before before.
	PruneDays(ctx context.Context, source string, before time.Time) error
	// GetDoc returns a document (ErrNotFound when there is none).
	GetDoc(ctx context.Context, source, key string) (json.RawMessage, error)
	PutDoc(ctx context.Context, source, key string, value json.RawMessage) error
	// Version is the number of writes to source so far (0: none).
	Version(ctx context.Context, source string) (int64, error)
}

// Documents the Collector keeps per account.
const (
	DocState    = "state"
	DocForecast = "forecast"
	DocBudgets  = "budgets"
	DocIdentity = "identity"
)

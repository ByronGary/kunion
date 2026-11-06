package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"github.com/ByronGary/kunion/internal/api"
	"github.com/ByronGary/kunion/internal/aws/costexplorer"
	"github.com/ByronGary/kunion/internal/finops"
	"github.com/ByronGary/kunion/internal/metrics"
	"github.com/ByronGary/kunion/internal/pgstore"
)

// finopsConfig is the cost reports' flags.
type finopsConfig struct {
	enabled     bool
	refresh     time.Duration
	maxRequests int
	history     int
	region      string
	endpoint    string
}

func (f *finopsConfig) register(fs *flag.FlagSet, dur durFlag) {
	fs.BoolVar(&f.enabled, "finops", false, "cost reports of the whole AWS account from Cost Explorer and Budgets (needs -audit-store=postgres; the replica holding the finops lock reads)")
	dur(&f.refresh, "finops-refresh", finops.DefaultRefresh, "time between cost refreshes (at least 1h; each refresh makes about 6 billed Cost Explorer requests)")
	fs.IntVar(&f.maxRequests, "finops-ce-max-requests", finops.DefaultMaxRequestsPerDay, "most Cost Explorer requests per UTC day ($0.01 each)")
	fs.IntVar(&f.history, "finops-history-months", finops.DefaultHistoryMonths, "how far back the first read reaches, in months (Cost Explorer serves 14, or up to 38 with multi-year data)")
	fs.StringVar(&f.region, "finops-region", costexplorer.DefaultRegion, "region that signs and addresses Cost Explorer and Budgets: us-east-1, or cn-northwest-1 in the China partition")
	fs.StringVar(&f.endpoint, "finops-endpoint", "", "Cost Explorer endpoint override (a VPC endpoint)")
}

func (f *finopsConfig) validate(c *config) error {
	if !f.enabled {
		return nil
	}
	switch {
	case c.auditStore != "postgres":
		return errors.New("-finops keeps cost history in Postgres: set -audit-store=postgres and -pg-dsn")
	case f.refresh < finops.MinRefresh:
		return fmt.Errorf("-finops-refresh must be at least %s", finops.MinRefresh)
	case f.maxRequests < 10 || f.maxRequests > 10000:
		return errors.New("-finops-ce-max-requests must be between 10 and 10000")
	case f.history < finops.ProviderHistoryMonths || f.history > finops.DefaultHistoryMonths:
		return fmt.Errorf("-finops-history-months must be between %d and %d", finops.ProviderHistoryMonths, finops.DefaultHistoryMonths)
	}
	return nil
}

// startFinOps builds the Cost Explorer source and the collector, starts it,
// and serves the reports.
func startFinOps(ctx context.Context, cfg *config, pg *pgstore.Store, srv *api.Server) error {
	f := cfg.finops
	if pg == nil {
		return errors.New("-finops needs the Postgres store")
	}
	src, err := costexplorer.New(ctx, costexplorer.Options{Region: f.region, Endpoint: f.endpoint})
	if err != nil {
		return err
	}
	c := &finops.Collector{
		Source: src, Store: pg.FinOps(),
		Refresh: f.refresh, MaxRequestsPerDay: f.maxRequests, MaxHistory: f.history,
		Logger:     slog.Default(),
		OnRequests: func(n int) { metrics.FinOpsRequests.Add(float64(n)) },
		OnRefresh:  func(result string) { metrics.FinOpsRefreshes.With(result).Inc() },
		OnLeader: func(on bool) {
			if on {
				metrics.FinOpsLeader.Set(1)
			} else {
				metrics.FinOpsLeader.Set(0)
			}
		},
		Elect: func(ctx context.Context) (finops.Lease, bool, error) {
			l, ok, err := pg.TryLead(ctx, "finops")
			if err != nil || !ok {
				return nil, false, err
			}
			return l, true, nil
		},
	}
	for _, r := range []string{finops.ResultOK, finops.ResultError, finops.ResultCapped} {
		metrics.FinOpsRefreshes.With(r).Add(0)
	}
	metrics.FinOpsLastRefresh.SetFunc(func() float64 {
		if d := c.Dataset(); d != nil && !d.State.LastRefresh.IsZero() {
			return float64(d.State.LastRefresh.Unix())
		}
		return 0
	})
	dependencyUp("cost-explorer", func() error {
		st := c.Status()
		switch {
		case st.IdentityError != "":
			return errors.New(st.IdentityError)
		case st.State.LastError != "":
			return errors.New(st.State.LastError)
		}
		return nil
	})
	go c.Run(ctx)
	srv.FinOps = c
	slog.Info("cost reports on", "refresh", f.refresh, "maxRequestsPerDay", f.maxRequests, "historyMonths", f.history, "region", f.region)
	return nil
}

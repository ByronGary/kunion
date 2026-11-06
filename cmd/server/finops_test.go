package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/ByronGary/kunion/internal/finops"
)

func TestFinOpsFlags(t *testing.T) {
	c, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if c.finops.enabled || c.finops.refresh != finops.DefaultRefresh || c.finops.maxRequests != finops.DefaultMaxRequestsPerDay || c.finops.region != "us-east-1" {
		t.Errorf("defaults %+v", c.finops)
	}
	c, err = parseFlags([]string{"-finops", "-audit-store=postgres", "-finops-refresh=12h", "-finops-ce-max-requests=40", "-finops-history-months=14"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if !c.finops.enabled || c.finops.refresh != 12*time.Hour || c.finops.maxRequests != 40 || c.finops.history != 14 {
		t.Errorf("parsed %+v", c.finops)
	}
	for _, bad := range []struct {
		args []string
		want string
	}{
		{[]string{"-finops"}, "Postgres"},
		{[]string{"-finops", "-audit-store=postgres", "-finops-refresh=30m"}, "at least"},
		{[]string{"-finops", "-audit-store=postgres", "-finops-ce-max-requests=5"}, "between 10"},
		{[]string{"-finops", "-audit-store=postgres", "-finops-history-months=60"}, "between 14 and 38"},
	} {
		if _, err := parseFlags(bad.args, io.Discard); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%v: %v, want %q", bad.args, err, bad.want)
		}
	}
	// Off, the finops flags are not checked.
	if _, err := parseFlags([]string{"-finops-refresh=30m"}, io.Discard); err != nil {
		t.Errorf("off: %v", err)
	}
}

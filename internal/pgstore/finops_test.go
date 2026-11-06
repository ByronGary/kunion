package pgstore

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ByronGary/kunion/internal/finops"
)

// TestPGFinOpsMatchesMemory runs the same writes on both stores and
// compares every answer.
func TestPGFinOpsMatchesMemory(t *testing.T) {
	testDSN(t)
	ctx := context.Background()
	s := openTest(t, Options{})
	pg, mem := s.FinOps(), finops.NewMemoryStore()
	day := func(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }
	row := func(start string, dim1, dim2 string, v float64) finops.Row {
		return finops.Row{Start: day(start), Dim1: dim1, Dim2: dim2, Amount: v, Currency: "USD"}
	}
	const a, b = "aws:111122223333", "aws:444455556666"
	for _, st := range []finops.Store{pg, mem} {
		steps := []error{
			st.Replace(ctx, a, finops.CubeServiceUsage, finops.Month, day("2026-09-01"), day("2026-12-01"), []finops.Row{
				row("2026-09-01", "EC2 - Other", "EBS:VolumeUsage.gp3", 9.3),
				row("2026-10-01", "EC2 - Other", "EBS:VolumeUsage.gp3", 9.61),
				row("2026-10-01", "Amazon Elastic Compute Cloud - Compute", "BoxUsage:t3.large", 61.83),
				row("2026-12-01", "outside", "the range", 1), // dropped
			}),
			st.Replace(ctx, a, finops.CubeRecordType, finops.Day, day("2026-11-01"), day("2026-11-06"), []finops.Row{
				row("2026-11-01", "Usage", "", 2.42), row("2026-11-02", "Usage", "", 2.42), row("2026-11-02", "Tax", "", 3),
			}),
			// Re-read October only: September stays, October is replaced.
			st.Replace(ctx, a, finops.CubeServiceUsage, finops.Month, day("2026-10-01"), day("2026-12-01"), []finops.Row{
				row("2026-10-01", "Amazon Elastic Compute Cloud - Compute", "BoxUsage:t3.large", 62.0),
				row("2026-11-01", "Amazon Elastic Compute Cloud - Compute", "BoxUsage:t3.large", 0.000036),
			}),
			st.Replace(ctx, b, finops.CubeRecordType, finops.Month, day("2026-01-01"), day("2027-01-01"), []finops.Row{row("2026-05-01", "Usage", "", 1)}),
			st.PruneDays(ctx, a, day("2026-11-02")),
			st.PruneDays(ctx, a, day("2026-11-02")), // nothing left to prune: no version bump
			st.PutDoc(ctx, a, finops.DocState, json.RawMessage(`{"v": 1, "from": "2025-10-01T00:00:00Z"}`)),
			st.PutDoc(ctx, a, finops.DocState, json.RawMessage(`{"v": 1, "from": "2025-09-01T00:00:00Z"}`)),
		}
		for i, err := range steps {
			if err != nil {
				t.Fatalf("%T step %d: %v", st, i, err)
			}
		}
	}
	norm := func(rows []finops.Row) []finops.Row {
		slices.SortFunc(rows, func(x, y finops.Row) int {
			return cmp.Or(cmp.Compare(x.Cube, y.Cube), cmp.Compare(x.Granularity, y.Granularity), x.Start.Compare(y.Start), cmp.Compare(x.Dim1, y.Dim1), cmp.Compare(x.Dim2, y.Dim2))
		})
		return rows
	}
	for _, src := range []string{a, b, "aws:none"} {
		pr, err := pg.Load(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		mr, _ := mem.Load(ctx, src)
		if pr, mr = norm(pr), norm(mr); !slices.Equal(pr, mr) {
			t.Errorf("%s rows:\npg  %+v\nmem %+v", src, pr, mr)
		}
		pv, err := pg.Version(ctx, src)
		if err != nil {
			t.Fatal(err)
		}
		if mv, _ := mem.Version(ctx, src); pv != mv {
			t.Errorf("%s version pg %d, memory %d", src, pv, mv)
		}
	}
	if rows, _ := pg.Load(ctx, a); len(rows) != 5 {
		t.Errorf("rows %+v", rows)
	}
	for _, st := range []finops.Store{pg, mem} {
		v, err := st.GetDoc(ctx, a, finops.DocState)
		var got map[string]any
		if err != nil || json.Unmarshal(v, &got) != nil || got["from"] != "2025-09-01T00:00:00Z" {
			t.Errorf("%T doc %s %v", st, v, err)
		}
		if _, err := st.GetDoc(ctx, b, finops.DocState); !errors.Is(err, finops.ErrNotFound) {
			t.Errorf("%T missing doc: %v", st, err)
		}
	}
}

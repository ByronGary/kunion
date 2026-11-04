package investigate_test

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ByronGary/kunion/internal/incidents"
	"github.com/ByronGary/kunion/internal/investigate"
)

// The investigator stays stdlib: no SDK, no client library, only
// KUnion's stdlib packages (docs/contracts.md).
func TestImportsStayStdlib(t *testing.T) {
	allowed := map[string]bool{
		"github.com/ByronGary/kunion/internal/incidents":   true,
		"github.com/ByronGary/kunion/internal/audit":       true,
		"github.com/ByronGary/kunion/internal/model":       true,
		"github.com/ByronGary/kunion/internal/investigate": true,
	}
	for _, dir := range []string{".", "investigatetest"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range parsed.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if first, _, _ := strings.Cut(p, "/"); strings.Contains(first, ".") && !allowed[p] {
					t.Errorf("%s imports %s", f, p)
				}
			}
		}
	}
}

// incidents.Runner is the IncidentSource as it is: cmd/server adds only
// the workload state.
var _ investigate.IncidentSource = (*incidents.Runner)(nil)

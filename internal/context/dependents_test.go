package context

import (
	"slices"
	"testing"

	"github.com/anthropics/cx/internal/graph"
)

func TestDistinctDependentsAndCallers(t *testing.T) {
	g := &graph.Graph{
		ReverseEdges: map[string][]string{"fn": {"use", "ref", "use"}},
		Calls:        map[string][]string{"use": {"fn"}},
	}
	if got := distinctDependents(g, "fn"); !slices.Equal(got, []string{"ref", "use"}) || callerCount(g, "fn") != 1 {
		t.Fatalf("dependents %v, callers %d", got, callerCount(g, "fn"))
	}
	if !slices.Equal(g.Predecessors("fn"), []string{"use", "ref", "use"}) {
		t.Fatal("query mutated shared edges")
	}
}

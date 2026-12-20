package context

import (
	"sort"
	"strings"

	"github.com/anthropics/cx/internal/graph"
	"github.com/anthropics/cx/internal/store"
)

func wantsFlow(task string) bool {
	lower := strings.ToLower(strings.TrimSpace(task))
	for _, prefix := range []string{"how does ", "how do ", "trace ", "walk me through ", "explain ", "what happens when "} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// callPath selects one bounded static path. Only recorded call edges can
// contribute. A path describes reachability, never runtime execution order.
func callPath(db *store.Store, g *graph.Graph, start *store.Entity, pending map[string]string, depth int) []string {
	if depth <= 0 || testPath(start.FilePath) {
		return nil
	}
	type step struct {
		id   string
		path []string
	}
	q := []step{{start.ID, []string{start.Name + " " + formatLocation(start)}}}
	seen := map[string]bool{start.ID: true}
	var best []string
	for len(q) > 0 && len(seen) < 33 {
		item := q[0]
		q = q[1:]
		if len(item.path) > min(5, depth) {
			continue
		}
		targets := append([]string(nil), g.Calls[item.id]...)
		sort.Strings(targets)
		for _, id := range targets {
			if len(seen) >= 33 {
				break
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			e, err := db.GetEntity(id)
			if err != nil || e == nil || e.Status != "active" || pending[e.FilePath] != "" || testPath(e.FilePath) {
				continue
			}
			path := append(append([]string(nil), item.path...), e.Name+" "+formatLocation(e))
			if len(path) > len(best) {
				best = path
			}
			q = append(q, step{id, path})
		}
	}
	return best
}

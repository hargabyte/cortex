package context

import (
	"github.com/anthropics/cx/internal/output"
	"github.com/anthropics/cx/internal/store"
)

// NextActions is a small menu of read-only requests. Pass identifiers as
// structured arguments, never by interpolating repository data into a shell.
func NextActions(e *store.Entity) []output.Action {
	if e == nil {
		return nil
	}
	return []output.Action{
		{Tool: "cx_show", Args: map[string]any{"name": e.ID}},
		{Tool: "cx_trace", Args: map[string]any{"from": e.ID, "mode": "callers", "depth": 2}},
		{Tool: "cx_safe", Args: map[string]any{"target": e.FilePath}},
	}
}

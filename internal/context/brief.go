package context

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/anthropics/cx/internal/diff"
	"github.com/anthropics/cx/internal/graph"
	"github.com/anthropics/cx/internal/output"
	"github.com/anthropics/cx/internal/scan"
	"github.com/anthropics/cx/internal/store"
	"gopkg.in/yaml.v3"
)

type Request struct {
	PreviousFiles                   []string
	Task, Target, Since             string
	Budget, Depth, MaxBytes, Offset int
}

type Match struct {
	Confidence string `json:"confidence" yaml:"confidence"`
	Pending    string `json:"pending,omitempty" yaml:"pending,omitempty"`
	Name       string `json:"name" yaml:"name"`
	Location   string `json:"location" yaml:"location"`
	Reason     string `json:"reason" yaml:"reason"`
	ID         string `json:"id,omitempty" yaml:"id,omitempty"`
	Callers    int    `json:"callers,omitempty" yaml:"callers,omitempty"`
	entity     *store.Entity
}

type Brief struct {
	Path         []string          `json:"static_call_path,omitempty" yaml:"static_call_path,omitempty"`
	TestBasis    string            `json:"test_evidence,omitempty" yaml:"test_evidence,omitempty"`
	Notes        []Note            `json:"user_notes,omitempty" yaml:"user_notes,omitempty"`
	Root         string            `json:"root,omitempty" yaml:"root,omitempty"`
	Status       string            `json:"status,omitempty" yaml:"status,omitempty"`
	Matched      []string          `json:"matched_terms,omitempty" yaml:"matched_terms,omitempty"`
	Missing      []string          `json:"unmatched_terms,omitempty" yaml:"unmatched_terms,omitempty"`
	Dependents   []string          `json:"direct_dependents,omitempty" yaml:"direct_dependents,omitempty"`
	Companions   []scan.Companion  `json:"often_changed_with,omitempty" yaml:"often_changed_with,omitempty"`
	Tests        []string          `json:"suggested_tests,omitempty" yaml:"suggested_tests,omitempty"`
	Revision     string            `json:"revision" yaml:"revision"`
	Freshness    string            `json:"freshness" yaml:"freshness"`
	ChangedFiles int               `json:"changed_files" yaml:"changed_files"`
	Worktree     []diff.ScanChange `json:"worktree,omitempty" yaml:"worktree,omitempty"`
	Since        string            `json:"since,omitempty" yaml:"since,omitempty"`
	Changes      []scan.Change     `json:"changes,omitempty" yaml:"changes,omitempty"`
	Matches      []Match           `json:"matches,omitempty" yaml:"matches,omitempty"`
	Warnings     []string          `json:"warnings,omitempty" yaml:"warnings,omitempty"`
	Next         []output.Action   `json:"next,omitempty" yaml:"next,omitempty"`
	Omitted      int               `json:"omitted,omitempty" yaml:"omitted,omitempty"`
	NextOffset   int               `json:"next_offset,omitempty" yaml:"next_offset,omitempty"`
	Excluded     int               `json:"excluded_by_budget,omitempty" yaml:"excluded_by_budget,omitempty"`
	Estimated    int               `json:"estimated_entity_tokens,omitempty" yaml:"estimated_entity_tokens,omitempty"`
}

// FocusFiles keeps changes to a former result visible on resume even if a
// rename made the original task text stop matching. No source text is saved.
func (b *Brief) FocusFiles() []string {
	var paths []string
	for _, m := range b.Matches {
		if m.entity != nil && !slices.Contains(paths, m.entity.FilePath) {
			paths = append(paths, m.entity.FilePath)
		}
		if len(paths) == 3 {
			break
		}
	}
	for _, loc := range b.Tests {
		if i := strings.LastIndexByte(loc, ':'); i > 0 && !slices.Contains(paths, loc[:i]) {
			paths = append(paths, loc[:i])
		}
	}
	return paths
}

// BuildBrief separates unscanned edits from changes between two committed
// scans. Files and symbols always refer to the selected project and branch.
func BuildBrief(db *store.Store, g *graph.Graph, req Request) (*Brief, error) {
	if req.Task != "" && req.Target != "" {
		return nil, fmt.Errorf("choose a task or a target")
	}
	if req.Budget <= 0 || req.Depth < 0 || req.MaxBytes < 0 || req.Offset < 0 {
		return nil, fmt.Errorf("budget must be positive and depth, offset and max_bytes nonnegative")
	}
	revision, err := scan.Head(db)
	if err != nil {
		return nil, err
	}
	root := filepath.Dir(filepath.Dir(db.Path()))
	view := workingFiles(root, req.Target)
	var inspect func(string, []byte)
	if req.Task != "" || req.Target != "" {
		inspect = view.inspect
	}
	drift, _, err := diff.CompareSources(root, db, "", nil, false, inspect)
	if err != nil {
		return nil, err
	}
	b := &Brief{Revision: revision, Freshness: "current", ChangedFiles: len(drift), Worktree: drift}
	if len(drift) > 0 {
		b.Freshness = "stale"
	}
	pending := map[string]string{}
	for _, change := range drift {
		pending[change.Path] = change.Status
		if change.Status == "removed" {
			view.replacedFiles[change.Path] = true
		}
	}
	seen := map[string]bool{}
	add := func(e *store.Entity, reason string, cost int) {
		if e == nil || seen[e.ID] {
			return
		}
		seen[e.ID] = true
		if cost+b.Estimated > req.Budget {
			b.Excluded++
			return
		}
		b.Estimated += cost
		confidence := "medium"
		switch reason {
		case "exact symbol", "symbol phrase", "all terms in symbol", "target":
			confidence = "high"
		default:
			if strings.HasPrefix(reason, "Keyword match:") {
				confidence = "low"
			}
		}
		id := e.ID
		if view.replaced(e.FilePath) {
			id = ""
			reason = "live source: " + reason
		} else if pending[e.FilePath] != "" {
			confidence = "low"
			reason = "last scan: " + reason
		}
		b.Matches = append(b.Matches, Match{Name: e.Name, Location: formatLocation(e), Reason: reason, ID: id, Callers: callerCount(g, e.ID), entity: e, Confidence: confidence, Pending: pending[e.FilePath]})
	}
	switch {
	case req.Task != "":
		sc := NewSmartContext(db, g, SmartContextOptions{TaskDescription: req.Task, Budget: req.Budget, Depth: req.Depth, Pending: pending, Overlay: view})
		defer sc.Close()
		result, err := sc.Assemble()
		if err != nil {
			return nil, err
		}
		for _, e := range result.Excluded {
			if e.Reason == "Over budget" {
				b.Excluded++
			}
		}
		b.Warnings = result.Warnings
		b.Next = result.Next
		for _, e := range result.Relevant {
			add(e.Entity, e.Reason, e.Tokens)
		}
	case req.Target != "":
		entities, err := view.resolve(db, req.Target)
		if err != nil && (req.Since == "" || (!errors.Is(err, ErrNoTarget) && !errors.Is(err, ErrNoSymbol))) {
			return nil, err
		}
		if err != nil {
			b.Warnings = append(b.Warnings, err.Error())
		}
		for _, e := range entities {
			add(e, "target", estimateTokens(e, false))
		}
		// Fetch only the neighborhood that can fit. Keep traversal stable
		// across processes so next_offset points to the same rank.
		for _, e := range entities {
			if b.Estimated >= req.Budget || req.Depth == 0 {
				break
			}
			for _, edge := range []struct {
				ids    []string
				reason string
			}{
				{g.Predecessors(e.ID), "calls " + e.Name}, {g.Successors(e.ID), "called by " + e.Name},
			} {
				ids := append([]string(nil), edge.ids...)
				sort.Strings(ids)
				for _, id := range ids {
					if seen[id] {
						continue
					}
					if b.Estimated+32 > req.Budget {
						b.Excluded++
						continue
					}
					related, err := db.GetEntity(id)
					if err != nil {
						return nil, err
					}
					if related != nil && related.Status == "active" && !view.replaced(related.FilePath) {
						add(related, edge.reason, estimateTokens(related, false))
					}
				}
			}
		}
	}
	b.Warnings = append(b.Warnings, view.warnings()...)
	b.assess(req.Task)
	if len(b.Matches) > 0 && b.Status != "uncertain" {
		top := b.Matches[0]
		if top.Pending == "" {
			b.Next = NextActions(top.entity)
			b.Tests, b.Dependents, b.TestBasis = neighborhood(db, g, top.entity, pending)
			if wantsFlow(req.Task) {
				b.Path = callPath(db, g, top.entity, pending, req.Depth)
			}
			b.Companions = scan.Companions(filepath.Dir(db.Path()), revision, top.entity.FilePath, pending)
		} else {
			if top.ID == "" {
				b.Warnings = append(b.Warnings, "Live location. Callers and impact need a refresh after review.")
			} else {
				b.Warnings = append(b.Warnings, "Previous scan location. Verify against source before acting.")
			}
			b.Next = nil
		}
	}
	if req.Task != "" || req.Target != "" {
		b.Notes, err = Notes(db, root, req.Task, b.FocusFiles(), pending, false)
		if err != nil {
			b.Warnings = append(b.Warnings, "Local notes unavailable. Review cx remember --list.")
		}
	}
	if req.Since != "" {
		history, err := scan.Compare(db, req.Since, revision)
		if err != nil {
			return nil, err
		}
		b.Since = history.Since
		terms := ExtractIntent(req.Task).Keywords
		for _, c := range history.Changes {
			relevant := req.Task == "" && req.Target == "" || seen[c.NewID] || seen[c.OldID] || slices.Contains(req.PreviousFiles, c.File)
			if req.Target != "" {
				target := strings.TrimPrefix(filepath.ToSlash(req.Target), "./")
				relevant = relevant || c.Name == target || c.File == target || strings.HasPrefix(c.File, strings.TrimSuffix(target, "/")+"/")
			}
			if len(terms) > 0 && !relevant {
				relevant = true
				for _, t := range terms {
					if !strings.Contains(strings.ToLower(c.Name+" "+c.File), strings.ToLower(t)) {
						relevant = false
						break
					}
				}
			}
			if relevant {
				b.Changes = append(b.Changes, c)
			}
		}
	}
	return b, nil
}

// Encode applies the byte limit to the entire response including metadata
// and terminal newline. Offset paging traverses changes, matches and worktree
// entries in that order. Never slice encoded UTF-8 or return half a record.
func (b Brief) Encode(req Request, format string) ([]byte, error) {
	limit := req.MaxBytes
	if limit == 0 {
		limit = 2100
		if req.Budget < 1024 {
			limit = min(limit, max(768, 4*req.Budget))
		}
	}
	count := len(b.Matches) + len(b.Changes) + len(b.Worktree)
	if req.Offset > count {
		return nil, fmt.Errorf("offset %d exceeds %d results", req.Offset, count)
	}
	encode := func(n int, actions bool) ([]byte, error) {
		page := b
		if !actions || req.Offset > 0 {
			page.Notes = nil
		}
		start, end := req.Offset, req.Offset+n
		take := func(size int) (int, int) {
			a, z := min(size, start), min(size, end)
			start -= a
			end -= z
			return a, z
		}
		a, z := take(len(b.Changes))
		page.Changes = b.Changes[a:z]
		a, z = take(len(b.Matches))
		page.Matches = b.Matches[a:z]
		if a > 0 || len(page.Matches) == 0 || !actions {
			page.Tests = nil
			page.TestBasis = ""
			page.Path = nil
			page.Dependents = nil
			page.Companions = nil
		}
		if len(b.Matches) > 0 {
			if len(page.Matches) == 0 {
				page.Next = nil
			} else if page.Matches[0].Pending != "" {
				page.Next = nil
			} else if a > 0 {
				// Keep MCP's tool allowlist when the first visible result changes.
				page.Next = nil
				for _, candidate := range NextActions(page.Matches[0].entity) {
					for _, enabled := range b.Next {
						if candidate.Tool == enabled.Tool {
							page.Next = append(page.Next, candidate)
						}
					}
				}
			}
		}
		a, z = take(len(b.Worktree))
		page.Worktree = b.Worktree[a:z]
		page.Omitted = count - req.Offset - n
		if page.Omitted > 0 {
			page.NextOffset = req.Offset + n
		}
		if !actions {
			page.Next = nil
		}
		if format == "yaml" {
			var buf bytes.Buffer
			enc := yaml.NewEncoder(&buf)
			enc.SetIndent(2)
			if err := enc.Encode(page); err != nil {
				return nil, err
			}
			return buf.Bytes(), enc.Close()
		}
		data, err := json.Marshal(page)
		return append(data, '\n'), err
	}
	lo, hi := min(1, count-req.Offset), min(count-req.Offset, limit/10)
	actions := true
	best, err := encode(lo, actions)
	if err != nil {
		return nil, err
	}
	if len(best) > limit {
		actions = false
		best, err = encode(lo, actions)
		if err != nil {
			return nil, err
		}
	}
	if len(best) > limit {
		return nil, fmt.Errorf("byte budget %d too small for first result, need at least %d bytes", limit, len(best))
	}
	for lo < hi {
		n := lo + (hi-lo+1)/2
		data, err := encode(n, actions)
		if err != nil {
			return nil, err
		}
		if len(data) > limit {
			hi = n - 1
		} else {
			best = data
			lo = n
		}
	}
	return best, nil
}

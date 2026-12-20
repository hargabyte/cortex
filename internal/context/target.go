package context

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/anthropics/cx/internal/coverage"
	"github.com/anthropics/cx/internal/graph"
	"github.com/anthropics/cx/internal/output"
	"github.com/anthropics/cx/internal/parser"
	"github.com/anthropics/cx/internal/store"
)

var ErrNoTarget = errors.New("no entities found for target")

// ForTarget assembles the same budgeted neighborhood for CLI, pipe and MCP.
func ForTarget(storeDB *store.Store, g *graph.Graph, target string, budget int, density output.Density, withCoverage bool) (*output.ContextOutput, error) {
	if budget <= 0 {
		return nil, fmt.Errorf("budget must be positive")
	}
	// Resolve target entities based on type: file path, directory, entity ID, or glob
	rootEntities, err := ResolveForTarget(storeDB, target)
	if err != nil {
		return nil, err
	}
	if len(rootEntities) == 0 {
		return nil, fmt.Errorf("%w: %s", ErrNoTarget, target)
	}

	// Detect if this is a broad target (directory/glob with many entities)
	// For broad targets, skip expensive per-entity expansion and just return roots
	isBroadTarget := len(rootEntities) > 50

	// Priority buckets for neighborhood expansion
	type bucketEntry struct {
		entity   *store.Entity
		reason   string
		priority int // 1=root, 2=callers, 3=callees, 4=tests, 5=siblings
	}

	var entries []bucketEntry

	// Priority 1: entities in the target
	for _, e := range rootEntities {
		entries = append(entries, bucketEntry{entity: e, reason: "Target entity", priority: 1})
	}

	seen := make(map[string]bool)
	for _, e := range rootEntities {
		seen[e.ID] = true
	}

	// For broad targets, limit neighborhood expansion to the most important root entities
	expandEntities := rootEntities
	if isBroadTarget {
		// Only expand neighborhood for top 20 entities by name (functions/methods, not imports/constants)
		var significant []*store.Entity
		for _, e := range rootEntities {
			if e.EntityType == "function" || e.EntityType == "method" || e.EntityType == "type" {
				significant = append(significant, e)
			}
		}
		if len(significant) > 20 {
			significant = significant[:20]
		}
		expandEntities = significant
	}

	// Priority 2: direct callers (predecessors — what calls into these entities)
	for _, e := range expandEntities {
		for _, callerID := range g.Predecessors(e.ID) {
			if seen[callerID] {
				continue
			}
			seen[callerID] = true
			caller, err := storeDB.GetEntity(callerID)
			if err != nil || caller == nil || caller.Status != "active" {
				continue
			}
			entries = append(entries, bucketEntry{entity: caller, reason: fmt.Sprintf("Calls %s", e.Name), priority: 2})
		}
	}

	// Priority 3: direct callees (successors — what these entities call)
	for _, e := range expandEntities {
		for _, calleeID := range g.Successors(e.ID) {
			if seen[calleeID] {
				continue
			}
			seen[calleeID] = true
			callee, err := storeDB.GetEntity(calleeID)
			if err != nil || callee == nil || callee.Status != "active" {
				continue
			}
			entries = append(entries, bucketEntry{entity: callee, reason: fmt.Sprintf("Called by %s", e.Name), priority: 3})
		}
	}

	// Priority 4: related tests — find test entities in the same or _test file
	// Skip for broad targets (tests are likely already in the root set)
	if !isBroadTarget {
		for _, e := range expandEntities {
			testEntities := FindRelatedTests(storeDB, e)
			for _, te := range testEntities {
				if seen[te.ID] {
					continue
				}
				seen[te.ID] = true
				entries = append(entries, bucketEntry{entity: te, reason: fmt.Sprintf("Tests %s", e.Name), priority: 4})
			}
		}
	}

	// Priority 5: sibling context — other entities in same package/directory sharing types
	// Skip for broad targets (siblings are already in the root set)
	if !isBroadTarget {
		siblingFiles := make(map[string]bool)
		for _, e := range rootEntities {
			dir := path.Dir(e.FilePath)
			siblingFiles[dir] = true
		}
		for dir := range siblingFiles {
			siblings, err := storeDB.QueryEntities(store.EntityFilter{
				FilePath: dir + "/",
				Status:   "active",
			})
			if err != nil {
				continue
			}
			for _, sib := range siblings {
				if seen[sib.ID] {
					continue
				}
				seen[sib.ID] = true
				entries = append(entries, bucketEntry{entity: sib, reason: "Sibling in same package", priority: 5})
			}
		}
	}

	// Apply token budget with priority ordering
	tokensUsed := 0
	var kept []bucketEntry
	var warnings []string

	// Sort by priority
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].priority != entries[j].priority {
			return entries[i].priority < entries[j].priority
		}
		if entries[i].entity.Name == entries[j].entity.Name {
			return entries[i].entity.ID < entries[j].entity.ID
		}
		return entries[i].entity.Name < entries[j].entity.Name
	})

	dropped := 0
	for _, be := range entries {
		tokens := estimateTokensForEntity(be.entity, density)
		if tokensUsed+tokens > budget {
			dropped++
			continue
		}
		tokensUsed += tokens
		kept = append(kept, be)
	}
	if dropped > 0 {
		warnings = append(warnings, fmt.Sprintf("Dropped %d entries to fit budget (%d tokens)", dropped, budget))
	}

	// Build output
	contextOut := &output.ContextOutput{
		Context: &output.ContextMetadata{
			Target:     target,
			Budget:     budget,
			TokensUsed: tokensUsed,
		},
		EntryPoints: make(map[string]*output.EntryPoint),
		Relevant:    make(map[string]*output.RelevantEntity),
		Excluded:    make(map[string]string),
	}

	counts := map[string]int{}
	for _, be := range kept {
		counts[be.entity.Name]++
	}
	for _, be := range kept {
		key := be.entity.Name
		if counts[key] > 1 {
			key += "@" + formatLocation(be.entity)
		}
		location := formatLocation(be.entity)
		entType := mapStoreEntityTypeToString(be.entity.EntityType)

		if be.priority == 1 {
			if len(contextOut.Next) == 0 && be.entity.EntityType != "import" {
				contextOut.Next = NextActions(be.entity)
			}
			contextOut.EntryPoints[key] = &output.EntryPoint{ID: be.entity.ID,
				Type:     entType,
				Location: location,
			}
		}

		relevance := "medium"
		if be.priority <= 2 {
			relevance = "high"
		} else if be.priority >= 5 {
			relevance = "low"
		}

		relEntity := &output.RelevantEntity{ID: be.entity.ID,
			Type:      entType,
			Location:  location,
			Relevance: relevance,
			Reason:    be.reason,
		}

		if withCoverage {
			m, _ := storeDB.GetMetrics(be.entity.ID)
			pr := 0.0
			if m != nil {
				pr = m.PageRank
			}
			AddCoverageToRelevantEntity(relEntity, be.entity.ID, pr, storeDB)
		}

		contextOut.Relevant[key] = relEntity
	}

	for _, w := range warnings {
		contextOut.Excluded["[budget-pruned]"] = w
	}

	return contextOut, nil
}

// ResolveForTarget resolves a --for target to a list of entities.
// Accepts file paths, directory paths (with trailing /), entity IDs, and globs.
func ResolveForTarget(storeDB *store.Store, target string) ([]*store.Entity, error) {
	if target == "" {
		return nil, fmt.Errorf("target required")
	}
	if strings.HasPrefix(target, "sa-") || strings.Contains(target, "@") {
		e, err := ResolveEntityByName(target, storeDB, "")
		if err != nil {
			return nil, err
		}
		return []*store.Entity{e}, nil
	}
	root := filepath.Dir(filepath.Dir(storeDB.Path()))
	target = strings.ReplaceAll(target, "\\", "/")
	if filepath.IsAbs(target) {
		rel, err := filepath.Rel(root, target)
		if err != nil {
			return nil, err
		}
		target = filepath.ToSlash(rel)
	}
	if !filepath.IsLocal(target) {
		return nil, fmt.Errorf("target outside project: %q", target)
	}
	target = strings.TrimPrefix(target, "./")
	if target == "." {
		target = ""
	}
	// Check if it's a directory (ends with / or is a directory)
	isDir := target == "" || strings.HasSuffix(target, "/")
	if !isDir {
		info, err := os.Stat(filepath.Join(root, target))
		if err == nil && info.IsDir() {
			isDir = true
			target = target + "/"
		}
	}

	// Check for glob pattern
	if strings.ContainsAny(target, "*?[") {
		return resolveGlobTarget(storeDB, target)
	}

	// File or directory path query
	entities, err := storeDB.QueryEntities(store.EntityFilter{
		FilePath: target,
		Status:   "active",
	})
	if err != nil {
		return nil, fmt.Errorf("failed to query entities: %w", err)
	}

	// If no entities found with prefix match, try suffix match
	if !isDir {
		exact := entities[:0]
		for _, e := range entities {
			if e.FilePath == target {
				exact = append(exact, e)
			}
		}
		entities = exact
	}
	if len(entities) == 0 && !isDir {
		entities, err = storeDB.QueryEntities(store.EntityFilter{
			FilePathSuffix: "/" + target,
			Status:         "active",
		})
		if err != nil {
			return nil, fmt.Errorf("failed to query entities: %w", err)
		}
	}

	if len(entities) == 0 && !isDir {
		if parser.LanguageFromExtension(filepath.Ext(target)) != "" {
			return nil, fmt.Errorf("%w: %s", ErrNoTarget, target)
		}
		e, err := ResolveEntityByName(target, storeDB, "")
		if err != nil {
			return nil, err
		}
		return []*store.Entity{e}, nil
	}
	return entities, nil
}

// resolveGlobTarget resolves glob patterns to entities.
// resolveGlobTarget expands a wildcard into matching indexed source paths.
func resolveGlobTarget(storeDB *store.Store, pattern string) ([]*store.Entity, error) {
	// Get all file entries and match against glob
	files, err := storeDB.GetAllFileEntries()
	if err != nil {
		return nil, fmt.Errorf("failed to get file entries: %w", err)
	}

	var allEntities []*store.Entity
	for _, f := range files {
		matched, _ := path.Match(pattern, f.FilePath)
		if !matched {
			continue
		}
		entities, err := storeDB.QueryEntities(store.EntityFilter{
			FilePath: f.FilePath,
			Status:   "active",
		})
		if err != nil {
			continue
		}
		allEntities = append(allEntities, entities...)
	}
	return allEntities, nil
}

// FindRelatedTests finds test entities related to a given entity.
func FindRelatedTests(storeDB *store.Store, e *store.Entity) []*store.Entity {
	if testPath(e.FilePath) {
		return nil
	}
	dir, base := path.Split(e.FilePath)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	candidates := []string{stem + "_test" + ext}
	switch ext {
	case ".py":
		candidates = append(candidates, "test_"+base)
	case ".ts", ".tsx", ".js", ".jsx":
		candidates = []string{stem + ".test" + ext, stem + ".spec" + ext}
	case ".java":
		candidates = []string{stem + "Test.java", stem + "Tests.java", "Test" + base}
	case ".cs":
		candidates = []string{stem + "Tests.cs", stem + "Test.cs"}
	}
	var exact, matching, other []*store.Entity
	for _, file := range candidates {
		entities, err := storeDB.QueryEntities(store.EntityFilter{FilePath: dir + file, Status: "active"})
		if err != nil {
			continue
		}
		for _, te := range entities {
			if te.FilePath != dir+file || !testFunction(te) {
				continue
			}
			if strings.EqualFold(strings.TrimPrefix(strings.TrimPrefix(te.Name, "Test"), "test_"), e.Name) {
				exact = append(exact, te)
			} else if strings.Contains(strings.ToLower(te.Name), strings.ToLower(e.Name)) {
				matching = append(matching, te)
			} else {
				other = append(other, te)
			}
		}
	}
	if len(exact) > 0 || len(matching) > 0 {
		return append(exact, matching...)
	}
	return other
}

func testFunction(e *store.Entity) bool {
	if e == nil || !testPath(e.FilePath) || e.EntityType == "import" {
		return false
	}
	switch path.Ext(e.FilePath) {
	case ".go":
		return strings.HasPrefix(e.Name, "Test") || strings.HasPrefix(e.Name, "Fuzz") || strings.HasPrefix(e.Name, "Example")
	case ".py":
		return strings.HasPrefix(e.Name, "test_")
	}
	return e.EntityType == "function" || e.EntityType == "method" || strings.HasPrefix(e.Name, "test")
}

// Prefer tests with actual call edges. Fall back to sibling test files when
// language extraction or dynamic dispatch leaves the call graph incomplete.
// Multiple dependency types can connect the same two declarations.
func distinctDependents(g *graph.Graph, id string) []string {
	ids := slices.Clone(g.Predecessors(id))
	sort.Strings(ids)
	return slices.Compact(ids)
}

func callerCount(g *graph.Graph, id string) int {
	n := 0
	for _, from := range distinctDependents(g, id) {
		if slices.Contains(g.Calls[from], id) {
			n++
		}
	}
	return n
}

func neighborhood(db *store.Store, g *graph.Graph, e *store.Entity, pending map[string]string) (tests, dependents []string, basis string) {
	if testPath(e.FilePath) {
		return nil, nil, ""
	}
	ids := distinctDependents(g, e.ID)
	for _, id := range ids[:min(24, len(ids))] {
		te, err := db.GetEntity(id)
		if err != nil || te == nil || te.Status != "active" || pending[te.FilePath] != "" {
			continue
		}
		if !testPath(te.FilePath) && len(dependents) < 3 {
			dependents = append(dependents, te.Name+" "+formatLocation(te))
		}
		if testFunction(te) && len(tests) < 3 && slices.Contains(g.Calls[id], e.ID) {
			basis = "direct call"
			tests = append(tests, formatLocation(te))
		}
		if len(tests) == 3 && len(dependents) == 3 {
			break
		}
	}
	if len(tests) == 0 {
		rows, err := db.DB().Query("SELECT DISTINCT test_file,test_name FROM test_entity_map WHERE entity_id=? ORDER BY test_file,test_name LIMIT 12", e.ID)
		if err == nil {
			for rows.Next() && len(tests) < 3 {
				var file, name string
				if rows.Scan(&file, &name) == nil && pending[file] == "" && filepath.IsLocal(file) {
					tests = append(tests, file+" "+name)
					basis = "imported coverage"
				}
			}
			rows.Close()
		}
	}
	if len(tests) == 0 {
		for _, te := range FindRelatedTests(db, e) {
			if pending[te.FilePath] == "" {
				basis = "nearby test file"
				tests = append(tests, formatLocation(te))
			}
			if len(tests) == 3 {
				break
			}
		}
	}
	sort.Strings(tests)
	return tests, dependents, basis
}

// estimateTokensForEntity estimates tokens for a single entity at given density.
func estimateTokensForEntity(e *store.Entity, density output.Density) int {
	base := 10
	nameTokens := len(strings.Fields(e.Name)) + 2
	switch density {
	case output.DensitySparse:
		return base + nameTokens + 5
	case output.DensityDense:
		sigTokens := len(strings.Fields(e.Signature))
		return base + nameTokens + sigTokens + 35
	default: // medium, smart
		sigTokens := len(strings.Fields(e.Signature)) + 5
		return base + nameTokens + sigTokens + 10
	}
}

// AddCoverageToRelevantEntity adds coverage data to a RelevantEntity.
// It retrieves coverage information from the database and sets the Coverage
// and CoverageWarning fields on the entity.
func AddCoverageToRelevantEntity(relEntity *output.RelevantEntity, entityID string, pageRank float64, storeDB *store.Store) {
	cov, err := coverage.GetEntityCoverage(storeDB, entityID)
	if err != nil {
		// No coverage data available for this entity
		return
	}

	// Set coverage percentage
	relEntity.Coverage = fmt.Sprintf("%.1f%%", cov.CoveragePercent)

	// Check if this is a keystone with low coverage (< 50%)
	// Keystones are entities with PageRank >= 0.15 or high importance
	isKeystone := pageRank >= 0.15
	if isKeystone && cov.CoveragePercent < 50.0 {
		relEntity.CoverageWarning = "Keystone below 50% - add tests before modifying"
	}
}

// mapStoreEntityTypeToString converts store entity type to output type string
func mapStoreEntityTypeToString(t string) string {
	switch strings.ToLower(t) {
	case "function", "func":
		return "function"
	case "method":
		return "method"
	case "type", "struct", "class":
		return "struct"
	case "interface":
		return "interface"
	case "constant", "const", "var", "variable":
		return "constant"
	default:
		return t
	}
}

// Package guard checks Git snapshots against the last successful Cortex scan.
package guard

import (
	"fmt"
	"sort"
	"strings"

	"github.com/anthropics/cx/internal/coverage"
	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/graph"
	"github.com/anthropics/cx/internal/store"
)

type Options struct {
	Files                                    []string
	All, Staged, FailOnWarnings, NoDeadCheck bool
	MinCoverage                              float64
}

// GuardOutput represents the guard check results
type GuardOutput struct {
	Summary         *GuardSummary `yaml:"summary" json:"summary"`
	Errors          []GuardIssue  `yaml:"errors,omitempty" json:"errors,omitempty"`
	Warnings        []GuardIssue  `yaml:"warnings,omitempty" json:"warnings,omitempty"`
	FilesChecked    []string      `yaml:"files_checked" json:"files_checked"`
	Recommendations []string      `yaml:"recommendations,omitempty" json:"recommendations,omitempty"`
}

// GuardSummary contains aggregate statistics
type GuardSummary struct {
	FilesChecked     int    `yaml:"files_checked" json:"files_checked"`
	EntitiesAffected int    `yaml:"entities_affected" json:"entities_affected"`
	ErrorCount       int    `yaml:"error_count" json:"error_count"`
	WarningCount     int    `yaml:"warning_count" json:"warning_count"`
	DriftDetected    bool   `yaml:"drift_detected" json:"drift_detected"`
	CoverageIssues   int    `yaml:"coverage_issues" json:"coverage_issues"`
	SignatureChanges int    `yaml:"signature_changes" json:"signature_changes"`
	DeadCodeCount    int    `yaml:"dead_code_count" json:"dead_code_count"`
	PassStatus       string `yaml:"pass_status" json:"pass_status"` // pass, warnings, fail
}

// GuardIssue represents a single error or warning
type GuardIssue struct {
	Source     string `yaml:"source" json:"source"`
	Type       string `yaml:"type" json:"type"` // coverage_regression, untested_code, signature_change, drift
	Entity     string `yaml:"entity" json:"entity"`
	File       string `yaml:"file" json:"file"`
	Message    string `yaml:"message" json:"message"`
	Suggestion string `yaml:"suggestion,omitempty" json:"suggestion,omitempty"`
}

// guardEntity holds entity info during guard analysis
type guardEntity struct {
	source      string
	entity      *store.Entity
	metrics     *store.Metrics
	coverage    *coverage.EntityCoverage
	drifted     bool
	driftType   string
	isNew       bool
	sigChanged  bool
	callerCount int
}

func Check(root string, storeDB *store.Store, g *graph.Graph, opts Options) (*GuardOutput, error) {
	snapshots, err := readChanges(root, opts)
	if err != nil {
		return nil, err
	}
	output := &GuardOutput{Summary: &GuardSummary{}, FilesChecked: []string{}}
	checked := map[string]bool{}
	entities := make(map[string]*guardEntity)
	driftCount, signatureChanges, coverageIssues, deadCodeCount := 0, 0, 0, 0
	for _, file := range snapshots {
		path := file.path
		if !checked[path] {
			output.FilesChecked = append(output.FilesChecked, path)
			checked[path] = true
		}
		stored, err := storeDB.QueryEntities(store.EntityFilter{FilePath: path, Status: "active"})
		if err != nil {
			return nil, err
		}
		current, err := parseSnapshot(root, file)
		if err != nil {
			return nil, fmt.Errorf("check %s (%s): %w", path, file.source, err)
		}
		// Pair by receiver and name so moving a function doesn't make it new.
		byName := map[string][]*extract.Entity{}
		for _, e := range current {
			k := e.Receiver + "." + e.Name
			if e.Kind != extract.ImportEntity {
				byName[k] = append(byName[k], e)
			}
		}
		for _, old := range stored {
			if old.FilePath != path || old.EntityType == "import" {
				continue
			}
			ge := &guardEntity{entity: old, source: file.source}
			ge.metrics, _ = storeDB.GetMetrics(old.ID)
			ge.coverage, _ = coverage.GetEntityCoverage(storeDB, old.ID)
			ge.callerCount = len(g.Predecessors(old.ID))
			entities[file.source+old.ID] = ge
			k := old.Receiver + "." + old.Name
			if len(byName[k]) == 0 {
				ge.drifted = true
				ge.driftType = "missing"
				driftCount++
				continue
			}
			e := byName[k][0]
			byName[k] = byName[k][1:]
			if old.SigHash != "" && e.SigHash != "" && old.SigHash != e.SigHash {
				ge.sigChanged = true
				signatureChanges++
			} else if old.BodyHash != e.BodyHash {
				ge.drifted = true
				ge.driftType = "body"
				driftCount++
			}
		}
		for _, matches := range byName {
			for _, e := range matches {
				id := e.GenerateEntityID()
				entities[file.source+id] = &guardEntity{source: file.source, isNew: true, entity: &store.Entity{
					ID: id, Name: e.Name, EntityType: string(e.Kind), FilePath: path, LineStart: int(e.StartLine), Visibility: string(e.Visibility),
				}}
			}
		}
	}
	output.Summary.FilesChecked = len(output.FilesChecked)
	output.Summary.EntitiesAffected = len(entities)
	output.Summary.SignatureChanges = signatureChanges

	// Generate errors and warnings
	for _, ge := range entities {
		// Compute keystone threshold dynamically
		isKeystone := ge.metrics != nil && isKeystoneEntity(ge.metrics, entities)

		// ERROR: Coverage regression on keystone
		if isKeystone && ge.coverage != nil && ge.coverage.CoveragePercent < opts.MinCoverage {
			output.Errors = append(output.Errors, GuardIssue{
				Source:     ge.source,
				Type:       "coverage_regression",
				Entity:     ge.entity.Name,
				File:       ge.entity.FilePath,
				Message:    fmt.Sprintf("Keystone %s coverage is %.1f%% (below %.0f%% threshold)", ge.entity.Name, ge.coverage.CoveragePercent, opts.MinCoverage),
				Suggestion: "Add tests before committing",
			})
			coverageIssues++
		}

		// WARNING: New untested entity
		if ge.isNew {
			output.Warnings = append(output.Warnings, GuardIssue{
				Source:     ge.source,
				Type:       "untested_code",
				Entity:     ge.entity.Name,
				File:       ge.entity.FilePath,
				Message:    fmt.Sprintf("New entity %s has no test coverage", ge.entity.Name),
				Suggestion: "Consider adding tests",
			})

			// WARNING: Dead on arrival (new private entity with zero callers)
			if !opts.NoDeadCheck && (ge.entity.Visibility == "priv" || ge.entity.Visibility == "private") {
				// Filter out known entry points (init, main, cobra handlers)
				if !IsKnownEntryPoint(ge.entity) {
					// Check for callers in the graph
					if len(g.Predecessors(ge.entity.ID)) == 0 {
						output.Warnings = append(output.Warnings, GuardIssue{
							Source:     ge.source,
							Type:       "dead_on_arrival",
							Entity:     ge.entity.Name,
							File:       ge.entity.FilePath,
							Message:    fmt.Sprintf("New entity %s has no callers - dead on arrival?", ge.entity.Name),
							Suggestion: "Add a caller or remove the unused code",
						})
						deadCodeCount++
					}
				}
			}
		}

		if ge.sigChanged || ge.driftType == "missing" {
			issue := GuardIssue{Type: "signature_change", Entity: ge.entity.Name, File: ge.entity.FilePath, Source: ge.source, Suggestion: "Verify callers against the updated definition"}
			action := "signature changed"
			if ge.driftType == "missing" {
				issue.Type = "removed"
				action = "removed"
			}
			issue.Message = fmt.Sprintf("%s %s (%s), %d callers may be affected", ge.entity.Name, action, ge.source, ge.callerCount)
			if ge.callerCount > 0 {
				output.Errors = append(output.Errors, issue)
			} else {
				output.Warnings = append(output.Warnings, issue)
			}
		}
		// WARNING: Graph drift
		if ge.drifted && ge.driftType == "body" {
			output.Warnings = append(output.Warnings, GuardIssue{
				Source:     ge.source,
				Type:       "drift",
				Entity:     ge.entity.Name,
				File:       ge.entity.FilePath,
				Message:    fmt.Sprintf("%s has drifted since last scan", ge.entity.Name),
				Suggestion: "Run 'cx scan' to update the graph",
			})
		}
	}

	output.Summary.DriftDetected = driftCount > 0 || signatureChanges > 0
	output.Summary.CoverageIssues = coverageIssues
	output.Summary.DeadCodeCount = deadCodeCount
	output.Summary.ErrorCount = len(output.Errors)
	output.Summary.WarningCount = len(output.Warnings)

	// Sort issues by file then entity
	sort.Slice(output.Errors, func(i, j int) bool {
		if output.Errors[i].File != output.Errors[j].File {
			return output.Errors[i].File < output.Errors[j].File
		}
		return output.Errors[i].Entity < output.Errors[j].Entity
	})
	sort.Slice(output.Warnings, func(i, j int) bool {
		if output.Warnings[i].File != output.Warnings[j].File {
			return output.Warnings[i].File < output.Warnings[j].File
		}
		return output.Warnings[i].Entity < output.Warnings[j].Entity
	})

	// Build recommendations
	if output.Summary.ErrorCount > 0 {
		output.Recommendations = append(output.Recommendations, "Fix errors before committing")
	}
	if driftCount > 0 {
		output.Recommendations = append(output.Recommendations, "Run 'cx scan' to update the code graph")
	}
	if coverageIssues > 0 {
		output.Recommendations = append(output.Recommendations, "Add tests for undertested keystones")
	}
	if signatureChanges > 0 {
		output.Recommendations = append(output.Recommendations, "Review callers of changed signatures")
	}
	if deadCodeCount > 0 {
		output.Recommendations = append(output.Recommendations, "Wire up or remove new entities with no callers")
	}

	output.Summary.PassStatus = "pass"
	if len(output.Warnings) > 0 {
		output.Summary.PassStatus = "warnings"
	}
	if len(output.Errors) > 0 || (opts.FailOnWarnings && len(output.Warnings) > 0) {
		output.Summary.PassStatus = "fail"
	}
	return output, nil
}

// isKeystoneEntity determines if an entity is a keystone based on dynamic threshold
func isKeystoneEntity(metrics *store.Metrics, allEntities map[string]*guardEntity) bool {
	if metrics == nil || metrics.PageRank == 0 {
		return false
	}

	// Collect all PageRank values
	var pageranks []float64
	for _, ge := range allEntities {
		if ge.metrics != nil && ge.metrics.PageRank > 0 {
			pageranks = append(pageranks, ge.metrics.PageRank)
		}
	}

	if len(pageranks) == 0 {
		return false
	}

	// Sort descending
	sort.Slice(pageranks, func(i, j int) bool {
		return pageranks[i] > pageranks[j]
	})

	// Top 5% or minimum of 10
	topN := len(pageranks) / 20
	if topN < 10 {
		topN = 10
	}
	if topN > len(pageranks) {
		topN = len(pageranks)
	}

	threshold := pageranks[topN-1]
	return metrics.PageRank >= threshold
}

// IsKnownEntryPoint returns true if the entity is a known entry point or false positive.
// These are symbols that appear to have no callers but are actually used via:
// - Go runtime (init functions)
// - Cobra command registration (run* handlers)
// - Local variables incorrectly parsed as package-level symbols
func IsKnownEntryPoint(e *store.Entity) bool {
	name := e.Name
	entityType := strings.ToLower(e.EntityType)

	// init() and main() functions are runtime entry points
	if (name == "init" || name == "main") && (entityType == "function" || entityType == "func") {
		return true
	}

	// Cobra command handlers: run*, Run* functions in cmd package
	if strings.Contains(e.FilePath, "/cmd/") {
		if strings.HasPrefix(name, "run") || strings.HasPrefix(name, "Run") {
			if entityType == "function" || entityType == "func" {
				return true
			}
		}
	}

	// Skip local variables that were incorrectly parsed as constants
	// These typically have very short line spans (single line) and common variable names
	if entityType == "constant" || entityType == "const" || entityType == "var" || entityType == "variable" {
		// Single-line "constants" with common local variable names are likely false positives
		isSingleLine := e.LineEnd == nil || *e.LineEnd == e.LineStart
		if isSingleLine && isCommonLocalVarName(name) {
			return true
		}
	}

	return false
}

// isCommonLocalVarName returns true for names that are commonly used as local variables
func isCommonLocalVarName(name string) bool {
	commonNames := map[string]bool{
		"err": true, "ctx": true, "ok": true, "i": true, "j": true, "k": true,
		"n": true, "s": true, "b": true, "r": true, "w": true,
		"buf": true, "tmp": true, "result": true, "results": true,
		"data": true, "out": true, "in": true, "stdin": true, "stdout": true, "stderr": true,
		"args": true, "opts": true, "cfg": true, "config": true,
		"req": true, "resp": true, "res": true, "cmd": true,
		"db": true, "tx": true, "rows": true, "row": true,
		"file": true, "f": true, "path": true, "dir": true,
		"name": true, "id": true, "ids": true, "key": true, "val": true, "value": true,
		"msg": true, "line": true, "lines": true, "text": true,
		"count": true, "total": true, "sum": true, "len": true,
		"start": true, "end": true, "idx": true, "index": true,
		"item": true, "items": true, "elem": true, "entry": true, "entries": true,
		"node": true, "nodes": true, "child": true, "children": true, "parent": true,
		"src": true, "dst": true, "old": true, "new": true,
		"matched": true, "found": true, "exists": true, "done": true,
		"wg": true, "mu": true, "lock": true, "ch": true,
		"t": true, "v": true, "x": true, "y": true, "z": true,
		// Cortex-specific common locals
		"entities": true, "entity": true, "deps": true, "metrics": true,
		"storeDB": true, "cxDir": true, "baseDir": true, "filePath": true,
		"beadsDir": true, "jsonlPath": true,
	}
	return commonNames[name]
}

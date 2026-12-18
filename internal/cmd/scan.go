// Package cmd implements the scan command for cx CLI.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/embeddings"
	"github.com/anthropics/cx/internal/exclude"
	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/graph"
	"github.com/anthropics/cx/internal/metrics"
	"github.com/anthropics/cx/internal/output"
	"github.com/anthropics/cx/internal/parser"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
)

// scanCmd represents the scan command
var scanCmd = &cobra.Command{
	Use:   "scan [path]",
	Short: "Scan a codebase and build the context graph",
	Long: `Scan traverses the specified directory (or current directory if none given),
parses source files, and builds a context graph of all code entities.

Auto-initializes the .cx directory if it doesn't exist.

The scan process:
  1. Discovers all source files matching supported languages
  2. Parses each file using tree-sitter grammars
  3. Extracts symbols (functions, classes, types, variables)
  4. Compares with existing entities (create/update/archive)
  5. Updates the .cx/cortex/ file index

Supported languages: Go, TypeScript, JavaScript, Java, Rust, Python, C, C++, C#, PHP, Kotlin, Ruby

Auto-excludes dependency directories (disable with --no-auto-exclude):
  - Rust target/ (when Cargo.toml exists)
  - Go vendor/ (when vendor/modules.txt exists)
  - Node node_modules/ (when package.json exists)
  - PHP vendor/ (when vendor/autoload.php exists)
  - Python virtual environments (directories with pyvenv.cfg)

Examples:
  cx scan                    # Scan current directory (auto-init if needed)
  cx scan ./src              # Scan specific directory
  cx scan --incremental      # Skip unchanged files (fast inner loop)
  cx scan --force            # Force full rescan
  cx scan --overview         # Scan + show project overview
  cx scan --lang go          # Scan only Go files
  cx scan --dry-run          # Show what would be created
  cx scan --no-auto-exclude  # Don't auto-exclude dependency directories
  cx scan --tag v1.0         # Create tag usable as: cx show Entity --at v1.0
  cx scan --embed            # Generate embeddings for semantic search
  cx scan -v                 # Verbose: shows auto-excluded directories`,
	Args: cobra.MaximumNArgs(1),
	RunE: runScan,
}

// Command-line flags
var (
	scanLang          string
	scanExclude       []string
	scanDryRun        bool
	scanForce         bool
	scanIncremental   bool
	scanOverview      bool
	scanNoAutoExclude bool
	scanDiff          bool
	scanTag           string
	scanEmbed         bool
)

func init() {
	rootCmd.AddCommand(scanCmd)

	// Scan-specific flags
	scanCmd.Flags().StringVar(&scanLang, "lang", "", "Language (default: auto-detect from extensions)")
	scanCmd.Flags().StringSliceVar(&scanExclude, "exclude", nil, "Exclude patterns (comma-separated globs)")
	scanCmd.Flags().BoolVar(&scanDryRun, "dry-run", false, "Show what would be created")
	scanCmd.Flags().BoolVar(&scanForce, "force", false, "Rescan all files, even when --incremental is enabled")
	scanCmd.Flags().BoolVar(&scanIncremental, "incremental", false, "Skip unchanged files using the file index")
	scanCmd.Flags().BoolVar(&scanOverview, "overview", false, "Show project overview after scan (replaces quickstart)")
	scanCmd.Flags().BoolVar(&scanNoAutoExclude, "no-auto-exclude", false, "Disable automatic exclusion of dependency directories")
	scanCmd.Flags().BoolVar(&scanDiff, "diff", false, "Show what changed since previous scan")
	scanCmd.Flags().StringVar(&scanTag, "tag", "", "Create a Dolt tag after scan (usable as ref for --at, --since)")
	scanCmd.Flags().BoolVar(&scanEmbed, "embed", false, "Generate embeddings for semantic search after scan")
}

// scanStats tracks scan statistics for summary output
type scanStats struct {
	filesScanned  int
	entitiesTotal int
	created       int
	updated       int
	unchanged     int
	archived      int
	skipped       int
	errors        int
	depsExtracted int
	depsResolved  int
	depsPersisted int
}

// fileScanResult holds the results from scanning a single file.
// Used in the two-pass architecture to keep parse results alive for call graph extraction.
type fileScanResult struct {
	path        string
	relPath     string
	fileHash    string
	parseResult *parser.ParseResult
	entities    []extract.EntityWithNode
	language    parser.Language
	unchanged   bool // true if file was unchanged and skipped (entities should be preserved)
}

// runScan implements the scan command logic
func runScan(cmd *cobra.Command, args []string) error {
	// Track scan start time for duration calculation
	scanStartTime := time.Now()

	// Determine scan path
	scanPath := "."
	if len(args) > 0 {
		scanPath = args[0]
	}

	// Resolve to absolute path
	absPath, err := filepath.Abs(scanPath)
	if err != nil {
		return fmt.Errorf("resolving path: %w", err)
	}
	scanPath = absPath

	// Load config
	cfg, err := config.Load(scanPath)
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	// Merge exclude patterns (CLI flags take precedence)
	excludes := cfg.Scan.Exclude
	if len(scanExclude) > 0 {
		excludes = append(excludes, scanExclude...)
	}

	// Auto-exclude dependency directories (unless disabled)
	var autoExcludeResult *exclude.AutoExcludeResult
	if !scanNoAutoExclude {
		autoExcludeResult = exclude.DetectAutoExcludes(absPath)
		excludes = append(excludes, autoExcludeResult.Directories...)

		// Verbose output for auto-excludes
		if verbose && len(autoExcludeResult.Directories) > 0 && !quiet {
			fmt.Println("Auto-excluded dependency directories:")
			for _, dir := range autoExcludeResult.Directories {
				fmt.Printf("  %s: %s\n", dir, autoExcludeResult.Reasons[dir])
			}
			fmt.Println()
		}
	}

	// Determine language(s) to scan
	var languages []parser.Language
	if scanLang != "" {
		// Explicit language specified
		lang, err := parseLanguageFlag(scanLang)
		if err != nil {
			return err
		}
		languages = []parser.Language{lang}
	} else {
		// Auto-detect languages from file extensions
		languages = detectLanguages(scanPath, excludes)
		if len(languages) == 0 {
			// Fallback to Go if no recognizable source files found
			languages = []parser.Language{parser.Go}
		}
	}

	// Use the same boundary as startup, queries and guard, even from a subdirectory.
	cxDir, err := config.FindConfigDir(scanPath)
	if errors.Is(err, config.ErrConfigNotFound) {
		root, err := config.ProjectRoot(scanPath)
		if err != nil {
			return err
		}
		cxDir, err = config.EnsureConfigDir(root)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	projectRoot := filepath.Dir(cxDir)
	relScanPath, err := filepath.Rel(projectRoot, scanPath)
	if err != nil || !filepath.IsLocal(relScanPath) {
		return fmt.Errorf("scan path %q is outside project %q", scanPath, projectRoot)
	}
	// Normalize paths to forward slashes for cross-platform consistency
	relScanPath = filepath.ToSlash(relScanPath)
	// Normalize: "." means full project scan
	isFullScan := relScanPath == "."

	storeDB, err := store.Open(cxDir)
	if err != nil {
		return fmt.Errorf("failed to open store: %w", err)
	}
	defer storeDB.Close()

	// Output writer (CGF sparse format for scan summary)
	w := output.NewCGFWriter(os.Stdout, output.CGFSparse)
	if !quiet {
		if err := w.WriteHeader(); err != nil {
			return fmt.Errorf("writing header: %w", err)
		}
	}

	stats := &scanStats{}

	inScope := func(path string) bool {
		if scanLang != "" && !isSourceFile(path, languages[0]) {
			return false
		}
		return isFullScan || strings.HasPrefix(path, relScanPath+"/") || path == relScanPath
	}
	// Read once instead of doing a lookup for every symbol. Include archived
	// rows so identical code restored at the same location becomes active.
	existing, err := storeDB.QueryEntities(store.EntityFilter{})
	if err != nil {
		return fmt.Errorf("load symbols: %w", err)
	}
	byID := make(map[string]*store.Entity, len(existing))
	for _, e := range existing {
		byID[e.ID] = e
	}
	indexed, err := storeDB.GetAllFileEntries()
	if err != nil {
		return err
	}

	// PASS 1: Scan all files, extract entities, keep ASTs in memory
	// Iterate through all detected languages to support multi-language projects
	// ============================================================
	var fileResults []fileScanResult
	defer func() {
		for _, fr := range fileResults {
			if fr.parseResult != nil {
				fr.parseResult.Close()
			}
		}
	}()

	// Track files already scanned to avoid processing the same file with multiple languages.
	// This is important for .h files which can match both C and C++ in mixed projects.
	scannedFiles := make(map[string]bool)

	for _, lang := range languages {
		var filePaths []string

		// Collect all file paths for this language
		err = filepath.Walk(scanPath, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}

			if info.IsDir() {
				if path != scanPath && shouldExcludeDir(path, scanPath, excludes) {
					return filepath.SkipDir
				}
				return nil
			}

			if !info.Mode().IsRegular() || !isSourceFile(path, lang) {
				return nil
			}

			if shouldExcludeFile(path, scanPath, excludes) {
				stats.skipped++
				return nil
			}

			// Skip files already scanned by a previous language
			if scannedFiles[path] {
				return nil
			}

			filePaths = append(filePaths, path)
			return nil
		})

		if err != nil {
			return fmt.Errorf("walking directory: %w", err)
		}

		// Skip if no files found for this language
		if len(filePaths) == 0 {
			continue
		}

		// Create parser for this language
		p, err := parser.NewParser(lang)
		if err != nil {
			return fmt.Errorf("create %s parser: %w", lang, err)
		}

		// Process each file in pass 1
		// Use projectRoot as base path so entity file paths match existing DB entries
		for _, path := range filePaths {
			result := scanFilePass1(path, projectRoot, p, storeDB, stats)
			if result == nil {
				p.Close()
				return fmt.Errorf("could not read, parse or extract %s; previous index retained", path)
			}
			fileResults = append(fileResults, *result)
			// Mark file as scanned to avoid re-processing with another language
			scannedFiles[path] = true
		}

		// Close parser for this language before moving to next
		p.Close()
	}

	// ============================================================
	// Refresh skipped callers if the set of definitions changed (IDs include
	// line numbers). Body-only edits can resolve against stored symbols.
	changed := make(map[string]bool)
	seenFiles := make(map[string]bool)
	definitions := make(map[string]bool)
	relink := false
	for _, fr := range fileResults {
		seenFiles[fr.relPath] = true
		if fr.unchanged {
			continue
		}
		changed[fr.relPath] = true
		for _, entry := range fr.entities {
			id := entry.Entity.GenerateEntityID()
			definitions[id] = true
			if old := byID[id]; old == nil || old.Status != "active" || old.Receiver != entry.Entity.Receiver {
				relink = true
			}
		}
	}
	var update store.ScanUpdate
	for _, f := range indexed {
		if inScope(f.FilePath) && !seenFiles[f.FilePath] {
			changed[f.FilePath] = true
			update.Removed = append(update.Removed, f.FilePath)
		}
	}
	for _, old := range existing {
		if old.Status != "active" || !inScope(old.FilePath) {
			continue
		}
		if !seenFiles[old.FilePath] {
			changed[old.FilePath] = true
		}
		if changed[old.FilePath] && !definitions[old.ID] {
			update.Archived = append(update.Archived, old.ID)
			relink = true
		}
	}
	if relink {
		for i, fr := range fileResults {
			if !fr.unchanged {
				continue
			}
			p, err := parser.NewParser(fr.language)
			if err != nil {
				return err
			}
			fresh := scanFilePass1(fr.path, projectRoot, p, nil, stats)
			p.Close()
			if fresh == nil {
				return fmt.Errorf("could not refresh callers in %s", fr.relPath)
			}
			fileResults[i] = *fresh
			stats.skipped--
			changed[fr.relPath] = true
		}
	}

	update.Full = isFullScan && scanLang == "" && (!scanIncremental || relink || scanForce)
	var allEntities []extract.CallGraphEntity
	for _, old := range existing {
		if old.Status != "active" {
			continue
		}
		if changed[old.FilePath] {
			if !update.Full {
				update.ReplaceFrom = append(update.ReplaceFrom, old.ID)
			}
			continue
		}
		e := extract.Entity{Name: old.Name, Receiver: old.Receiver, File: old.FilePath, Kind: extract.EntityKind(old.EntityType)}
		cge := e.ToCallGraphEntity()
		cge.ID = old.ID
		cge.Location = fmt.Sprintf("%s:%d", old.FilePath, old.LineStart)
		allEntities = append(allEntities, cge)
	}
	for _, fr := range fileResults {
		if fr.unchanged {
			continue
		}
		update.Files = append(update.Files, &store.FileIndex{FilePath: fr.relPath, ScanHash: fr.fileHash})
		for _, entry := range fr.entities {
			entity := entry.Entity
			cge := entity.ToCallGraphEntity()
			cge.Node = entry.Node
			allEntities = append(allEntities, cge)
			stats.entitiesTotal++
			status, row := scanEntity(entity, cge.ID, byID[cge.ID], stats)
			writeEntityWithStatus(w, entity, status)
			if row != nil {
				if old := byID[cge.ID]; old != nil && embeddings.ContentHash(old) != embeddings.ContentHash(row) {
					update.InvalidateEmbeddings = append(update.InvalidateEmbeddings, cge.ID)
				}
				update.Entities = append(update.Entities, row)
			}
		}
	}
	// Keep name resolution stable across full and incremental scans.
	sort.SliceStable(allEntities, func(i, j int) bool { return allEntities[i].Location < allEntities[j].Location })
	entityByName := make(map[string]*extract.CallGraphEntity)
	entityByID := make(map[string]*extract.CallGraphEntity)
	// Second pass: build lookup maps with stable pointers
	for i := range allEntities {
		e := &allEntities[i]
		entityByName[e.Name] = e
		if e.QualifiedName != "" {
			entityByName[e.QualifiedName] = e
		}
		if e.ID != "" {
			entityByID[e.ID] = e
		}
	}

	// Extract dependencies from each file using shared lookup maps
	for _, fr := range fileResults {
		if fr.parseResult == nil {
			continue
		}

		// Convert this file's entities to CallGraphEntity slice (only for iteration)
		var fileEntities []extract.CallGraphEntity
		for _, ewn := range fr.entities {
			cge := ewn.Entity.ToCallGraphEntity()
			cge.Node = ewn.Node
			fileEntities = append(fileEntities, cge)
		}

		// Create call graph extractor with shared lookup maps
		// Dispatch to language-specific extractor
		var deps []extract.Dependency
		var extractErr error

		switch fr.parseResult.Language {
		case parser.Go:
			extractor := extract.NewCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.TypeScript, parser.JavaScript:
			extractor := extract.NewTypeScriptCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.Python:
			extractor := extract.NewPythonCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.Java:
			extractor := extract.NewJavaCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.Rust:
			extractor := extract.NewRustCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.C:
			extractor := extract.NewCCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.Cpp:
			extractor := extract.NewCppCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.CSharp:
			extractor := extract.NewCSharpCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.PHP:
			extractor := extract.NewPHPCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.Ruby:
			extractor := extract.NewRubyCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		case parser.Kotlin:
			extractor := extract.NewKotlinCallGraphExtractorWithMaps(fr.parseResult, fileEntities, entityByName, entityByID)
			deps, extractErr = extractor.ExtractDependencies()
		default:
			// Unsupported language for call graph extraction
			continue
		}

		if extractErr != nil {
			return fmt.Errorf("extract dependencies for %s: %w", fr.relPath, extractErr)
		}

		stats.depsExtracted += len(deps)

		// Collect resolved dependencies for bulk insertion

		for _, dep := range deps {
			if dep.ToID != "" {
				stats.depsResolved++
				update.Dependencies = append(update.Dependencies, &store.Dependency{
					FromID:  dep.FromID,
					ToID:    dep.ToID,
					DepType: string(dep.DepType),
				})
			}
		}

	}
	if !scanDryRun {
		if err := storeDB.ApplyScan(update); err != nil {
			return fmt.Errorf("persist scan: %w", err)
		}
		stats.archived = len(update.Archived)
		stats.depsPersisted = len(update.Dependencies)
	}

	// Print summary (unless quiet mode)
	if !quiet {
		w.WriteBlankLine()
		w.WriteComment(fmt.Sprintf("Scanned %d files, %d entities", stats.filesScanned, stats.entitiesTotal))
		w.WriteComment(fmt.Sprintf("Created: %d, Updated: %d, Unchanged: %d, Archived: %d",
			stats.created, stats.updated, stats.unchanged, stats.archived))
		if stats.depsExtracted > 0 {
			w.WriteComment(fmt.Sprintf("Dependencies: %d extracted, %d resolved, %d persisted",
				stats.depsExtracted, stats.depsResolved, stats.depsPersisted))
		}
		if stats.skipped > 0 || stats.errors > 0 {
			w.WriteComment(fmt.Sprintf("Skipped: %d, Errors: %d", stats.skipped, stats.errors))
		}
	}

	// Show overview if requested (--overview flag)
	if scanOverview && !scanDryRun {
		if err := showScanOverview(storeDB, projectRoot, cfg); err != nil {
			// Non-fatal: just log warning if overview fails
			if !quiet {
				fmt.Fprintf(os.Stderr, "Warning: overview failed: %v\n", err)
			}
		}
	}

	// Create Dolt commit after successful scan (skip for dry-run)
	if !scanDryRun && stats.errors == 0 {
		// Version the vectors with the source they describe. If inference
		// fails, keep the graph usable and return a nonzero exit after commit.
		var embedErr error
		if scanEmbed {
			embedErr = generateEmbeddings(storeDB, w)
		}
		// Calculate scan duration
		scanDuration := time.Since(scanStartTime)

		// Get git context from the project being scanned
		gitCommit := getGitCommit(projectRoot)
		gitBranch := getGitBranch(projectRoot)

		// Save scan metadata
		meta := &store.ScanMetadata{
			GitCommit:         gitCommit,
			GitBranch:         gitBranch,
			FilesScanned:      stats.filesScanned,
			EntitiesFound:     stats.entitiesTotal,
			DependenciesFound: stats.depsPersisted,
			DurationMs:        int(scanDuration.Milliseconds()),
		}
		if err := storeDB.SaveScanMetadata(meta); err != nil {
			return fmt.Errorf("save scan metadata: %w", err)
		}

		// Format commit message: cx scan: {entities} entities, {deps} deps [{branch}@{commit}]
		commitMsg := fmt.Sprintf("cx scan: %d entities, %d deps", stats.entitiesTotal, stats.depsPersisted)
		if gitBranch != "" || gitCommit != "" {
			commitMsg += fmt.Sprintf(" [%s@%s]", gitBranch, gitCommit)
		}

		// Create Dolt commit
		if _, err := storeDB.DoltCommit(commitMsg); err != nil {
			return fmt.Errorf("commit scan: %w", err)
		}
		if verbose {
			w.WriteComment(fmt.Sprintf("Dolt commit: %s", commitMsg))
		}
		if embedErr != nil {
			return fmt.Errorf("graph saved, embeddings incomplete: %w (retry with cx scan --incremental --embed)", embedErr)
		}

		if scanTag != "" {
			tagMsg := fmt.Sprintf("cx scan tag: %d entities [%s@%s]", stats.entitiesTotal, gitBranch, gitCommit)
			if err := storeDB.DoltTag(scanTag, tagMsg); err != nil {
				return fmt.Errorf("scan committed, could not create tag %q: %w", scanTag, err)
			} else if !quiet {
				w.WriteComment(fmt.Sprintf("Tagged: %s", scanTag))
			}
		}

		// Show diff summary if --diff flag is set
		if scanDiff && !quiet {
			// Query diff between previous commit (HEAD~1) and current (HEAD)
			added, modified, removed, err := storeDB.DoltDiffSummary("HEAD~1", "HEAD")
			if err == nil && (added > 0 || modified > 0 || removed > 0) {
				w.WriteBlankLine()
				w.WriteComment(fmt.Sprintf("Changes: %d added, %d modified, %d removed", added, modified, removed))
			} else if err != nil && verbose {
				w.WriteComment(fmt.Sprintf("Note: unable to compute diff (may be first scan): %v", err))
			}
		}
	}

	return nil
}

// scanFilePass1 handles the first pass of scanning: parse file and extract entities with AST nodes.
// Returns a marker for unchanged files and nil for a failed scan.
func scanFilePass1(path, basePath string, p *parser.Parser, storeDB *store.Store, stats *scanStats) *fileScanResult {
	stats.filesScanned++

	// Read file
	content, err := os.ReadFile(path)
	if err != nil {
		stats.errors++
		return nil
	}

	// Check if file changed (via store file index)
	fileHash := extract.ComputeFileHash(content)
	relPath := getRelativePath(path, basePath)

	if storeDB != nil && scanIncremental && !scanForce {
		changed, err := storeDB.IsFileChanged(relPath, fileHash)
		if err == nil && !changed {
			stats.skipped++
			stats.filesScanned-- // Don't count skipped files
			// Return a marker for unchanged file so its entities can be preserved
			return &fileScanResult{
				path:      path,
				relPath:   relPath,
				fileHash:  fileHash,
				unchanged: true,
				language:  p.Language(),
			}
		}
	}

	// Parse file
	result, err := p.Parse(content)
	if err != nil {
		stats.errors++
		return nil
	}

	// Tree-sitter can return a partial tree without an error. Never let an
	// incomplete edit remove indexed symbols, edges or the prior file hash.
	if result.HasErrors() {
		stats.errors++
		result.Close()
		return nil
	}
	result.FilePath = relPath

	// Extract entities with AST nodes based on language
	entitiesWithNodes, err := extract.WithNodes(result, basePath)
	if err != nil {
		stats.errors++
		result.Close()
		return nil
	}

	return &fileScanResult{
		path:        path,
		relPath:     relPath,
		fileHash:    fileHash,
		parseResult: result,
		entities:    entitiesWithNodes,
		language:    p.Language(),
	}
}

func scanEntity(e *extract.Entity, id string, old *store.Entity, stats *scanStats) (string, *store.Entity) {
	status := "new"
	end := int(e.EndLine)
	row := &store.Entity{
		ID: id, Name: e.Name, EntityType: string(e.Kind), FilePath: e.File,
		LineStart: int(e.StartLine), LineEnd: &end, Signature: e.FormatSignature(),
		SigHash: e.SigHash, BodyHash: e.BodyHash, Receiver: e.Receiver, Visibility: string(e.Visibility),
		Language: detectLanguageFromPath(e.File), Status: "active",
		BodyText: e.RawBody, DocComment: e.DocComment, Skeleton: e.Skeleton,
	}
	if old == nil {
		stats.created++
	} else {
		row.CreatedAt = old.CreatedAt
		switch {
		case old.Status != "active":
			status = "updated:restored"
		case old.SigHash != row.SigHash || old.Receiver != row.Receiver:
			status = "updated:sig"
		case old.BodyHash != row.BodyHash || old.DocComment != row.DocComment || old.BodyText != row.BodyText || old.LineEnd == nil || *old.LineEnd != end:
			status = "updated:body"
		default:
			stats.unchanged++
			return "unchanged", nil
		}
		stats.updated++
	}
	return status, row
}

// detectLanguageFromPath detects the programming language from a file path.
func detectLanguageFromPath(path string) string {
	ext := filepath.Ext(path)
	switch ext {
	case ".go":
		return "go"
	case ".ts", ".tsx":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".java":
		return "java"
	case ".rs":
		return "rust"
	case ".py":
		return "python"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".cxx", ".hpp", ".hh", ".hxx":
		return "cpp"
	case ".cs":
		return "csharp"
	case ".php":
		return "php"
	case ".kt", ".kts":
		return "kotlin"
	case ".rb", ".rake":
		return "ruby"
	default:
		return "unknown"
	}
}

// writeEntityWithStatus writes an entity line in CGF format with status annotation
func writeEntityWithStatus(w *output.CGFWriter, e *extract.Entity, status string) {
	// Skip all output in quiet mode
	if quiet {
		return
	}

	entityType := mapEntityKindToCGFType(e.Kind)
	location := formatLocation(e)

	// Build the line: TYPE location Name [status]
	var line string
	if status == "unchanged" {
		// Don't print unchanged unless verbose
		if !verbose {
			return
		}
		line = fmt.Sprintf("%s %s %s [%s]", entityType, location, e.Name, status)
	} else {
		line = fmt.Sprintf("%s %s %s [%s]", entityType, location, e.Name, status)
	}

	fmt.Fprintln(os.Stdout, line)
}

// mapEntityKindToCGFType maps extract.EntityKind to CGF entity type
func mapEntityKindToCGFType(kind extract.EntityKind) output.CGFEntityType {
	switch kind {
	case extract.FunctionEntity, extract.MethodEntity:
		return output.CGFFunction
	case extract.TypeEntity:
		return output.CGFType
	case extract.ConstEntity, extract.VarEntity:
		return output.CGFConstant
	case extract.EnumEntity:
		return output.CGFEnum
	case extract.ImportEntity:
		return output.CGFImport
	default:
		return output.CGFExternal
	}
}

// formatLocation formats file:line[-end] location
func formatLocation(e *extract.Entity) string {
	if e.EndLine > e.StartLine {
		return fmt.Sprintf("%s:%d-%d", e.File, e.StartLine, e.EndLine)
	}
	return fmt.Sprintf("%s:%d", e.File, e.StartLine)
}

func shouldExcludeDir(path, base string, patterns []string) bool {
	return exclude.Dir(path, base, patterns)
}
func shouldExcludeFile(path, base string, patterns []string) bool {
	return exclude.File(path, base, patterns)
}

// isSourceFile checks if a file is a source file for the given language
func isSourceFile(path string, lang parser.Language) bool {
	ext := filepath.Ext(path)

	switch lang {
	case parser.Go:
		return ext == ".go"
	case parser.TypeScript:
		return ext == ".ts" || ext == ".tsx"
	case parser.JavaScript:
		return ext == ".js" || ext == ".jsx" || ext == ".mjs" || ext == ".cjs"
	case parser.Java:
		return ext == ".java"
	case parser.Rust:
		return ext == ".rs"
	case parser.Python:
		return ext == ".py" || ext == ".pyi"
	case parser.C:
		return ext == ".c" || ext == ".h"
	case parser.CSharp:
		return ext == ".cs"
	case parser.PHP:
		return ext == ".php"
	case parser.Kotlin:
		return ext == ".kt" || ext == ".kts"
	case parser.Ruby:
		return ext == ".rb" || ext == ".rake"
	case parser.Cpp:
		// Note: .h files are included here for pure C++ projects.
		// The detectLanguages function handles C/C++ disambiguation by removing C
		// from the language list when .h files exist with C++ sources but no .c files.
		return ext == ".cpp" || ext == ".cc" || ext == ".cxx" || ext == ".hpp" || ext == ".hh" || ext == ".hxx" || ext == ".h"
	default:
		return false
	}
}

// getRelativePath returns path relative to basePath.
// Always uses forward slashes for cross-platform consistency.
func getRelativePath(path, basePath string) string {
	rel, err := filepath.Rel(basePath, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}

// isFileChanged checks if a file has changed since last scan
func isFileChanged(storeDB *store.Store, path, hash string) bool {
	if storeDB == nil {
		return true // No store, assume changed
	}

	changed, err := storeDB.IsFileChanged(path, hash)
	if err != nil {
		return true // Error reading store, assume changed
	}

	return changed
}

// showScanOverview displays a project overview after scanning (--overview flag).
// This consolidates the quickstart functionality into scan.
func showScanOverview(s *store.Store, projectRoot string, cfg *config.Config) error {
	fmt.Println()
	fmt.Println("Computing importance metrics...")

	// Get all active entities for metrics computation
	entities, err := s.QueryEntities(store.EntityFilter{Status: "active"})
	if err != nil {
		return fmt.Errorf("query entities: %w", err)
	}

	if len(entities) == 0 {
		fmt.Println("No entities found.")
		return nil
	}

	// Check if metrics need computing
	needRecompute := false
	for _, e := range entities {
		if m, _ := s.GetMetrics(e.ID); m == nil {
			needRecompute = true
			break
		}
	}

	if needRecompute {
		// Build graph from store
		g, err := graph.BuildFromStore(s)
		if err != nil {
			return fmt.Errorf("build graph: %w", err)
		}

		adjacency := g.Edges

		// Compute PageRank
		prConfig := metrics.PageRankConfig{
			Damping:       cfg.Metrics.PageRankDamping,
			MaxIterations: cfg.Metrics.PageRankIterations,
			Tolerance:     0.0001,
		}
		pagerank := metrics.ComputePageRank(adjacency, prConfig)

		// Compute betweenness
		betweenness := metrics.ComputeBetweenness(adjacency)

		// Compute degrees
		inDegree, outDegree := metrics.ComputeInOutDegree(adjacency)

		// Save to store
		bulkMetrics := make([]*store.Metrics, 0, len(entities))
		for _, e := range entities {
			m := &store.Metrics{
				EntityID:    e.ID,
				PageRank:    pagerank[e.ID],
				Betweenness: betweenness[e.ID],
				InDegree:    inDegree[e.ID],
				OutDegree:   outDegree[e.ID],
				ComputedAt:  time.Now(),
			}
			bulkMetrics = append(bulkMetrics, m)
		}

		if err := s.SaveBulkMetrics(bulkMetrics); err != nil {
			return fmt.Errorf("save metrics: %w", err)
		}
	}

	// Print overview
	fmt.Println()
	fmt.Println("─────────────────────────────────────────")
	printScanOverviewSummary(s, projectRoot)

	return nil
}

// printScanOverviewSummary prints the project summary for --overview.
func printScanOverviewSummary(s *store.Store, projectRoot string) {
	// Get stats
	activeCount, _ := s.CountEntities(store.EntityFilter{Status: "active"})
	depCount, _ := s.CountDependencies()
	fileCount, _ := s.CountFileIndex()

	// Count by type
	funcCount, _ := s.CountEntities(store.EntityFilter{Status: "active", EntityType: "function"})
	methodCount, _ := s.CountEntities(store.EntityFilter{Status: "active", EntityType: "method"})
	typeCount, _ := s.CountEntities(store.EntityFilter{Status: "active", EntityType: "struct"})
	typeCount2, _ := s.CountEntities(store.EntityFilter{Status: "active", EntityType: "interface"})
	typeCount += typeCount2

	fmt.Printf("Project: %s\n", filepath.Base(projectRoot))
	fmt.Printf("Entities: %d (functions: %d, methods: %d, types: %d)\n",
		activeCount, funcCount, methodCount, typeCount)
	fmt.Printf("Dependencies: %d\n", depCount)
	fmt.Printf("Files indexed: %d\n", fileCount)
	fmt.Println()

	// Get top keystones by PageRank
	topMetrics, err := s.GetTopByPageRank(5)
	if err == nil && len(topMetrics) > 0 {
		fmt.Println("Top Keystones:")
		for i, m := range topMetrics {
			e, err := s.GetEntity(m.EntityID)
			if err != nil || e == nil {
				continue
			}
			loc := formatOverviewLocation(e.FilePath, e.LineStart)
			fmt.Printf("  %d. %s (%s) @ %s\n", i+1, e.Name, e.EntityType, loc)
		}
		fmt.Println()
	}

	fmt.Println("Next steps:")
	fmt.Println("  cx context --smart \"<your task>\" --budget 8000")
	fmt.Println("  cx impact <file-to-modify>")
	fmt.Println("  cx map                    # project skeleton")
}

// formatOverviewLocation formats a short location string for overview output.
func formatOverviewLocation(filePath string, line int) string {
	parts := strings.Split(filePath, "/")
	if len(parts) > 2 {
		filePath = strings.Join(parts[len(parts)-2:], "/")
	}
	return fmt.Sprintf("%s:%d", filePath, line)
}

// parseLanguageFlag parses the --lang flag value into a parser.Language.
func parseLanguageFlag(langStr string) (parser.Language, error) {
	switch strings.ToLower(langStr) {
	case "go":
		return parser.Go, nil
	case "typescript", "ts":
		return parser.TypeScript, nil
	case "javascript", "js":
		return parser.JavaScript, nil
	case "java":
		return parser.Java, nil
	case "rust", "rs":
		return parser.Rust, nil
	case "python", "py":
		return parser.Python, nil
	case "c":
		return parser.C, nil
	case "csharp", "cs":
		return parser.CSharp, nil
	case "php":
		return parser.PHP, nil
	case "kotlin", "kt":
		return parser.Kotlin, nil
	case "ruby", "rb":
		return parser.Ruby, nil
	case "cpp", "c++":
		return parser.Cpp, nil
	default:
		return "", fmt.Errorf("unsupported language: %s", langStr)
	}
}

// getGitCommit returns the current git HEAD commit hash (short form).
func getGitCommit(projectRoot string) string {
	cmd := exec.Command("git", "rev-parse", "--short", "HEAD")
	cmd.Dir = projectRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// getGitBranch returns the current git branch name.
func getGitBranch(projectRoot string) string {
	cmd := exec.Command("git", "branch", "--show-current")
	cmd.Dir = projectRoot
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// generateEmbeddings generates vector embeddings for entities that need them.
// Runs after scan completion to enable semantic search.
// Processes entities in batches for efficiency and logs progress.
func generateEmbeddings(storeDB *store.Store, w *output.CGFWriter) error {
	// Get entities needing embedding
	ids, err := storeDB.NeedsEmbedding(embeddings.ModelVersion)
	if err != nil {
		return fmt.Errorf("check missing embeddings: %w", err)
	}

	if len(ids) == 0 {
		if verbose {
			w.WriteComment("All entities have embeddings")
		}
		return nil
	}

	// Create embedder (downloads model on first use)
	if !quiet {
		w.WriteBlankLine()
		w.WriteComment(fmt.Sprintf("Generating embeddings for %d entities...", len(ids)))
	}

	embedder, err := embeddings.NewLocalEmbedder()
	if err != nil {
		return fmt.Errorf("create embedder: %w", err)
	}
	defer embedder.Close()

	// Process in batches
	ctx := context.Background()
	const batchSize = 32
	generated := 0
	startTime := time.Now()

	for i := 0; i < len(ids); i += batchSize {
		end := i + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		batchIDs := ids[i:end]

		// Get entities and prepare content
		var texts []string
		var entities []*store.Entity
		for _, id := range batchIDs {
			e, err := storeDB.GetEntity(id)
			if err != nil {
				return fmt.Errorf("load entity %s: %w", id, err)
			}
			entities = append(entities, e)
			texts = append(texts, embeddings.PrepareEntityContent(e))
		}

		// Generate embeddings
		vecs, err := embedder.EmbedBatch(ctx, texts)
		if err != nil {
			return fmt.Errorf("embed batch: %w", err)
		}
		if len(vecs) != len(entities) {
			return fmt.Errorf("received %d vectors for %d entities", len(vecs), len(entities))
		}

		// Save embeddings
		for j, e := range entities {
			contentHash := embeddings.ContentHash(e)
			if err := storeDB.SaveEmbedding(e.ID, vecs[j], embeddings.ModelVersion, contentHash); err != nil {
				return fmt.Errorf("save embedding for %s: %w", e.ID, err)
			}
			generated++
		}

		// Progress update (every 100 entities or at end)
		if !quiet && (generated%100 < batchSize || i+batchSize >= len(ids)) {
			elapsed := time.Since(startTime)
			rate := float64(generated) / elapsed.Seconds()
			w.WriteComment(fmt.Sprintf("Progress: %d/%d (%.1f/sec)", generated, len(ids), rate))
		}
	}

	// Final summary
	if !quiet {
		elapsed := time.Since(startTime)
		w.WriteComment(fmt.Sprintf("Embeddings: %d generated (%.1fs)", generated, elapsed.Seconds()))
	}
	return nil
}

// detectLanguages walks the directory and returns detected languages based on file extensions.
// Returns languages sorted by file count (most common first).
// Handles the C/C++ ambiguity for .h files: if C++ source files exist but no .c files,
// .h files are treated as C++ headers and C is not added to the language list.
func detectLanguages(scanPath string, excludes []string) []parser.Language {
	// Count files by language and track specific extensions for C/C++ disambiguation
	langCounts := make(map[parser.Language]int)
	hasDotC := false   // Has .c files (definitively C)
	hasDotH := false   // Has .h files (ambiguous)
	hasCppSrc := false // Has .cpp/.cc/.cxx files (definitively C++)

	filepath.Walk(scanPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}

		// Skip directories
		if info.IsDir() {
			if path != scanPath && shouldExcludeDir(path, scanPath, excludes) {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip excluded files
		if shouldExcludeFile(path, scanPath, excludes) {
			return nil
		}

		// Detect language from extension
		ext := filepath.Ext(path)

		// Track specific extensions for C/C++ disambiguation
		switch ext {
		case ".c":
			hasDotC = true
		case ".h":
			hasDotH = true
		case ".cpp", ".cc", ".cxx":
			hasCppSrc = true
		}

		lang := parser.LanguageFromExtension(ext)
		if lang != "" {
			langCounts[lang]++
		}

		return nil
	})

	// Handle C/C++ .h file ambiguity:
	// If we have .h files and C++ source files, but NO .c files,
	// the .h files should be parsed as C++ (not C).
	// Remove C from the language list in this case.
	if hasDotH && hasCppSrc && !hasDotC {
		delete(langCounts, parser.C)
	}

	// Convert to slice and sort by count (descending)
	type langCount struct {
		lang  parser.Language
		count int
	}
	var counts []langCount
	for lang, count := range langCounts {
		counts = append(counts, langCount{lang, count})
	}

	// Sort by count descending
	for i := 0; i < len(counts); i++ {
		for j := i + 1; j < len(counts); j++ {
			if counts[j].count > counts[i].count {
				counts[i], counts[j] = counts[j], counts[i]
			}
		}
	}

	// Extract just the languages
	var languages []parser.Language
	for _, lc := range counts {
		languages = append(languages, lc.lang)
	}

	return languages
}

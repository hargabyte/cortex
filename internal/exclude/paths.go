package exclude

import (
	"os"
	"path/filepath"
	"strings"
)

// Dir checks if a directory should be excluded from scanning
func Dir(path, basePath string, patterns []string) bool {
	relPath, _ := filepath.Rel(basePath, path)
	relPath = filepath.ToSlash(relPath)

	// Always exclude hidden directories
	base := filepath.Base(path)
	if strings.HasPrefix(base, ".") && base != "." {
		return true
	}

	// A nested repository has its own index, including linked worktrees.
	if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
		return true
	}
	// Check against exclude patterns
	for _, pattern := range patterns {
		// Remove trailing /**
		dirPattern := strings.TrimSuffix(pattern, "/**")
		dirPattern = strings.TrimSuffix(dirPattern, "/*")

		// Simple directory name match
		if base == dirPattern || relPath == dirPattern {
			return true
		}

		// Check if pattern matches relative path
		matched, _ := filepath.Match(dirPattern, relPath)
		if matched {
			return true
		}

		matched, _ = filepath.Match(dirPattern, base)
		if matched {
			return true
		}
	}

	return false
}

// File checks if a file should be excluded from scanning
func File(path, basePath string, patterns []string) bool {
	relPath, _ := filepath.Rel(basePath, path)
	relPath = filepath.ToSlash(relPath)
	base := filepath.Base(path)

	// Always exclude hidden files
	if strings.HasPrefix(base, ".") {
		return true
	}

	// Check against exclude patterns
	for _, pattern := range patterns {
		// Handle ** patterns by checking both full path and filename
		if strings.Contains(pattern, "**") {
			// Convert ** pattern to simpler matching
			simplePattern := strings.Replace(pattern, "**/", "", -1)
			simplePattern = strings.Replace(simplePattern, "**", "", -1)

			// Match against filename
			matched, _ := filepath.Match(simplePattern, base)
			if matched {
				return true
			}
		}

		// Direct pattern match against relative path
		matched, _ := filepath.Match(pattern, relPath)
		if matched {
			return true
		}

		// Match against filename only
		matched, _ = filepath.Match(pattern, base)
		if matched {
			return true
		}
	}

	return false
}

// Package store provides Dolt-backed persistence for cortex state and metadata.
// The store is located at .cx/cortex/ (a Dolt repository) and provides efficient
// storage with version control capabilities including history, diff, and time-travel.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v4"
	embedded "github.com/dolthub/driver/v2"
)

// Store manages the .cx/cortex/ Dolt database for storing application state
// and metadata with version control capabilities.
type Store struct {
	db     *sql.DB
	dbPath string // Path to the Dolt repo directory (.cx/cortex/)
}

// HasIndex checks the embedded database without creating a store or taking a lock.
func HasIndex(cxDir string) (bool, error) {
	info, err := os.Stat(filepath.Join(cxDir, "cortex", "cortex", ".dolt"))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.IsDir(), nil
}

// Open opens or creates the store database at the specified .cx directory.
// It auto-creates the directory if it doesn't exist and initializes the schema
// if the database is new. The Dolt database is stored in .cx/cortex/.
func Open(cxDir string) (*Store, error) { return openStore(cxDir, true) }

// OpenExisting avoids CREATE statements in read-only discovery paths.
// Schema installation and upgrades remain the responsibility of scans.
func OpenExisting(cxDir string) (*Store, error) { return openStore(cxDir, false) }

func openStore(cxDir string, initialize bool) (*Store, error) {
	dbPath := filepath.Join(cxDir, "cortex")
	if initialize {
		if err := os.MkdirAll(dbPath, 0755); err != nil {
			return nil, fmt.Errorf("create dolt directory: %w", err)
		}
	}
	exists, err := HasIndex(cxDir)
	if err != nil {
		return nil, err
	}
	database := "cortex"
	if !exists && !initialize {
		return nil, fmt.Errorf("missing index: run cx scan")
	}
	if !exists {
		initDB, err := connect(dbPath, "")
		if err != nil {
			return nil, err
		}
		_, err = initDB.Exec("CREATE DATABASE IF NOT EXISTS cortex")
		closeErr := initDB.Close()
		if err != nil {
			return nil, fmt.Errorf("create database: %w", err)
		}
		if closeErr != nil {
			return nil, closeErr
		}
	} else if data, err := os.ReadFile(filepath.Join(dbPath, ".cx-branch")); err == nil {
		branch := strings.TrimSpace(string(data))
		if !IsValidRef(branch) {
			return nil, fmt.Errorf("invalid branch selection in %s", filepath.Join(dbPath, ".cx-branch"))
		}
		database += "/" + branch
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	db, err := connect(dbPath, database)
	if err != nil {
		return nil, err
	}

	store := &Store{db: db, dbPath: dbPath}

	if !initialize {
		return store, nil
	}
	// Initialize schema
	if err := store.initSchema(); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}

	return store, nil
}

// Open one shared engine per store. sql.DB.Close also closes its connector.
// Retry only driver-classified transient open errors, never SQL mutations.
func connect(path, database string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	connector, err := embedded.NewConnector(embedded.Config{
		Directory: abs, Database: database, CommitName: "Cortex", CommitEmail: "cx@local",
		BackOff: backoff.WithMaxRetries(backoff.NewConstantBackOff(100*time.Millisecond), 15),
	})
	if err != nil {
		return nil, fmt.Errorf("configure Dolt: %w", err)
	}
	db := sql.OpenDB(connector)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("open Dolt at %s: %w", path, err)
	}
	return db, nil
}

// SelectBranch sets the revision-qualified database for future Cortex commands.
// A SQL dolt_checkout alone lasts only until the connection returns to the pool.
func (s *Store) SelectBranch(name string) error {
	if !IsValidRef(name) {
		return fmt.Errorf("invalid branch name %q", name)
	}
	var branch string
	if err := s.db.QueryRow("SELECT name FROM dolt_branches WHERE name = ?", name).Scan(&branch); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("branch %q not found", name)
		}
		return err
	}
	tmp, err := os.CreateTemp(s.dbPath, ".branch-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(branch + "\n")
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), filepath.Join(s.dbPath, ".cx-branch"))
}

// OpenDefault opens the store in the default .cx directory in the current working directory.
func OpenDefault() (*Store, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("get working directory: %w", err)
	}

	cxDir := filepath.Join(cwd, ".cx")
	return Open(cxDir)
}

// Close closes the database connection.
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

// DB returns the underlying database connection for advanced operations.
func (s *Store) DB() *sql.DB {
	return s.db
}

// Path returns the database file path.
func (s *Store) Path() string {
	return s.dbPath
}

// DoltCommit creates a Dolt commit with the given message.
// Returns the commit hash on success.
func (s *Store) DoltCommit(message string) (string, error) {
	// Stage all changes and commit
	_, err := s.db.Exec("CALL dolt_commit('-Am', ?)", message)
	if err != nil {
		return "", fmt.Errorf("dolt commit: %w", err)
	}

	// Get the commit hash
	var commitHash string
	err = s.db.QueryRow("SELECT COMMIT_HASH FROM dolt_log LIMIT 1").Scan(&commitHash)
	if err != nil {
		// Commit succeeded but couldn't get hash - not fatal
		return "", nil
	}

	return commitHash, nil
}

// DoltTag creates a Dolt tag at HEAD with the given name and optional message.
// Tags can be used as refs for time-travel queries (--at, --since, --from).
func (s *Store) DoltTag(name string, message string) error {
	if message != "" {
		_, err := s.db.Exec("CALL dolt_tag('-m', ?, ?)", message, name)
		if err != nil {
			return fmt.Errorf("dolt tag: %w", err)
		}
	} else {
		_, err := s.db.Exec("CALL dolt_tag(?)", name)
		if err != nil {
			return fmt.Errorf("dolt tag: %w", err)
		}
	}
	return nil
}

// DoltListTags returns all tags in the repository.
func (s *Store) DoltListTags() ([]string, error) {
	rows, err := s.db.Query("SELECT tag_name FROM dolt_tags ORDER BY tag_name")
	if err != nil {
		return nil, fmt.Errorf("list tags: %w", err)
	}
	defer rows.Close()

	var tags []string
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, fmt.Errorf("scan tag: %w", err)
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}

// ScanMetadata represents metadata about a scan operation.
type ScanMetadata struct {
	ID                int
	ScanTime          time.Time
	GitCommit         string
	GitBranch         string
	FilesScanned      int
	EntitiesFound     int
	DependenciesFound int
	DurationMs        int
}

// SaveScanMetadata records scan metadata in the scan_metadata table.
func (s *Store) SaveScanMetadata(meta *ScanMetadata) error {
	_, err := s.db.Exec(`
		INSERT INTO scan_metadata
			(git_commit, git_branch, files_scanned, entities_found, dependencies_found, scan_duration_ms)
		VALUES (?, ?, ?, ?, ?, ?)`,
		meta.GitCommit, meta.GitBranch, meta.FilesScanned, meta.EntitiesFound,
		meta.DependenciesFound, meta.DurationMs)
	return err
}

// GetLatestScanMetadata returns the most recent scan metadata, or nil if no scans exist.
func (s *Store) GetLatestScanMetadata() (*ScanMetadata, error) {
	row := s.db.QueryRow(`
		SELECT id, scan_time, git_commit, git_branch, files_scanned, entities_found, dependencies_found, scan_duration_ms
		FROM scan_metadata
		ORDER BY id DESC
		LIMIT 1`)

	meta := &ScanMetadata{}
	var scanTimeStr string
	err := row.Scan(&meta.ID, &scanTimeStr, &meta.GitCommit, &meta.GitBranch,
		&meta.FilesScanned, &meta.EntitiesFound, &meta.DependenciesFound, &meta.DurationMs)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query scan metadata: %w", err)
	}

	// Parse scan time
	meta.ScanTime, err = time.Parse("2006-01-02 15:04:05", scanTimeStr)
	if err != nil {
		// Try RFC3339 format as fallback
		meta.ScanTime, _ = time.Parse(time.RFC3339, scanTimeStr)
	}

	return meta, nil
}

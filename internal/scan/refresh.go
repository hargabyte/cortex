package scan

import (
	"fmt"
	"path/filepath"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/store"
)

// Refresh keeps a borrowed MCP connection open, or owns a short-lived
// connection for CLI callers. Never start a subprocess against our own lock.
func Refresh(db *store.Store, root, since string, opts Options) (Summary, error) {
	var out Summary
	opts.Incremental = true
	if db == nil {
		dir := filepath.Join(root, config.ConfigDirName)
		exists, err := store.HasIndex(dir)
		if err != nil {
			return out, err
		}
		if !exists {
			if since != "" {
				return out, fmt.Errorf("cannot compare %q without a previous scan", since)
			}
			return Run(root, opts)
		}
		open := store.Open
		if opts.DryRun {
			open = store.OpenExisting
		}
		db, err = open(dir)
		if err != nil {
			return out, err
		}
		defer db.Close()
	}
	var err error
	if since != "" {
		since, err = Revision(db, since)
		if err != nil {
			return out, err
		}
	}
	if err = opts.run(root, db, &out); err != nil {
		return out, err
	}
	if since != "" {
		to := out.Revision
		if opts.DryRun {
			to = out.Before
		}
		out.History, err = Compare(db, since, to)
	}
	return out, err
}

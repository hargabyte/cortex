package cmd

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
)

// Only dispatch explicit, read-only requests. Never interpret user text as
// shell arguments, execute tests, refresh the graph or persist a memory here.
func routeTask(cmd *cobra.Command, task string) error {
	clean := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(task), "?.!"))
	lower := strings.ToLower(clean)
	switch lower {
	case "continue my previous task", "resume my last task", "resume previous task", "continue where i left off":
		return resumeTask(cmd, false)
	case "which tests should i run", "what tests should i run", "suggest tests for my changes":
		testDiff = true
		return runTest(testCmd, nil)
	case "what changed since yesterday", "what has changed since yesterday":
		return sinceYesterday(cmd)
	}
	for _, prefix := range []string{"who calls ", "what calls ", "show callers of ", "what breaks if i change ", "what depends on ", "what tests cover ", "which tests cover "} {
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		target := strings.Trim(strings.TrimSuffix(strings.TrimSpace(clean[len(prefix):]), "()"), "\x60\"'")
		if target == "" {
			break
		}
		switch prefix {
		case "who calls ", "what calls ", "show callers of ":
			traceCallers = true
			return runTrace(traceCmd, []string{target})
		case "what breaks if i change ", "what depends on ":
			return runSafe(safeCmd, []string{target})
		default:
			return runBrief(cmd, "", target)
		}
	}
	return runBrief(cmd, task, "")
}

func sinceYesterday(cmd *cobra.Command) error {
	dir, err := config.FindConfigDir(".")
	if err != nil {
		return err
	}
	db, err := store.OpenExisting(dir)
	if err != nil {
		return err
	}
	now := time.Now().AddDate(0, 0, -1)
	cutoff := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var ref string
	err = db.DB().QueryRow("SELECT commit_hash FROM dolt_log WHERE date < ? AND message LIKE 'cx scan:%' ORDER BY date DESC LIMIT 1", cutoff.UTC()).Scan(&ref)
	db.Close()
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("no scan before yesterday in this branch. Use cx changes or cx --since <tag>")
	}
	if err != nil {
		return err
	}
	return queryBrief(cmd, "", "", ref)
}

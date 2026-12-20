package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/anthropics/cx/internal/config"
	cxcontext "github.com/anthropics/cx/internal/context"
	"github.com/anthropics/cx/internal/graph"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
)

func runBrief(cmd *cobra.Command, task, target string) error {
	return queryBrief(cmd, task, target, cxSince)
}
func queryBrief(cmd *cobra.Command, task, target, since string, files ...string) error {
	if outputFormat != "json" && outputFormat != "jsonl" && outputFormat != "yaml" {
		return fmt.Errorf("choose yaml or json for compact results")
	}
	req := cxcontext.Request{Task: task, Target: target, Budget: contextMaxTokens, Depth: contextDepth, MaxBytes: cxMaxBytes, Offset: cxOffset, Since: since, PreviousFiles: files}
	dir, err := config.FindConfigDir(".")
	if err != nil {
		return fmt.Errorf("run cx scan first: %w", err)
	}
	exists, err := store.HasIndex(dir)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("run cx scan first")
	}
	db, err := store.OpenExisting(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	var g *graph.Graph
	if task != "" || target != "" {
		g, err = graph.BuildFromStore(db)
		if err != nil {
			return err
		}
	}
	b, err := cxcontext.BuildBrief(db, g, req)
	if err != nil {
		return err
	}
	if forAgents {
		b.Root = filepath.Dir(dir)
	}
	data, err := b.Encode(req, outputFormat)
	if err != nil {
		return err
	}
	if save, _ := cmd.Flags().GetBool("remember"); save {
		if err := rememberTask(filepath.Dir(dir), savedTask{Task: task, Target: target, Revision: b.Revision, Files: b.FocusFiles()}); err != nil {
			return err
		}
	}
	if quiet {
		return err
	}
	_, err = cmd.OutOrStdout().Write(data)
	return err
}

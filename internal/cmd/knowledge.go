package cmd

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/anthropics/cx/internal/config"
	cxcontext "github.com/anthropics/cx/internal/context"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
)

func init() {
	var files []string
	var list bool
	var forget string
	cmd := &cobra.Command{
		Use:     "remember [note]",
		Short:   "Save a local project note. Include --for to track source changes",
		Example: "  cx remember \"Sessions rotate tokens\" --for auth.go\n  cx remember --list\n  cx remember --forget <id>",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := config.FindConfigDir(".")
			if err != nil {
				return err
			}
			root := filepath.Dir(dir)
			if list || forget != "" {
				if len(args) > 0 || len(files) > 0 || list && forget != "" {
					return fmt.Errorf("choose one of save, --list or --forget")
				}
				if forget != "" {
					return cxcontext.ForgetNote(root, forget)
				}
			}
			db, err := store.OpenExisting(dir)
			if err != nil {
				return err
			}
			defer db.Close()
			if list {
				notes, err := cxcontext.Notes(db, root, "", nil, nil, true)
				if err != nil {
					return err
				}
				return writeReport(cmd, map[string]any{"user_notes": notes}, outputFormat)
			}
			text := strings.Join(args, " ")
			if len(files) == 0 && len(text) > 0 && len(text) <= 512 {
				// Require an exact symbol when inferring a file. A weak guess could
				// silently attach an assertion to unrelated code.
				for _, name := range strings.Fields(text) {
					if len(files) >= 5 {
						break
					}
					if len(name) < 3 || strings.ToLower(name) == name {
						continue
					}
					matches, err := cxcontext.ResolveForTarget(db, strings.Trim(name, ".,:()"))
					if err == nil && len(matches) == 1 && matches[0].Name == strings.Trim(name, ".,:()") {
						files = append(files, matches[0].FilePath)
					}
				}
			}
			note, err := cxcontext.SaveNote(db, root, text, files)
			if err != nil {
				return err
			}
			return writeReport(cmd, note, outputFormat)
		},
	}
	cmd.Flags().StringArrayVar(&files, "for", nil, "Project-relative evidence file (repeat up to five times)")
	cmd.Flags().BoolVar(&list, "list", false, "Review saved notes and evidence status")
	cmd.Flags().StringVar(&forget, "forget", "", "Remove one local note by ID")
	rootCmd.AddCommand(cmd)
}

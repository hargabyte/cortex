package cmd

import (
	"fmt"
	"path/filepath"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/diff"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
)

func init() {
	var opt diff.PageOptions
	var detailed bool
	changes := &cobra.Command{
		Use:     "changes [path]",
		Short:   "Compare files with the last scan, including untracked edits",
		Args:    cobra.MaximumNArgs(1),
		Example: "  cx changes\n  cx changes --format json --max-bytes 2000\n  cx changes --offset 10",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := config.FindConfigDir(".")
			if err != nil {
				return fmt.Errorf("run cx scan first: %w", err)
			}
			root := filepath.Dir(dir)
			db, err := store.OpenExisting(dir)
			if err != nil {
				return err
			}
			defer db.Close()
			var filter string
			if len(args) > 0 {
				filter = args[0]
			}
			changes, n, err := diff.CompareScan(root, db, filter, nil, detailed)
			if err != nil {
				return err
			}
			data, err := diff.EncodeChanges(changes, n, opt, outputFormat)
			if err != nil || quiet {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	changes.Flags().IntVar(&opt.MaxBytes, "max-bytes", 0, "Response byte limit (default 4096)")
	changes.Flags().IntVar(&opt.Offset, "offset", 0, "Continue at next_offset")
	changes.Flags().BoolVar(&opt.Full, "full", false, "Return every change without a byte cap")
	changes.Flags().BoolVar(&detailed, "detailed", false, "Include content hashes")
	rootCmd.AddCommand(changes)
}

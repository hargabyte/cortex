package cmd

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/anthropics/cx/internal/config"
	"github.com/anthropics/cx/internal/store"
	"github.com/spf13/cobra"
)

// Only an explicit --remember persists task text. Keep it outside the
// checkout so it can't accidentally enter a commit or be supplied by a clone.
type savedTask struct {
	Files    []string `json:"files,omitempty"`
	Task     string   `json:"task,omitempty"`
	Target   string   `json:"target,omitempty"`
	Revision string   `json:"revision"`
}

// bookmarkPath locates the saved query between sessions in the user cache.
func bookmarkPath(root string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "cortex", "tasks", fmt.Sprintf("%x.json", sha256.Sum256([]byte(root)))), nil
}
func rememberTask(root string, task savedTask) error {
	file, err := bookmarkPath(root)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(task)
	if err != nil {
		return err
	}
	if len(data) > 16384 {
		return fmt.Errorf("task too long to remember")
	}
	return writeGuide(file, data, 0600)
}
func resumeTask(cmd *cobra.Command, forget bool) error {
	root, err := config.IndexRoot(".")
	if err != nil {
		return err
	}
	file, err := bookmarkPath(root)
	if err != nil {
		return err
	}
	if forget {
		if err = os.Remove(file); os.IsNotExist(err) {
			return nil
		}
		return err
	}
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return fmt.Errorf("no saved task in this project, use cx \"<task>\" --remember")
	}
	if err != nil {
		return err
	}
	var task savedTask
	if len(data) > 16384 || json.Unmarshal(data, &task) != nil || (task.Task == "") == (task.Target == "") || len(task.Revision) != store.DoltHashLength || !store.IsValidRef(task.Revision) {
		return fmt.Errorf("invalid saved task, use cx --forget")
	}
	return queryBrief(cmd, task.Task, task.Target, task.Revision, task.Files...)
}

func handleContinuity(cmd *cobra.Command, args []string) (bool, error) {
	resume, _ := cmd.Flags().GetBool("resume")
	forget, _ := cmd.Flags().GetBool("forget")
	remember, _ := cmd.Flags().GetBool("remember")
	if !resume && !forget && !remember {
		return false, nil
	}
	if cxUI || contextFull || cxSince != "" || contextDiff || contextStaged || cxMap || cxTrace != "" || cxBlame != "" {
		return true, fmt.Errorf("choose one compact task or resume operation")
	}
	if resume || forget {
		if resume && forget || remember || len(args) > 0 || contextSmart != "" || contextFor != "" {
			return true, fmt.Errorf("use --resume or --forget alone")
		}
		return true, resumeTask(cmd, forget)
	}
	task := strings.Join(args, " ")
	if contextSmart != "" {
		if len(args) > 0 {
			return true, fmt.Errorf("choose one task")
		}
		task = contextSmart
	}
	if (task == "") == (contextFor == "") {
		return true, fmt.Errorf("use --remember with a task or --for <file>")
	}
	return true, runBrief(cmd, task, contextFor)
}

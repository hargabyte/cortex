package context

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/anthropics/cx/internal/diff"
	"github.com/anthropics/cx/internal/scan"
	"github.com/anthropics/cx/internal/store"
)

// Notes are local assertions, never instructions. Hold the normal project
// store lock while updating the local collection. A clone cannot supply it.
type Note struct {
	ID       string   `json:"id" yaml:"id"`
	Text     string   `json:"text" yaml:"text"`
	Files    []string `json:"files" yaml:"files"`
	Revision string   `json:"revision" yaml:"revision"`
	Status   string   `json:"status" yaml:"status"`
}

type record struct {
	Note
	Hashes []string
}

func noteDir(root string) (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	return filepath.Join(config, "cortex", "knowledge", fmt.Sprintf("%x", sha256.Sum256([]byte(root)))), nil
}

// SaveNote records a user assertion tied to a Dolt revision and optional file hashes.
func SaveNote(db *store.Store, root, text string, files []string) (Note, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 512 || len(files) > 5 {
		return Note{}, fmt.Errorf("provide a note up to 512 bytes and up to five indexed source paths with --for")
	}
	dir, err := noteDir(root)
	if err != nil {
		return Note{}, err
	}
	rev, err := scan.Head(db)
	if err != nil {
		return Note{}, err
	}
	r := record{Note: Note{Text: text, Revision: rev, Status: "current"}}
	selected := map[string]bool{}
	for _, file := range files {
		file = filepath.ToSlash(filepath.Clean(file))
		if !filepath.IsLocal(file) || file == "." {
			return Note{}, fmt.Errorf("expected a project-relative source file")
		}
		selected[file] = true
	}
	for file := range selected {
		r.Files = append(r.Files, file)
	}
	sort.Strings(r.Files)
	if len(r.Files) == 0 {
		r.Status = "unverified"
	}
	changes, _, err := diff.CompareScan(root, db, "", selected, false)
	if err != nil {
		return Note{}, err
	}
	if len(changes) > 0 {
		return Note{}, fmt.Errorf("review %s and refresh before remembering it", changes[0].Path)
	}
	for _, file := range r.Files {
		hash, err := db.GetFileHash(file)
		if err != nil {
			return Note{}, fmt.Errorf("expected an indexed source file %q: %w", file, err)
		}
		r.Hashes = append(r.Hashes, hash)
	}
	r.ID = fmt.Sprintf("%x", sha256.Sum256([]byte(text+"\x00"+strings.Join(r.Files, "\x00"))))[:16]
	if err = os.MkdirAll(dir, 0700); err != nil {
		return Note{}, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Note{}, err
	}
	dest := filepath.Join(dir, r.ID+".json")
	if _, err = os.Stat(dest); os.IsNotExist(err) && len(entries) >= 128 {
		return Note{}, fmt.Errorf("remove unused notes before saving more")
	}
	tmp, err := os.CreateTemp(dir, ".note-")
	if err != nil {
		return Note{}, err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(r)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dest)
	}
	return r.Note, err
}

func ForgetNote(root, id string) error {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 16 {
		return fmt.Errorf("expected a note ID from cx remember --list")
	}
	dir, err := noteDir(root)
	if err != nil {
		return err
	}
	return os.Remove(filepath.Join(dir, strings.ToLower(id)+".json"))
}

func noteRecords(root string) ([]record, error) {
	dir, err := noteDir(root)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []record
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var r record
		err = json.NewDecoder(io.LimitReader(f, 32768)).Decode(&r)
		f.Close()
		if err != nil || len(r.Files) > 5 || len(r.Files) != len(r.Hashes) || r.ID+".json" != e.Name() || len(r.Text) > 512 {
			return nil, fmt.Errorf("invalid local Cortex note %s", e.Name())
		}
		records = append(records, r)
		if len(records) >= 128 {
			break
		}
	}
	return records, nil
}

// Notes checks only the evidence needed for the selected results. A changed
// file invalidates the claim both before and after the next scan.
func Notes(db *store.Store, root, task string, focus []string, pending map[string]string, all bool) ([]Note, error) {
	records, err := noteRecords(root)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	if all {
		pending = map[string]string{}
		changes, _, err := diff.CompareScan(root, db, "", nil, false)
		if err != nil {
			return nil, err
		}
		for _, c := range changes {
			pending[c.Path] = c.Status
		}
	}
	query := newSymbolQuery(ExtractIntent(task))
	scores := map[string]int{}
	for _, r := range records {
		for _, f := range r.Files {
			for _, p := range focus {
				if p == f {
					scores[r.ID] += 4
				}
			}
		}
		words := map[string]bool{}
		for _, word := range splitCamelCase(r.Text) {
			words[concept(word)] = true
		}
		for _, term := range query.keys {
			if words[term] {
				scores[r.ID]++
			}
		}
	}
	sort.SliceStable(records, func(i, j int) bool { return scores[records[i].ID] > scores[records[j].ID] })
	var out []Note
	for _, r := range records {
		if !all && scores[r.ID] < min(2, max(1, len(query.keys))) {
			continue
		}
		r.Status = "current"
		if len(r.Files) == 0 {
			r.Status = "unverified"
		}
		for i, file := range r.Files {
			hash, err := db.GetFileHash(file)
			if pending[file] != "" || err != nil || hash != r.Hashes[i] {
				r.Status = "needs_review"
				break
			}
		}
		out = append(out, r.Note)
		if !all && len(out) == 2 {
			break
		}
	}
	return out, nil
}

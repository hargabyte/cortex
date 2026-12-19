package scan

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/parser"
	"github.com/anthropics/cx/internal/store"
)

type Change struct {
	Kind      string   `json:"kind" yaml:"kind"`
	Name      string   `json:"name" yaml:"name"`
	Location  string   `json:"location" yaml:"location"`
	Previous  string   `json:"previous,omitempty" yaml:"previous,omitempty"`
	Signature string   `json:"signature,omitempty" yaml:"signature,omitempty"`
	Callers   []string `json:"callers,omitempty" yaml:"callers,omitempty"`
	Tests     []string `json:"tests,omitempty" yaml:"tests,omitempty"`
	File      string   `json:"-" yaml:"-"`
	OldID     string   `json:"-" yaml:"-"`
	NewID     string   `json:"-" yaml:"-"`
}

type History struct {
	Since    string   `json:"since" yaml:"since"`
	Revision string   `json:"revision" yaml:"revision"`
	Changes  []Change `json:"changes" yaml:"changes"`
}

type identity struct{ file, kind, receiver, name string }
type snapshot struct {
	symbols map[identity][]*store.Entity
	byID    map[string]*store.Entity
}

// Resolve a name once. In particular HEAD must continue to refer to the
// pre-refresh commit even after the new scan is committed.
func Revision(db *store.Store, ref string) (string, error) {
	if !store.IsValidRef(ref) {
		return "", fmt.Errorf("invalid Dolt revision %q", ref)
	}
	var hash string
	lookup := func(name string) error {
		return db.DB().QueryRow("SELECT HASHOF(?)", name).Scan(&hash)
	}
	if err := lookup(ref); err != nil {
		full, resErr := db.ResolveRef(ref)
		if resErr != nil || full == ref || lookup(full) != nil {
			return "", fmt.Errorf("unknown Dolt revision %q: %w", ref, err)
		}
	}
	if !store.IsValidRef(hash) || len(hash) != store.DoltHashLength {
		return "", fmt.Errorf("unknown Dolt revision %q", ref)
	}
	return hash, nil
}

func loadSnapshot(db *store.Store, ref string) (*snapshot, error) {
	if !store.IsValidRef(ref) {
		return nil, fmt.Errorf("invalid revision %q", ref)
	}
	rows, err := db.DB().Query("SELECT id,file_path,entity_type,COALESCE(receiver,''),name,line_start,COALESCE(signature,''),COALESCE(sig_hash,''),COALESCE(body_hash,'') FROM entities AS OF '" + ref + "' WHERE status='active'")
	if err != nil {
		return nil, fmt.Errorf("read scan %s: %w", ref, err)
	}
	defer rows.Close()
	s := &snapshot{make(map[identity][]*store.Entity), make(map[string]*store.Entity)}
	for rows.Next() {
		e := new(store.Entity)
		if err := rows.Scan(&e.ID, &e.FilePath, &e.EntityType, &e.Receiver, &e.Name, &e.LineStart, &e.Signature, &e.SigHash, &e.BodyHash); err != nil {
			return nil, err
		}
		key := identity{e.FilePath, e.EntityType, e.Receiver, e.Name}
		s.symbols[key] = append(s.symbols[key], e)
		s.byID[e.ID] = e
	}
	return s, rows.Err()
}

func location(e *store.Entity) string { return fmt.Sprintf("%s:%d", e.FilePath, e.LineStart) }

func Compare(db *store.Store, from, to string) (*History, error) {
	before, err := Revision(db, from)
	if err != nil {
		return nil, err
	}
	after, err := Revision(db, to)
	if err != nil {
		return nil, err
	}
	out := &History{before, after, []Change{}}
	if before == after {
		return out, nil
	}
	old, err := loadSnapshot(db, before)
	if err != nil {
		return nil, err
	}
	now, err := loadSnapshot(db, after)
	if err != nil {
		return nil, err
	}
	for key := range now.symbols {
		if _, ok := old.symbols[key]; !ok {
			old.symbols[key] = nil
		}
	}
	for k, a := range old.symbols {
		b := now.symbols[k]
		c := Change{Name: k.name, File: k.file}
		if len(a) > 0 {
			c.OldID = a[0].ID
			c.Location = location(a[0])
		}
		if len(b) > 0 {
			c.NewID = b[0].ID
			c.Location = location(b[0])
		}
		switch {
		case len(a) > 1 || len(b) > 1:
			// With overloads, an ID tied to a line can be reused. Never
			// assign a caller or a signature to a guessed match.
			same := len(a) == len(b)
			for _, e := range a {
				n := now.byID[e.ID]
				if n == nil || n.SigHash != e.SigHash || n.BodyHash != e.BodyHash || n.Receiver != e.Receiver {
					same = false
					break
				}
			}
			if same {
				continue
			}
			c.Kind = "ambiguous"
			c.OldID, c.NewID = "", ""
			c.Location = k.file
		case len(a) == 0:
			c.Kind = "added"
		case len(b) == 0:
			c.Kind = "removed"
			c.Previous = a[0].Signature
		case a[0].SigHash != b[0].SigHash || a[0].Signature != b[0].Signature:
			c.Kind = "signature"
			c.Previous = a[0].Signature
			c.Signature = b[0].Signature
		case a[0].BodyHash != b[0].BodyHash:
			c.Kind = "body"
		default:
			continue
		}
		out.Changes = append(out.Changes, c)
	}
	if len(out.Changes) > 0 {
		if err := out.impact(db, now, after, false); err != nil {
			return nil, err
		}
		if err := out.impact(db, old, before, true); err != nil {
			return nil, err
		}
	}
	sort.Slice(out.Changes, func(i, j int) bool {
		a, b := out.Changes[i], out.Changes[j]
		if a.Location != b.Location {
			return a.Location < b.Location
		}
		return a.Name < b.Name
	})
	return out, nil
}

func (h *History) impact(db *store.Store, s *snapshot, ref string, prior bool) error {
	wanted := make(map[string]*Change)
	for i := range h.Changes {
		c := &h.Changes[i]
		id := c.NewID
		if prior {
			id = c.OldID
			if c.NewID != "" {
				continue
			}
		}
		if id != "" {
			wanted[id] = c
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	deps, err := db.GetDependenciesAt(store.DependencyFilter{}, ref)
	if err != nil {
		return err
	}
	for _, d := range deps {
		c, e := wanted[d.ToID], s.byID[d.FromID]
		if c == nil || e == nil {
			continue
		}
		dest := &c.Callers
		path := strings.ToLower(e.FilePath)
		if strings.HasPrefix(e.Name, "Test") || extract.IsTestFile(path, string(parser.LanguageFromExtension(filepath.Ext(path)))) || strings.HasPrefix(e.Name, "test_") {
			dest = &c.Tests
		}
		*dest = append(*dest, e.Name+" "+location(e))
	}
	for _, c := range wanted {
		sort.Strings(c.Callers)
		sort.Strings(c.Tests)
	}
	return nil
}

package store

import (
	"database/sql"
	"fmt"
	"maps"
	"sort"
	"strings"
	"time"
)

// ScanUpdate is one consistent snapshot. Never publish a new file hash until
// its symbols and outgoing edges have been successfully replaced.
type ScanUpdate struct {
	Entities             []*Entity
	InvalidateEmbeddings []string
	Archived             []string
	ReplaceFrom          []string
	Dependencies         []*Dependency
	Files                []*FileIndex
	Removed              []string
	Full                 bool
}

// insertRows amortizes planning and FULLTEXT maintenance across a bounded
// set of rows. Bind every value, including source text, as a parameter.
func insertRows(tx *sql.Tx, statement string, count, width int, row func(int) []any) error {
	values := "(?" + strings.Repeat(",?", width-1) + ")"
	for start := 0; start < count; {
		n := min(128, count-start)
		args := make([]any, 0, n*width)
		for i := start; i < start+n; i++ {
			args = append(args, row(i)...)
		}
		if _, err := tx.Exec(statement+values+strings.Repeat(","+values, n-1), args...); err != nil {
			return err
		}
		start += n
	}
	return nil
}

func (s *Store) ApplyScan(u ScanUpdate) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339)
	// Dolt's FULLTEXT index needs UPDATE for existing entities. REPLACE
	// on a duplicate key can panic in the embedded engine.
	if len(u.Entities) > 0 {
		var fresh []*Entity
		for _, e := range u.Entities {
			if e.CreatedAt.IsZero() {
				fresh = append(fresh, e)
				continue
			}
			_, err = tx.Exec(`UPDATE entities SET name=?,entity_type=?,file_path=?,line_start=?,line_end=?,signature=?,sig_hash=?,
 body_hash=?,receiver=?,visibility=?,language=?,status='active',body_text=?,doc_comment=?,skeleton=?,updated_at=? WHERE id=?`,
				e.Name, e.EntityType, e.FilePath, e.LineStart, e.LineEnd, e.Signature, e.SigHash, e.BodyHash, e.Receiver, e.Visibility, e.Language,
				e.BodyText, e.DocComment, e.Skeleton, now, e.ID)
			if err != nil {
				return fmt.Errorf("save %s: %w", e.ID, err)
			}
		}
		err = insertRows(tx, `INSERT INTO entities (id,name,entity_type,kind,file_path,line_start,line_end,
 signature,sig_hash,body_hash,receiver,visibility,fields,language,status,
 body_text,doc_comment,skeleton,created_at,updated_at) VALUES `, len(fresh), 20, func(i int) []any {
			e := fresh[i]
			return []any{e.ID, e.Name, e.EntityType, e.Kind, e.FilePath, e.LineStart, e.LineEnd, e.Signature, e.SigHash, e.BodyHash, e.Receiver, e.Visibility, e.Fields, e.Language, "active", e.BodyText, e.DocComment, e.Skeleton, now, now}
		})
		if err != nil {
			return fmt.Errorf("insert symbols: %w", err)
		}
	}
	for _, id := range u.InvalidateEmbeddings {
		if _, err = tx.Exec("DELETE FROM entity_embeddings WHERE entity_id=?", id); err != nil {
			return err
		}
	}
	for _, id := range u.Archived {
		if _, err = tx.Exec("UPDATE entities SET status='archived', updated_at=? WHERE id=?", now, id); err != nil {
			return err
		}
	}
	// A file with zero remaining calls still needs its old edges removed.
	if u.Full {
		if _, err = tx.Exec("DELETE FROM dependencies"); err != nil {
			return err
		}
	} else {
		for column, ids := range map[string][]string{"from_id": u.ReplaceFrom, "to_id": u.Archived} {
			for len(ids) > 0 {
				n := min(200, len(ids))
				args := make([]any, n)
				for i, id := range ids[:n] {
					args[i] = id
				}
				if _, err = tx.Exec("DELETE FROM dependencies WHERE "+column+" IN (?"+strings.Repeat(",?", n-1)+")", args...); err != nil {
					return err
				}
				ids = ids[n:]
			}
		}
	}
	err = insertRows(tx, "REPLACE INTO dependencies (from_id,to_id,dep_type,created_at) VALUES ", len(u.Dependencies), 4, func(i int) []any {
		d := u.Dependencies[i]
		return []any{d.FromID, d.ToID, d.DepType, now}
	})
	if err != nil {
		return fmt.Errorf("insert dependencies: %w", err)
	}
	for _, path := range u.Removed {
		if _, err = tx.Exec("DELETE FROM file_index WHERE file_path=?", path); err != nil {
			return err
		}
	}
	err = insertRows(tx, "REPLACE INTO file_index (file_path,scan_hash,scanned_at) VALUES ", len(u.Files), 3, func(i int) []any {
		f := u.Files[i]
		return []any{f.FilePath, f.ScanHash, now}
	})
	if err != nil {
		return fmt.Errorf("save file index: %w", err)
	}
	return tx.Commit()
}

// ReduceEdgeWrites turns a complete, freshly linked graph into the
// smallest set of outgoing edge lists to replace. Full rebuilds and
// initial scans benefit from the bulk path instead.
func (s *Store) ReduceEdgeWrites(u *ScanUpdate) error {
	old, err := s.GetAllDependencies()
	if err != nil {
		return fmt.Errorf("load previous dependencies: %w", err)
	}
	type edge struct{ target, kind string }
	group := func(deps []*Dependency) map[string]map[edge]bool {
		out := make(map[string]map[edge]bool)
		for _, d := range deps {
			if out[d.FromID] == nil {
				out[d.FromID] = make(map[edge]bool)
			}
			out[d.FromID][edge{d.ToID, d.DepType}] = true
		}
		return out
	}
	previous, current := group(old), group(u.Dependencies)
	replace := make(map[string]bool)
	for id, edges := range previous {
		if !maps.Equal(edges, current[id]) {
			replace[id] = true
		}
	}
	// Prefer a single bulk delete if there is widespread churn.
	if len(replace)*2 > len(previous) {
		return nil
	}
	u.Full = false
	for id := range replace {
		u.ReplaceFrom = append(u.ReplaceFrom, id)
	}
	sort.Strings(u.ReplaceFrom)
	filtered := u.Dependencies[:0]
	for _, d := range u.Dependencies {
		if replace[d.FromID] || previous[d.FromID] == nil {
			filtered = append(filtered, d)
		}
	}
	u.Dependencies = filtered
	return nil
}

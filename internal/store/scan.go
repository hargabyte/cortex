package store

import (
	"fmt"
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
		insert, err := tx.Prepare(`INSERT IGNORE INTO entities (id,name,entity_type,kind,file_path,line_start,line_end,
 signature,sig_hash,body_hash,receiver,visibility,fields,language,status,
 body_text,doc_comment,skeleton,created_at,updated_at)
 VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer insert.Close()
		for _, e := range u.Entities {
			if e.CreatedAt.IsZero() {
				_, err = insert.Exec(e.ID, e.Name, e.EntityType, e.Kind, e.FilePath, e.LineStart, e.LineEnd,
					e.Signature, e.SigHash, e.BodyHash, e.Receiver, e.Visibility, e.Fields, e.Language, "active",
					e.BodyText, e.DocComment, e.Skeleton, now, now)
			} else {
				_, err = tx.Exec(`UPDATE entities SET name=?,entity_type=?,file_path=?,line_start=?,line_end=?,signature=?,sig_hash=?,
 body_hash=?,receiver=?,visibility=?,language=?,status='active',body_text=?,doc_comment=?,skeleton=?,updated_at=? WHERE id=?`,
					e.Name, e.EntityType, e.FilePath, e.LineStart, e.LineEnd, e.Signature, e.SigHash, e.BodyHash, e.Receiver, e.Visibility, e.Language,
					e.BodyText, e.DocComment, e.Skeleton, now, e.ID)
			}
			if err != nil {
				return fmt.Errorf("save %s: %w", e.ID, err)
			}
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
	if len(u.Dependencies) > 0 {
		stmt, err := tx.Prepare("REPLACE INTO dependencies (from_id,to_id,dep_type,created_at) VALUES (?,?,?,?)")
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, d := range u.Dependencies {
			if _, err = stmt.Exec(d.FromID, d.ToID, d.DepType, now); err != nil {
				return fmt.Errorf("save dependency %s: %w", d.FromID, err)
			}
		}
	}
	for _, path := range u.Removed {
		if _, err = tx.Exec("DELETE FROM file_index WHERE file_path=?", path); err != nil {
			return err
		}
	}
	for _, f := range u.Files {
		if _, err = tx.Exec("REPLACE INTO file_index (file_path,scan_hash,scanned_at) VALUES (?,?,?)", f.FilePath, f.ScanHash, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

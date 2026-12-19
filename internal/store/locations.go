package store

import (
	"database/sql"
	"fmt"
)

// FindLocations reads only columns exposed by cx_find. Probe the name
// index before searching substrings, which require scanning the names.
func (s *Store) FindLocations(f EntityFilter) ([]*Entity, error) {
	if f.Limit <= 0 {
		f.Limit = 20
	}
	const base = "SELECT id,name,entity_type,file_path,line_start,line_end,status FROM entities WHERE "
	query := func(exact bool) ([]*Entity, error) {
		sql := base
		args := []any{f.Name}
		if exact {
			// Check status after looking up the name. Otherwise Dolt
			// sometimes chooses the unselective status index.
			sql += "name = ?"
		} else {
			sql += "LOWER(name) LIKE LOWER(?) AND status='active'"
			args[0] = "%" + f.Name + "%"
		}
		if f.EntityType != "" {
			sql += " AND entity_type=?"
			args = append(args, f.EntityType)
		}
		sql += " ORDER BY "
		if !exact {
			sql += "CASE WHEN name=? THEN 0 WHEN LOWER(name)=LOWER(?) THEN 1 ELSE 2 END,"
			args = append(args, f.Name, f.Name)
		}
		sql += "file_path,line_start,id"
		if !exact {
			sql += fmt.Sprintf(" LIMIT %d", f.Limit)
		}
		rows, err := s.db.Query(sql, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var matches []*Entity
		for rows.Next() {
			e := new(Entity)
			if err := rows.Scan(&e.ID, &e.Name, &e.EntityType, &e.FilePath, &e.LineStart, &e.LineEnd, &e.Status); err != nil {
				return nil, err
			}
			if e.Status == "active" && (!exact || e.Name == f.Name) {
				matches = append(matches, e)
			}
			if len(matches) == f.Limit {
				break
			}
		}
		return matches, rows.Err()
	}
	matches, err := query(true)
	if err != nil || len(matches) >= f.Limit {
		return matches, err
	}
	return query(false)
}

// VisitSymbols streams a compact projection for word matching. Hydrate
// bodies only for the top candidates, regardless of the number of terms.
func (s *Store) VisitSymbols(withDocs bool, visit func(id, name, path, doc string)) error {
	docField := "''"
	if withDocs {
		docField = "doc_comment"
	}
	rows, err := s.db.Query("SELECT id,name,file_path," + docField + " FROM entities WHERE status='active' AND entity_type<>'import'")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, path string
		var doc sql.NullString
		if err := rows.Scan(&id, &name, &path, &doc); err != nil {
			return err
		}
		visit(id, name, path, doc.String)
	}
	return rows.Err()
}

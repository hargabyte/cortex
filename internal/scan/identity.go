package scan

import (
	"fmt"

	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/store"
)

// Existing IDs are opaque handles, including those created by older versions.
// Reconcile within one file before deciding which callers need relinking.
type declaration struct{ kind, receiver, name string }
type identityIndex struct {
	byFile   map[string][]*store.Entity
	reserved map[string]bool
	assigned map[*extract.Entity]string
}

func newIdentities(rows []*store.Entity) *identityIndex {
	x := &identityIndex{map[string][]*store.Entity{}, map[string]bool{}, map[*extract.Entity]string{}}
	for _, r := range rows {
		x.reserved[r.ID] = true
		x.byFile[r.FilePath] = append(x.byFile[r.FilePath], r)
	}
	return x
}
func (x *identityIndex) assign(fr *fileScanResult) {
	old := map[declaration][]*store.Entity{}
	for _, r := range x.byFile[fr.relPath] {
		k := declaration{r.EntityType, r.Receiver, r.Name}
		old[k] = append(old[k], r)
	}
	groups := map[declaration][]*extract.Entity{}
	for _, entry := range fr.entities {
		e := entry.Entity
		k := declaration{string(e.Kind), e.Receiver, e.Name}
		groups[k] = append(groups[k], e)
	}
	for k, group := range groups {
		rows := old[k]
		// Prefer active declarations. A uniquely restored signature may reuse an archived handle.
		for _, e := range group {
			best, score, ties := "", 0, 0
			for _, r := range rows {
				weight := 0
				if len(group) == 1 && r.Status == "active" {
					weight = 1
				}
				if r.SigHash == e.SigHash {
					weight = 2
					if r.Status == "active" {
						weight += 4
					}
					if r.BodyHash == e.BodyHash {
						weight++
					}
					if r.LineStart == int(e.StartLine) {
						weight++
					}
				}
				if weight > score {
					best, score, ties = r.ID, weight, 1
				} else if weight == score {
					ties++
				}
			}
			if score > 0 && ties == 1 {
				x.assigned[e] = best
			}
		}
		// An overloaded name can produce two claimants for the same former row.
		counts := map[string]int{}
		for _, e := range group {
			counts[x.assigned[e]]++
		}
		for _, e := range group {
			if counts[x.assigned[e]] > 1 {
				delete(x.assigned, e)
			}
		}
	}
	for _, entry := range fr.entities {
		e := entry.Entity
		if x.assigned[e] != "" {
			continue
		}
		id := e.DeclarationID()
		base := id
		for n := 2; x.reserved[id]; n++ {
			id = fmt.Sprintf("%s-%d", base, n)
		}
		x.assigned[e] = id
		x.reserved[id] = true
	}
}

package scan

import (
	"testing"

	"github.com/anthropics/cx/internal/extract"
	"github.com/anthropics/cx/internal/store"
)

func TestNewHandleIndependentOfLine(t *testing.T) {
	e := extract.Entity{File: "auth.go", Name: "Login", Kind: extract.FunctionEntity, StartLine: 5}
	id := e.DeclarationID()
	e.StartLine = 99
	if id != e.DeclarationID() {
		t.Fatal("position affected logical identity")
	}
	old := &store.Entity{ID: "sa-fn-legacy-5-Login", FilePath: e.File, Name: e.Name, EntityType: string(e.Kind), Status: "active"}
	x := newIdentities([]*store.Entity{old})
	x.assign(&fileScanResult{relPath: e.File, entities: []extract.EntityWithNode{{Entity: &e}}})
	if x.assigned[&e] != old.ID {
		t.Fatal("lost legacy ID")
	}
}

func TestOverloadsAndReceiverSeparation(t *testing.T) {
	rows := []*store.Entity{{ID: "a", FilePath: "x.java", EntityType: "method", Receiver: "A", Name: "run", SigHash: "1", Status: "active"}, {ID: "b", FilePath: "x.java", EntityType: "method", Receiver: "A", Name: "run", SigHash: "2", Status: "active"}}
	index := newIdentities(rows)
	fr := fileScanResult{relPath: "x.java"}
	for _, pair := range [][2]string{{"A", "2"}, {"A", "1"}, {"B", "1"}} {
		e := &extract.Entity{File: "x.java", Name: "run", Receiver: pair[0], SigHash: pair[1], Kind: extract.EntityKind("method")}
		fr.entities = append(fr.entities, extract.EntityWithNode{Entity: e})
	}
	index.assign(&fr)
	if index.assigned[fr.entities[0].Entity] != "b" || index.assigned[fr.entities[1].Entity] != "a" || index.assigned[fr.entities[2].Entity] == "a" {
		t.Fatal(index.assigned)
	}
}

package context

import "testing"

func TestIdentifierEvidence(t *testing.T) {
	q := newSymbolQuery(ExtractIntent("fix dependency storage"))
	if m := q.rank("DependencyHistory", "internal/diff.go"); m.score != 0 {
		t.Fatal(m)
	}
	if m := q.rank("CreateDependency", "internal/store/deps.go"); m.score == 0 || m.exact || m.reason == "all terms in symbol" {
		t.Fatal(m)
	}
	q = newSymbolQuery(ExtractIntent("refactor LoadConfig"))
	if m := q.rank("Load", "internal/config/config.go"); m.score == 0 || m.exact {
		t.Fatal(m)
	}
	if m := q.rank("LoadConfig", "other.go"); !m.exact {
		t.Fatal(m)
	}
}

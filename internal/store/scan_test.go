package store

import "testing"

func TestActiveVectorSearchAndInvalidation(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"z", "a", "b", "archived", "other-dimension"} {
		if err := s.CreateEntity(&Entity{ID: id, Name: id, EntityType: "function", FilePath: "example.go", LineStart: 1}); err != nil {
			t.Fatal(err)
		}
		v := []float32{1, 1}
		switch id {
		case "archived":
			v = []float32{1, 0}
		case "z":
			v = []float32{-1, 0}
		case "other-dimension":
			v = []float32{1}
		}
		if err := s.SaveEmbedding(id, v, "test", "a"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ArchiveEntity("archived"); err != nil {
		t.Fatal(err)
	}
	query := []float32{1, 0}
	top, err := s.FindSimilar(query, 2)
	if err != nil || len(top) != 2 || top[0].EntityID != "a" || top[1].EntityID != "b" {
		t.Fatal(top, err)
	}
	if err := s.ApplyScan(ScanUpdate{InvalidateEmbeddings: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	all, err := s.FindSimilar(query, 0)
	if err != nil || len(all) != 2 || all[0].EntityID != "b" || all[1].EntityID != "z" {
		t.Fatal(all, err)
	}
}

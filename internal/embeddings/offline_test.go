package embeddings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestQueryNeverPreparesMissingModel(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "absent")
	t.Setenv("CX_MODEL_DIR", dir)
	if _, err := NewCachedEmbedder(); err == nil {
		t.Fatal("accepted missing model")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("created cache on read", err)
	}
}

package embeddings

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestModelDownloadAndOfflineReuse(t *testing.T) {
	dir := t.TempDir()
	file := modelFile{"onnx/model.onnx", 3, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/onnx/model.onnx" {
			io.WriteString(w, "abc")
		} else {
			io.WriteString(w, "bad")
		}
	}))
	defer server.Close()
	if err := file.ensure(server.Client(), server.URL+"/corrupt/", dir); err == nil {
		t.Fatal("accepted corrupt data")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) > 0 {
		t.Fatal(files, err)
	}
	if err := file.ensure(server.Client(), server.URL+"/", dir); err != nil {
		t.Fatal(err)
	}
	server.Close()
	if err := file.ensure(server.Client(), server.URL+"/", dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "model.onnx")); err != nil || string(b) != "abc" {
		t.Fatal(b, err)
	}
}

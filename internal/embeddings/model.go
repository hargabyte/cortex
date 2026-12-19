package embeddings

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Keep the model, tokenizer and config on the same revision. Downloading
// directly into CX_MODEL_DIR avoids requiring symlinks or a writable cwd.
const modelRevision = "1110a243fdf4706b3f48f1d95db1a4f5529b4d41"

type modelFile struct {
	path string
	size int64
	hash string
}

var modelFiles = []modelFile{
	{"config.json", 612, "953f9c0d463486b10a6871cc2fd59f223b2c70184f49815e7efbcab5d8908b41"},
	{"special_tokens_map.json", 112, "303df45a03609e4ead04bc3dc1536d0ab19b5358db685b6f3da123d05ec200e3"},
	{"tokenizer_config.json", 350, "acb92769e8195aabd29b7b2137a9e6d6e25c476a4f15aa4355c233426c61576b"},
	{"tokenizer.json", 466247, "be50c3628f2bf5bb5e3a7f17b1f74611b2561a3a27eeab05e5aa30f411572037"},
	{"onnx/model.onnx", 90405214, "6fd5d72fe4589f189f8ebc006442dbb529bb7ce38f8082112682524616046452"},
}

// ensureModel downloads and verifies the local embedding model for semantic
// search, reusing cached files for offline queries.
func ensureModel(cache string) (string, error) {
	dir := filepath.Join(cache, strings.ReplaceAll(DefaultModel, "/", "_"))
	if os.Getenv("CX_MCP_CHILD") == "1" {
		// Stdio requests may use a local model, never fetch one or start a helper.
		for _, f := range modelFiles {
			info, err := os.Stat(filepath.Join(dir, filepath.Base(f.path)))
			if err != nil || !info.Mode().IsRegular() || info.Size() != f.size {
				return "", fmt.Errorf("missing local model, run cx scan --embed from the CLI")
			}
		}
		return dir, nil
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	base := "https://huggingface.co/" + DefaultModel + "/resolve/" + modelRevision + "/"
	for _, file := range modelFiles {
		if err := file.ensure(client, base, dir); err != nil {
			return "", fmt.Errorf("%s: %w", file.path, err)
		}
	}
	return dir, nil
}

func (f modelFile) ensure(client *http.Client, base, dir string) error {
	path := filepath.Join(dir, filepath.Base(f.path))
	if info, err := os.Stat(path); err == nil {
		if info.Mode().IsRegular() && info.Size() == f.size {
			return nil
		}
		return fmt.Errorf("unexpected cached file at %s, check CX_MODEL_DIR or move the file to download a fresh copy", path)
	} else if !os.IsNotExist(err) {
		return err
	}

	resp, err := client.Get(base + f.path)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed: %s", resp.Status)
	}

	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, f.size+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n != f.size || fmt.Sprintf("%x", h.Sum(nil)) != f.hash {
		return fmt.Errorf("download failed checksum verification")
	}
	return os.Rename(tmp.Name(), path)
}

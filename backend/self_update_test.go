package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestApplyStagedUpdatePreservesData(t *testing.T) {
	root := t.TempDir()
	stage := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "dockwer-go"), []byte("old-bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "public", "old.txt"), []byte("old"), 0o644)
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "data", "state.json"), []byte("keep-me"), 0o600)
	_ = os.WriteFile(filepath.Join(stage, "dockwer-go"), []byte("new-bin"), 0o755)
	if err := os.MkdirAll(filepath.Join(stage, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(stage, "public", "index.html"), []byte("new-ui"), 0o644)

	if err := applyStagedUpdate(root, stage); err != nil {
		t.Fatal(err)
	}
	bin, _ := os.ReadFile(filepath.Join(root, "dockwer-go"))
	if string(bin) != "new-bin" {
		t.Fatalf("binary not replaced: %q", bin)
	}
	ui, err := os.ReadFile(filepath.Join(root, "public", "index.html"))
	if err != nil || string(ui) != "new-ui" {
		t.Fatalf("new public asset missing: %q %v", ui, err)
	}
	if _, err := os.Stat(filepath.Join(root, "public", "old.txt")); !os.IsNotExist(err) {
		t.Fatal("old static asset should be removed after directory swap")
	}
	state, err := os.ReadFile(filepath.Join(root, "data", "state.json"))
	if err != nil || string(state) != "keep-me" {
		t.Fatalf("data directory must be preserved: %q %v", state, err)
	}
}

func TestExtractTarGzRejectsTraversal(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "../escape.txt", Mode: 0o644, Size: 1})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	_ = gz.Close()
	archive := filepath.Join(t.TempDir(), "bad.tar.gz")
	if err := os.WriteFile(archive, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGz(archive, t.TempDir()); err == nil {
		t.Fatal("path traversal archive should be rejected")
	}
}

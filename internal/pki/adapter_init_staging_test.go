package pki

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMovePKIContentsMovesTreeAndSkipsScratch(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()

	mustMkdirAll(t, filepath.Join(src, "private"), 0o700)
	mustWriteFile(t, filepath.Join(src, "private", "ca.key"), []byte("ca-key"), 0o600)
	mustMkdirAll(t, filepath.Join(src, "issued"), 0o700)
	mustWriteFile(t, filepath.Join(src, "issued", "server.crt"), []byte("cert"), 0o600)
	mustWriteFile(t, filepath.Join(src, "index.txt"), []byte(""), 0o644)
	// Easy-RSA scratch directory must be skipped, not moved.
	mustMkdirAll(t, filepath.Join(src, "tmp"), 0o700)
	mustWriteFile(t, filepath.Join(src, "tmp", "scratch"), []byte("x"), 0o600)

	if err := movePKIContents(src, dst); err != nil {
		t.Fatalf("movePKIContents: %v", err)
	}

	wants := map[string]string{
		filepath.Join("private", "ca.key"):    "ca-key",
		filepath.Join("issued", "server.crt"): "cert",
		"index.txt":                           "",
	}
	for name, want := range wants {
		got, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil {
			t.Errorf("read %s: %v", name, err)
			continue
		}
		if string(got) != want {
			t.Errorf("%s content = %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tmp directory must not be moved, stat err = %v", err)
	}
	// Moved entries are removed from src; only the scratch dir remains.
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "tmp" {
		t.Errorf("src entries = %v, want only [tmp]", entries)
	}
}

func TestCopyTreePreservesStructureAndContent(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "copy")

	mustMkdirAll(t, filepath.Join(src, "private"), 0o700)
	mustWriteFile(t, filepath.Join(src, "private", "ca.key"), []byte("secret"), 0o600)
	mustWriteFile(t, filepath.Join(src, "ca.crt"), []byte("public"), 0o644)

	if err := copyTree(src, dst); err != nil {
		t.Fatalf("copyTree: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "private", "ca.key"))
	if err != nil || string(got) != "secret" {
		t.Fatalf("copied key = %q, err = %v", got, err)
	}
	info, err := os.Stat(filepath.Join(dst, "private", "ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("ca.key mode = %v, want 0600", info.Mode().Perm())
	}
}

func mustMkdirAll(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(path, mode); err != nil {
		t.Fatal(err)
	}
}

func mustWriteFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

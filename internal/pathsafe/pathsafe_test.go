package pathsafe

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExistingAndEnsureDirUseConfiguredAbsoluteRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "nested", "storage")
	if _, err := ExistingDir(root); err == nil {
		t.Fatal("missing directory should fail ExistingDir")
	}
	canonical, err := EnsureDir(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ExistingDir(root)
	if err != nil || got != canonical {
		t.Fatalf("ExistingDir = %q, %v; want %q", got, err, canonical)
	}
	if _, err := Join(canonical, "..", "outside"); err == nil {
		t.Fatal("Join must reject traversal outside the configured root")
	}
	sibling := canonical + "2"
	if _, err := Within(canonical, sibling); err == nil {
		t.Fatal("Within must not use a textual prefix match")
	}
}

func TestExistingDirRejectsRelativeAndFilesystemRoot(t *testing.T) {
	if _, err := ExistingDir("relative/path"); err == nil {
		t.Fatal("relative path must be rejected")
	}
	volume := filepath.VolumeName(t.TempDir())
	root := string(filepath.Separator)
	if volume != "" {
		root = volume + string(filepath.Separator)
	}
	if _, err := ExistingDir(root); err == nil {
		t.Fatal("filesystem root must be rejected")
	}
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ExistingDir(file); err == nil {
		t.Fatal("regular file must be rejected")
	}
}

package pathsafe

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ExistingDir returns the canonical absolute path of an existing directory.
// Filesystem roots are rejected so a bad environment value can never expose an
// entire volume to backup or package operations.
func ExistingDir(raw string) (string, error) {
	if raw == "" || !filepath.IsAbs(raw) {
		return "", errors.New("storage path must be absolute")
	}
	clean := filepath.Clean(raw)
	if isFilesystemRoot(clean) {
		return "", errors.New("filesystem root is not a valid storage directory")
	}
	canonical, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("storage path is not a directory")
	}
	return canonical, nil
}

// EnsureDir creates a configured directory when needed and returns its
// canonical absolute path.
func EnsureDir(raw string) (string, error) {
	if raw == "" || !filepath.IsAbs(raw) {
		return "", errors.New("storage path must be absolute")
	}
	clean := filepath.Clean(raw)
	if isFilesystemRoot(clean) {
		return "", errors.New("filesystem root is not a valid storage directory")
	}
	if err := os.MkdirAll(clean, 0700); err != nil {
		return "", err
	}
	return ExistingDir(clean)
}

// Within verifies that candidate is inside root without relying on a textual
// prefix (so /data/a cannot accidentally accept /data/ab).
func Within(root, candidate string) (string, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(candidate) {
		return "", fmt.Errorf("storage containment requires absolute paths")
	}
	root = filepath.Clean(root)
	candidate = filepath.Clean(candidate)
	rel, err := filepath.Rel(root, candidate)
	if err != nil || rel == "." || rel == ".." || filepath.IsAbs(rel) || (len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path is outside configured storage directory")
	}
	return candidate, nil
}

// Join returns a path proven to remain below an already canonical root.
func Join(root string, elements ...string) (string, error) {
	parts := append([]string{root}, elements...)
	return Within(root, filepath.Join(parts...))
}

func isFilesystemRoot(path string) bool {
	volume := filepath.VolumeName(path)
	rest := path
	if volume != "" {
		rest = path[len(volume):]
	}
	return filepath.Dir(path) == path || rest == string(filepath.Separator) || rest == ""
}

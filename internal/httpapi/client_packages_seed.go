package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/pathsafe"
	"tunneldeck-openvpn/internal/store"
)

// bundledClientPackage is one entry of client-packages/seed.json. It maps a
// bundled installer file (or an external link) to its client_packages metadata.
// source_url is provenance only and is never persisted.
type bundledClientPackage struct {
	Kind        string `json:"kind"`
	Platform    string `json:"platform"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	File        string `json:"file"`
	ExternalURL string `json:"external_url"`
	Description string `json:"description"`
	SourceURL   string `json:"source_url"`
}

type bundledClientPackageManifest struct {
	Packages []bundledClientPackage `json:"packages"`
}

// SeedBundledClientPackages seeds the client_packages table from the bundled
// seed.json in the client-package directory on first start only: when the
// table already has any row the call is a no-op, so later deployments never
// mutate operator data. Seeding failures are logged and never fail API
// startup. Bundled installer files are never checked, copied or hashed here:
// they live in the same directory as operator uploads (bind-mounted at
// deploy time) and downloads resolve them by storage_ref.
func SeedBundledClientPackages(ctx context.Context, db *store.Store, cfg config.Config) error {
	var count int
	if err := db.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_packages").Scan(&count); err != nil {
		return fmt.Errorf("count client_packages: %w", err)
	}
	if count > 0 {
		return nil
	}
	packageRoot := filepath.Clean(cfg.ClientPackagePath)
	if !filepath.IsAbs(packageRoot) {
		abs, err := filepath.Abs(packageRoot)
		if err != nil {
			return fmt.Errorf("resolve client package path: %w", err)
		}
		packageRoot = abs
	}
	manifestPath := filepath.Join(packageRoot, "seed.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			log.Printf("client installers: no %s; skipping seed", manifestPath)
			return nil
		}
		return fmt.Errorf("read %s: %w", manifestPath, err)
	}
	var manifest bundledClientPackageManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("parse %s: %w", manifestPath, err)
	}
	if len(manifest.Packages) == 0 {
		log.Printf("client installers: %s has no packages; skipping seed", manifestPath)
		return nil
	}
	seeded, skipped := 0, 0
	for _, item := range manifest.Packages {
		if err := seedBundledClientPackage(ctx, db, packageRoot, item); err != nil {
			skipped++
			log.Printf("client installers: seed %s %s skipped: %v", item.Platform, item.Name, err)
			continue
		}
		seeded++
	}
	log.Printf("client installers: seeded %d package(s), skipped %d", seeded, skipped)
	return nil
}

func seedBundledClientPackage(ctx context.Context, db *store.Store, packageRoot string, item bundledClientPackage) error {
	if strings.TrimSpace(item.Platform) == "" || strings.TrimSpace(item.Name) == "" || strings.TrimSpace(item.Version) == "" {
		return errors.New("platform, name and version are required")
	}
	pkg := store.ClientPackage{
		ID:          uuid.New(),
		Platform:    strings.TrimSpace(item.Platform),
		Name:        strings.TrimSpace(item.Name),
		Version:     strings.TrimSpace(item.Version),
		Description: strings.TrimSpace(item.Description),
	}
	switch strings.TrimSpace(item.Kind) {
	case "link":
		external, err := normalizeBundledExternalURL(item.ExternalURL)
		if err != nil {
			return err
		}
		pkg.Kind = "link"
		pkg.ExternalURL = external
	case "package":
		if strings.TrimSpace(item.File) == "" {
			return errors.New("file is required for kind=package")
		}
		if err := seedBundledClientPackageFile(ctx, db, packageRoot, item, &pkg); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown kind %q", item.Kind)
	}
	return db.CreateClientPackagePublished(ctx, pkg)
}

func seedBundledClientPackageFile(ctx context.Context, db *store.Store, packageRoot string, item bundledClientPackage, pkg *store.ClientPackage) error {
	// Validate the declared file name stays inside the package directory;
	// existence is intentionally not checked because bundled installers are
	// supplied by deploy staff into the same (bind-mounted) directory.
	if _, err := pathsafe.Within(packageRoot, filepath.Join(packageRoot, filepath.FromSlash(item.File))); err != nil {
		return fmt.Errorf("installer file path invalid: %w", err)
	}
	base := filepath.Base(filepath.FromSlash(item.File))
	if strings.ToLower(filepath.Ext(base)) == "" {
		base += ".zip"
	}
	pkg.Kind = "package"
	pkg.StorageRef = "client-packages/" + base
	pkg.SHA256 = ""
	return nil
}

func normalizeBundledExternalURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("external_url is required for kind=link")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", fmt.Errorf("external_url must be an https URL: %q", raw)
	}
	return trimmed, nil
}


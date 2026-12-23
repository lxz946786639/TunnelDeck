package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"ovpn-admin/internal/config"
	"ovpn-admin/internal/pathsafe"
	"ovpn-admin/internal/store"
)

// bundledClientPackage is one entry of client-installers/seed.json. It maps a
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
// client-installers directory on first start only: when the table already has
// any row the call is a no-op, so later deployments never mutate operator
// data. Seeding failures are logged and never fail API startup.
func SeedBundledClientPackages(ctx context.Context, db *store.Store, cfg config.Config) error {
	var count int
	if err := db.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_packages").Scan(&count); err != nil {
		return fmt.Errorf("count client_packages: %w", err)
	}
	if count > 0 {
		return nil
	}
	installerRoot := filepath.Clean(cfg.ClientInstallerPath)
	if !filepath.IsAbs(installerRoot) {
		abs, err := filepath.Abs(installerRoot)
		if err != nil {
			return fmt.Errorf("resolve client installer path: %w", err)
		}
		installerRoot = abs
	}
	manifestPath := filepath.Join(installerRoot, "seed.json")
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
		if err := seedBundledClientPackage(ctx, db, cfg, installerRoot, item); err != nil {
			skipped++
			log.Printf("client installers: seed %s %s skipped: %v", item.Platform, item.Name, err)
			continue
		}
		seeded++
	}
	log.Printf("client installers: seeded %d package(s), skipped %d", seeded, skipped)
	return nil
}

func seedBundledClientPackage(ctx context.Context, db *store.Store, cfg config.Config, installerRoot string, item bundledClientPackage) error {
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
		if err := seedBundledClientPackageFile(ctx, db, cfg, installerRoot, item, &pkg); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown kind %q", item.Kind)
	}
	return db.CreateClientPackagePublished(ctx, pkg)
}

func seedBundledClientPackageFile(ctx context.Context, db *store.Store, cfg config.Config, installerRoot string, item bundledClientPackage, pkg *store.ClientPackage) error {
	source, err := pathsafe.Within(installerRoot, filepath.Join(installerRoot, filepath.FromSlash(item.File)))
	if err != nil {
		return fmt.Errorf("installer file path invalid: %w", err)
	}
	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("installer file: %w", err)
	}
	if info.IsDir() || info.Size() == 0 {
		return errors.New("installer file missing or empty")
	}
	uploadRoot, err := pathsafe.EnsureDir(cfg.ClientPackagePath)
	if err != nil {
		return fmt.Errorf("client package storage: %w", err)
	}
	extension := strings.ToLower(filepath.Ext(source))
	if extension == "" {
		extension = ".zip"
	}
	relative := "client-packages/" + pkg.ID.String() + extension
	target, err := pathsafe.Join(uploadRoot, pkg.ID.String()+extension)
	if err != nil {
		return fmt.Errorf("target path invalid: %w", err)
	}
	digest, err := copyFileSHA256(source, target)
	if err != nil {
		_ = os.Remove(target)
		return fmt.Errorf("copy installer: %w", err)
	}
	pkg.Kind = "package"
	pkg.StorageRef = relative
	pkg.SHA256 = digest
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

func copyFileSHA256(source, target string) (string, error) {
	in, err := os.Open(source)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return "", err
	}
	defer out.Close()
	digest := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, digest), in); err != nil {
		return "", err
	}
	if err := out.Sync(); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

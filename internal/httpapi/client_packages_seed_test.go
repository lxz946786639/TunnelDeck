package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/store"
)

func seedTestConfig(t *testing.T) (config.Config, string) {
	t.Helper()
	root := t.TempDir()
	cfg := config.Config{
		ClientPackagePath: root,
	}
	return cfg, root
}

func writeSeedManifest(t *testing.T, root string, items []bundledClientPackage) {
	t.Helper()
	raw, err := json.Marshal(bundledClientPackageManifest{Packages: items})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "seed.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func openSeedStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	return st
}

func clearClientPackages(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	if _, err := st.DB.ExecContext(ctx, "DELETE FROM client_package_events"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB.ExecContext(ctx, "DELETE FROM client_packages"); err != nil {
		t.Fatal(err)
	}
}

func TestSeedBundledClientPackagesSeedsEmptyTable(t *testing.T) {
	st := openSeedStore(t)
	clearClientPackages(t, st)
	cfg, root := seedTestConfig(t)
	// Bundled installer files are NOT required to exist for seeding; they are
	// supplied by deploy staff into the same bind-mounted directory.
	writeSeedManifest(t, root, []bundledClientPackage{
		{Kind: "package", Platform: "Windows", Name: "OpenVPN Connect", Version: "3.9.1.5153", File: "installer.msi", Description: "d"},
		{Kind: "link", Platform: "Android", Name: "OpenVPN Connect", Version: "Google Play", ExternalURL: "https://play.google.com/store/apps/details?id=net.openvpn.openvpn"},
	})
	if err := SeedBundledClientPackages(context.Background(), st, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	items, err := st.ListClientPackages(context.Background(), "published", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("published packages = %d, want 2", len(items))
	}
	var pkgItem, linkItem *store.ClientPackage
	for i := range items {
		switch items[i].Kind {
		case "package":
			pkgItem = &items[i]
		case "link":
			linkItem = &items[i]
		}
	}
	if pkgItem == nil || linkItem == nil {
		t.Fatalf("expected one package and one link, got %+v", items)
	}
	// storage_ref points at the bundled file name (same directory as uploads);
	// sha256 is intentionally empty because seeding never hashes files.
	if pkgItem.StorageRef != "client-packages/installer.msi" {
		t.Errorf("storage_ref = %q, want client-packages/installer.msi", pkgItem.StorageRef)
	}
	if pkgItem.SHA256 != "" {
		t.Errorf("seeded sha256 should be empty, got %q", pkgItem.SHA256)
	}
	// Seeding must not copy anything into the package directory.
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "seed.json" {
			t.Errorf("unexpected file in package dir after seed: %s", entry.Name())
		}
	}
	if linkItem.ExternalURL != "https://play.google.com/store/apps/details?id=net.openvpn.openvpn" {
		t.Errorf("link external_url = %q", linkItem.ExternalURL)
	}
	if linkItem.StorageRef != "" {
		t.Errorf("link storage_ref should be empty, got %q", linkItem.StorageRef)
	}
	for _, item := range items {
		if item.CreatedBy != nil {
			t.Errorf("seeded package created_by should be NULL, got %v", item.CreatedBy)
		}
	}
}

func TestSeedBundledClientPackagesNoOpWhenTableNotEmpty(t *testing.T) {
	st := openSeedStore(t)
	clearClientPackages(t, st)
	cfg, root := seedTestConfig(t)
	// Pre-existing row (operator data) must block seeding.
	existing := store.ClientPackage{ID: uuid.New(), Platform: "Windows", Name: "operator", Version: "1.0", Kind: "package", StorageRef: "client-packages/x.msi", CreatedBy: nil}
	if err := st.CreateClientPackagePublished(context.Background(), existing); err != nil {
		t.Fatal(err)
	}
	writeSeedManifest(t, root, []bundledClientPackage{
		{Kind: "package", Platform: "Linux", Name: "seed", Version: "2.0", File: "nope.zip"},
	})
	if err := SeedBundledClientPackages(context.Background(), st, cfg); err != nil {
		t.Fatalf("seed: %v", err)
	}
	items, _ := st.ListClientPackages(context.Background(), "", 10)
	if len(items) != 1 {
		t.Fatalf("packages = %d, want only the operator row", len(items))
	}
	if items[0].Name != "operator" {
		t.Errorf("operator row was replaced: %+v", items[0])
	}
}

func TestSeedBundledClientPackagesSkipsInvalidEntries(t *testing.T) {
	st := openSeedStore(t)
	clearClientPackages(t, st)
	cfg, root := seedTestConfig(t)
	writeSeedManifest(t, root, []bundledClientPackage{
		// Missing files are seeded fine now (existence is not checked);
		// only traversal, bad scheme and missing required fields are rejected.
		{Kind: "package", Platform: "Windows", Name: "traversal", Version: "1.0", File: "../evil.msi"},
		{Kind: "link", Platform: "iOS", Name: "bad-scheme", Version: "1.0", ExternalURL: "http://insecure.example"},
		{Kind: "package", Platform: "", Name: "no-platform", Version: "1.0", File: "x.msi"},
	})
	if err := SeedBundledClientPackages(context.Background(), st, cfg); err != nil {
		t.Fatalf("seed should not fail on invalid entries: %v", err)
	}
	items, _ := st.ListClientPackages(context.Background(), "", 10)
	if len(items) != 0 {
		t.Fatalf("expected no rows seeded, got %d: %+v", len(items), items)
	}
}

func TestSeedBundledClientPackagesMissingManifest(t *testing.T) {
	st := openSeedStore(t)
	clearClientPackages(t, st)
	cfg, _ := seedTestConfig(t)
	if err := SeedBundledClientPackages(context.Background(), st, cfg); err != nil {
		t.Fatalf("missing seed.json should be a no-op, got %v", err)
	}
	items, _ := st.ListClientPackages(context.Background(), "", 10)
	if len(items) != 0 {
		t.Fatalf("expected no rows, got %d", len(items))
	}
}

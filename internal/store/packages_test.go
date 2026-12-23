package store

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
)

// TestCreateClientPackagePublished verifies the first-start seeding insert:
// the row lands as published with published_at set, and created_by may be NULL
// (system-seeded packages have no human creator).
func TestCreateClientPackagePublished(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_packages WHERE id = $1", id)
	})

	pkg := ClientPackage{
		ID:          id,
		Platform:    "Windows",
		Name:        "OpenVPN Connect",
		Version:     "2026-12-17",
		Kind:        "package",
		StorageRef:  "client-packages/" + id.String() + ".msi",
		SHA256:      "abc123",
		Description: "seeded",
	}
	if err := st.CreateClientPackagePublished(ctx, pkg); err != nil {
		t.Fatalf("create published: %v", err)
	}
	got, err := st.FindClientPackage(ctx, id)
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got.State != "published" {
		t.Errorf("state = %q, want published", got.State)
	}
	if got.PublishedAt == nil {
		t.Error("published_at should be set for published package")
	}
	if got.CreatedBy != nil {
		t.Errorf("created_by = %v, want NULL for system seed", got.CreatedBy)
	}
	if got.SHA256 != "abc123" || got.StorageRef != pkg.StorageRef {
		t.Errorf("round-trip mismatch: sha=%q ref=%q", got.SHA256, got.StorageRef)
	}
}

// TestUpdateClientPackage verifies the operator-editable metadata update path:
// name, version, description and external_url are written back, immutable
// fields stay untouched, and a missing row reports false.
func TestUpdateClientPackage(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_packages WHERE id = $1", id)
	})

	pkg := ClientPackage{
		ID:          id,
		Platform:    "Windows",
		Name:        "OpenVPN Connect",
		Version:     "3.9.1.5153",
		Kind:        "package",
		StorageRef:  "client-packages/" + id.String() + ".msi",
		SHA256:      "abc123",
		Description: "seeded",
	}
	if err := st.CreateClientPackage(ctx, pkg); err != nil {
		t.Fatal(err)
	}
	updated, err := st.UpdateClientPackage(ctx, id, "OpenVPN Connect", "3.9.2.6318", "new description", "")
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !updated {
		t.Fatal("update reported no rows affected")
	}
	got, err := st.FindClientPackage(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "3.9.2.6318" || got.Description != "new description" {
		t.Errorf("round-trip mismatch: version=%q description=%q", got.Version, got.Description)
	}
	if got.Kind != "package" || got.StorageRef != pkg.StorageRef || got.SHA256 != "abc123" {
		t.Errorf("immutable field changed: kind=%q ref=%q sha=%q", got.Kind, got.StorageRef, got.SHA256)
	}
	if got.ExternalURL != "" {
		t.Errorf("external_url = %q, want empty", got.ExternalURL)
	}

	missing, err := st.UpdateClientPackage(ctx, uuid.New(), "x", "1", "", "")
	if err != nil {
		t.Fatalf("update missing row: %v", err)
	}
	if missing {
		t.Error("update on missing row should report false")
	}
}

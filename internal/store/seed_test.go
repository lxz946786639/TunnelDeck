package store

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestSeedDefaultServerConfigIdempotent verifies that SeedDefaultServerConfig
// inserts exactly one applied revision when the table is empty, and is a no-op
// on subsequent calls. It requires a live PostgreSQL; set TUNNELDECK_DATABASE_URL
// to run it.
func TestSeedDefaultServerConfigIdempotent(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_DATABASE_URL not set; skipping DB-backed seed test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()

	// Clean up any existing rows so the test is repeatable.
	if _, err := db.ExecContext(ctx, "DELETE FROM server_config_revisions"); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	values := map[string]any{
		"protocol":     "tcp",
		"port":         1194,
		"cipher":       "AES-256-GCM",
		"topology":     "subnet",
		"persist_key":  true,
		"log":          "level3",
		"status":       "3",
		"duplicate_cn": false,
		"keepalive":    "10 60",
	}

	// First call: should seed.
	seeded, err := s.SeedDefaultServerConfig(ctx, values)
	if err != nil {
		t.Fatalf("first seed: %v", err)
	}
	if !seeded {
		t.Fatal("first seed should report seeded=true")
	}

	// Verify the revision exists and is applied.
	revs, err := s.ListServerConfigRevisions(ctx, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(revs) != 1 {
		t.Fatalf("expected 1 revision, got %d", len(revs))
	}
	if revs[0].State != "applied" {
		t.Errorf("state = %q, want applied", revs[0].State)
	}
	if revs[0].Version != 1 {
		t.Errorf("version = %d, want 1", revs[0].Version)
	}
	if revs[0].CreatedBy != nil {
		t.Errorf("created_by should be nil for system seed, got %v", revs[0].CreatedBy)
	}

	// Second call: should be a no-op.
	seeded2, err := s.SeedDefaultServerConfig(ctx, values)
	if err != nil {
		t.Fatalf("second seed: %v", err)
	}
	if seeded2 {
		t.Error("second seed should report seeded=false (idempotent)")
	}
	revs2, _ := s.ListServerConfigRevisions(ctx, 10)
	if len(revs2) != 1 {
		t.Errorf("expected still 1 revision after second seed, got %d", len(revs2))
	}

	// Cleanup.
	_, _ = db.ExecContext(ctx, "DELETE FROM server_config_revisions")
}

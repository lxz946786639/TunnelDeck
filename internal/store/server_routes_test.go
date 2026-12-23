package store

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestServerRouteCIDRHelpers verifies CIDR <-> network/mask conversion and
// mask/prefix helpers without a database.
func TestServerRouteCIDRHelpers(t *testing.T) {
	cases := []struct {
		cidr        string
		network     string
		mask        string
		ok          bool
	}{
		{"172.16.20.0/24", "172.16.20.0", "255.255.255.0", true},
		{"172.16.10.5/24", "172.16.10.0", "255.255.255.0", true},
		{"10.8.0.0/8", "10.0.0.0", "255.0.0.0", true},
		{"192.168.1.100/32", "192.168.1.100", "255.255.255.255", true},
		{"0.0.0.0/0", "", "", false},
		{"not-a-cidr", "", "", false},
		{"10.0.0.0/33", "", "", false},
		{"172.16.20.0/255.255.255.0", "", "", false},
	}
	for _, testCase := range cases {
		network, mask, ok := cidrToNetworkMask(testCase.cidr)
		if ok != testCase.ok {
			t.Fatalf("cidrToNetworkMask(%q) ok = %v, want %v", testCase.cidr, ok, testCase.ok)
		}
		if ok && (network != testCase.network || mask != testCase.mask) {
			t.Fatalf("cidrToNetworkMask(%q) = (%q, %q), want (%q, %q)", testCase.cidr, network, mask, testCase.network, testCase.mask)
		}
	}

	route := ServerRoute{Network: "172.16.20.0", Mask: "255.255.255.0"}
	if got := route.CIDR(); got != "172.16.20.0/24" {
		t.Fatalf("CIDR() = %q, want 172.16.20.0/24", got)
	}
	route = ServerRoute{Network: "172.16.20.0", Mask: "not-a-mask"}
	if got := route.CIDR(); got != "172.16.20.0" {
		t.Fatalf("CIDR() invalid mask = %q, want bare network", got)
	}
	if bits, ok := maskToBits("255.255.255.0"); !ok || bits != 24 {
		t.Fatalf("maskToBits(255.255.255.0) = %d, %v, want 24, true", bits, ok)
	}
	if bits, ok := maskToBits("255.255.255.255"); !ok || bits != 32 {
		t.Fatalf("maskToBits(255.255.255.255) = %d, %v, want 32, true", bits, ok)
	}
}

// TestServerRoutesDBBacked exercises the server_routes store methods against a
// live PostgreSQL; set TUNNELDECK_DATABASE_URL to run it.
func TestServerRoutesDBBacked(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_DATABASE_URL not set; skipping DB-backed server_routes test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	s := &Store{DB: db}
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "DELETE FROM server_routes"); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	routes, err := s.ListServerRoutes(ctx)
	if err != nil {
		t.Fatalf("list empty: %v", err)
	}
	if len(routes) != 0 {
		t.Fatalf("expected empty table, got %d routes", len(routes))
	}

	route, err := s.CreateServerRoute(ctx, "172.16.20.0/24", nil)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if route.Network != "172.16.20.0" || route.Mask != "255.255.255.0" {
		t.Fatalf("unexpected route: %#v", route)
	}
	// Duplicate create is idempotent: same row comes back.
	duplicate, err := s.CreateServerRoute(ctx, "172.16.20.0/24", nil)
	if err != nil {
		t.Fatalf("duplicate create: %v", err)
	}
	if duplicate.ID != route.ID {
		t.Fatalf("duplicate create returned different row: %#v", duplicate)
	}
	if _, err := s.CreateServerRoute(ctx, "garbage", nil); err == nil {
		t.Fatal("expected invalid CIDR error")
	}

	// Batch import: mixed existing + new, duplicates skipped.
	imported, err := s.ImportServerRoutes(ctx, []string{"172.16.10.0/24", "172.16.20.0/24", "192.168.0.0/16"}, nil)
	if err != nil {
		t.Fatalf("import: %v", err)
	}
	if len(imported) != 2 {
		t.Fatalf("imported = %d, want 2 new routes", len(imported))
	}
	// Whole batch rejects on any invalid CIDR.
	if _, err := s.ImportServerRoutes(ctx, []string{"10.0.0.0/8", "bogus"}, nil); err == nil {
		t.Fatal("expected batch reject on invalid CIDR")
	}

	routes, err = s.ListServerRoutes(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(routes) != 3 {
		t.Fatalf("list = %d routes, want 3", len(routes))
	}
	cidrs, err := s.ServerRouteCIDRs(ctx)
	if err != nil {
		t.Fatalf("cidrs: %v", err)
	}
	if len(cidrs) != 3 {
		t.Fatalf("ServerRouteCIDRs = %d, want 3", len(cidrs))
	}

	if err := s.DeleteServerRoute(ctx, route.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	routes, err = s.ListServerRoutes(ctx)
	if err != nil {
		t.Fatalf("list after delete: %v", err)
	}
	if len(routes) != 2 {
		t.Fatalf("list after delete = %d, want 2", len(routes))
	}
}

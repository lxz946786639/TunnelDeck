package store

import (
	"context"
	"errors"
	"os"
	"testing"
)

func TestClientEndpointDoesNotSeedADeploymentDefault(t *testing.T) {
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
	if _, err := st.DB.ExecContext(ctx, "DELETE FROM client_endpoints"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_endpoints") })

	if _, err := st.GetClientEndpoint(ctx); !errors.Is(err, ErrClientEndpointUnconfigured) {
		t.Fatalf("empty endpoint error = %v, want ErrClientEndpointUnconfigured", err)
	}
	var count int
	if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_endpoints").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("GET seeded %d endpoint rows", count)
	}
	if err := st.UpsertClientEndpoint(ctx, "2001:db8::10", 1194); err != nil {
		t.Fatal(err)
	}
	endpoint, err := st.GetClientEndpoint(ctx)
	if err != nil || endpoint.RemoteHost != "2001:db8::10" || endpoint.RemotePort != 1194 {
		t.Fatalf("configured endpoint = %+v, %v", endpoint, err)
	}
}

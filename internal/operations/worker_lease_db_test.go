package operations

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/store"
)

func leaseTestStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	if err := db.Migrate(ctx, "../../migrations"); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func insertLeaseOperation(t *testing.T, st *store.Store, operationType string) (uuid.UUID, string) {
	t.Helper()
	id := uuid.New()
	key := "lease-test:" + id.String()
	_, err := st.DB.ExecContext(context.Background(), `INSERT INTO operations(id, idempotency_key, type, target_type, state, request_id)
		VALUES ($1,$2,$3,'test','queued','req-lease-test')`, id, key, operationType)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM operation_steps WHERE operation_id = $1", id)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM operations WHERE id = $1", id)
	})
	return id, key
}

func TestLostLeaseAutoRetriesReadOnlyAndFencesOldOwner(t *testing.T) {
	st := leaseTestStore(t)
	id, _ := insertLeaseOperation(t, st, "ccd_read")
	ctx := context.Background()
	op, _, firstToken, claimed, err := claim(ctx, st.DB, 30*time.Second)
	if err != nil || !claimed {
		t.Fatalf("first claim: claimed=%v err=%v", claimed, err)
	}
	if op.ID != id {
		t.Skipf("another queued operation %s was claimed before test row", op.ID)
	}
	if _, err := st.DB.ExecContext(ctx, "UPDATE operations SET lease_until = now() - interval '1 second' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	reclaimed, _, secondToken, ok, err := claim(ctx, st.DB, 30*time.Second)
	if err != nil || !ok || reclaimed.ID != id {
		t.Fatalf("read-only reclaim: ok=%v err=%v", ok, err)
	}
	if secondToken <= firstToken {
		t.Fatalf("fence token did not advance: first=%d second=%d", firstToken, secondToken)
	}
	if err := st.UpdateOperationLeased(ctx, id, firstToken, StateSucceeded, 1, "", "", nil); !errors.Is(err, store.ErrOperationLeaseLost) {
		t.Fatalf("stale owner update = %v, want ErrOperationLeaseLost", err)
	}
	if err := st.UpdateOperationLeased(ctx, id, secondToken, StateSucceeded, 1, "", "", nil); err != nil {
		t.Fatalf("current owner update: %v", err)
	}
}

func TestLostLeaseParksMutatingOperationForManualRecovery(t *testing.T) {
	st := leaseTestStore(t)
	id, _ := insertLeaseOperation(t, st, "certificate_revoke")
	ctx := context.Background()
	op, _, firstToken, claimed, err := claim(ctx, st.DB, 30*time.Second)
	if err != nil || !claimed {
		t.Fatalf("first claim: claimed=%v err=%v", claimed, err)
	}
	if op.ID != id {
		t.Skipf("another queued operation %s was claimed before test row", op.ID)
	}
	if _, err := st.DB.ExecContext(ctx, "UPDATE operations SET lease_until = now() - interval '1 second' WHERE id = $1", id); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ok, err := claim(ctx, st.DB, 30*time.Second); err != nil || ok {
		t.Fatalf("mutating operation must not be auto-claimed: ok=%v err=%v", ok, err)
	}
	var state string
	if err := st.DB.QueryRowContext(ctx, "SELECT state FROM operations WHERE id = $1", id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != StateManualRecoveryRequired {
		t.Fatalf("state = %q, want %q", state, StateManualRecoveryRequired)
	}
	if err := st.UpdateOperationLeased(ctx, id, firstToken, StateSucceeded, 1, "", "", nil); !errors.Is(err, store.ErrOperationLeaseLost) {
		t.Fatalf("stale owner update = %v, want ErrOperationLeaseLost", err)
	}
}

package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// TestServerConfigRevisionDeleteDBBacked exercises the revision delete guards
// against a migrated test database; set TUNNELDECK_TEST_DATABASE_URL to run it.
func TestServerConfigRevisionDeleteDBBacked(t *testing.T) {
	s := openMigratedStore(t)
	db := s.DB
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "DELETE FROM server_config_revisions"); err != nil {
		t.Fatalf("cleanup revisions: %v", err)
	}

	// v1: applied revision (rollback anchor, must survive deletes).
	appliedID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO server_config_revisions(id, version, values, state)
		VALUES ($1, 1, '{"protocol":"tcp"}'::jsonb, 'applied')`, appliedID); err != nil {
		t.Fatalf("seed applied revision: %v", err)
	}
	// v2: draft revision produced by a preview.
	draft := ServerConfigRevision{ID: uuid.New(), Values: map[string]any{"protocol": "udp"}}
	if err := s.CreateServerConfigRevision(ctx, draft); err != nil {
		t.Fatalf("create draft revision: %v", err)
	}

	// The SQL state guard rejects deleting a non-draft revision.
	if deleted, err := s.DeleteServerConfigRevision(ctx, appliedID); err != nil || deleted {
		t.Fatalf("applied revision delete: deleted=%v err=%v, want false/nil", deleted, err)
	}

	// An apply task referencing the draft makes it non-deletable at the API
	// layer; the store helper must report that reference.
	opID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO operations(id, idempotency_key, type, target_type, state, request_id, input)
		VALUES ($1, $2, 'server_config_apply', 'system', 'queued', 'req-test', $3)`,
		opID, "test-"+opID.String(), `{"revision_id":"`+draft.ID.String()+`"}`); err != nil {
		t.Fatalf("seed operation: %v", err)
	}
	active, err := s.HasActiveServerConfigApplyForRevision(ctx, draft.ID)
	if err != nil || !active {
		t.Fatalf("HasActiveServerConfigApplyForRevision = %v, %v, want true/nil", active, err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM operations WHERE id = $1", opID); err != nil {
		t.Fatalf("cleanup operation: %v", err)
	}
	active, err = s.HasActiveServerConfigApplyForRevision(ctx, draft.ID)
	if err != nil || active {
		t.Fatalf("HasActiveServerConfigApplyForRevision after cleanup = %v, %v, want false/nil", active, err)
	}

	// Deleting the draft succeeds and removes it from the list.
	deleted, err := s.DeleteServerConfigRevision(ctx, draft.ID)
	if err != nil || !deleted {
		t.Fatalf("draft revision delete: deleted=%v err=%v, want true/nil", deleted, err)
	}
	revs, err := s.ListServerConfigRevisions(ctx, 10)
	if err != nil {
		t.Fatalf("list revisions: %v", err)
	}
	if len(revs) != 1 || revs[0].ID != appliedID {
		t.Fatalf("expected only the applied revision to remain, got %d revisions", len(revs))
	}

	// A new draft still gets MAX(version)+1 after the delete.
	next := ServerConfigRevision{ID: uuid.New(), Values: map[string]any{"protocol": "tcp"}}
	if err := s.CreateServerConfigRevision(ctx, next); err != nil {
		t.Fatalf("create next revision: %v", err)
	}
	found, err := s.FindServerConfigRevision(ctx, next.ID)
	if err != nil {
		t.Fatalf("find next revision: %v", err)
	}
	if found.Version != 2 {
		t.Fatalf("next version = %d, want 2", found.Version)
	}
}

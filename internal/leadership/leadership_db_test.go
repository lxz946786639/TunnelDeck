package leadership

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

func testDatabase(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestAcquireIsExclusiveAcrossConnections(t *testing.T) {
	db := testDatabase(t)
	ctx := context.Background()
	name := "leadership-test-" + time.Now().Format("150405.000000000")
	first, err := Acquire(ctx, db, name)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release(context.Background())
	if _, err := Acquire(ctx, db, name); !errors.Is(err, ErrNotLeader) {
		t.Fatalf("second acquire error = %v, want ErrNotLeader", err)
	}
	if err := first.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if err := first.Release(ctx); err != nil {
		t.Fatal(err)
	}
	second, err := Acquire(ctx, db, name)
	if err != nil {
		t.Fatalf("acquire after release: %v", err)
	}
	_ = second.Release(ctx)
}

func TestWithExclusiveLockSerializesConcurrentStartup(t *testing.T) {
	db := testDatabase(t)
	ctx := context.Background()
	name := "startup-test-" + time.Now().Format("150405.000000000")
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	var active, maxActive atomic.Int32
	run := func(block bool) error {
		return WithExclusiveLock(ctx, db, name, func() error {
			current := active.Add(1)
			for {
				old := maxActive.Load()
				if current <= old || maxActive.CompareAndSwap(old, current) {
					break
				}
			}
			if block {
				close(entered)
				<-release
			}
			active.Add(-1)
			return nil
		})
	}
	go func() { done <- run(true) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first startup lock holder did not enter")
	}
	secondDone := make(chan error, 1)
	go func() { secondDone <- run(false) }()
	select {
	case err := <-secondDone:
		t.Fatalf("second startup entered before first released: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-secondDone; err != nil {
		t.Fatal(err)
	}
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("max concurrent startup sections = %d, want 1", got)
	}
}

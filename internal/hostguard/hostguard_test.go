package hostguard

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRunChownsAndReconciles(t *testing.T) {
	chownCalls := 0
	reconcileCalls := 0
	g := func(dir string, uid, gid int) error {
		chownCalls++
		if dir != ControlDir {
			t.Fatalf("unexpected dir %q", dir)
		}
		if uid != 999 || gid != 999 {
			t.Fatalf("unexpected uid/gid %d/%d", uid, gid)
		}
		return nil
	}
	r := func(ctx context.Context) error {
		reconcileCalls++
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if err := Run(ctx, 10*time.Millisecond, 999, 999, g, r); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if chownCalls == 0 {
		t.Fatal("expected chown to be called")
	}
	if reconcileCalls == 0 {
		t.Fatal("expected reconcile to be called")
	}
}

func TestRunToleratesChownError(t *testing.T) {
	reconcileCalls := 0
	g := func(dir string, uid, gid int) error { return errors.New("no such dir") }
	r := func(ctx context.Context) error {
		reconcileCalls++
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if err := Run(ctx, 10*time.Millisecond, 999, 999, g, r); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if reconcileCalls == 0 {
		t.Fatal("reconcile should still run when chown fails")
	}
}

func TestRunNilReconcile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	if err := Run(ctx, 10*time.Millisecond, 999, 999, nil, nil); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

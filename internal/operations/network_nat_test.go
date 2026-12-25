package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/hostnat"
	"tunneldeck-openvpn/internal/store"
)

// stubHostNAT is a HostNATCollector stand-in for executor tests.
type stubHostNAT struct {
	result hostnat.Result
	err    error
	req    hostnat.ApplyRequest
	calls  int
}

func (s *stubHostNAT) Apply(ctx context.Context, req hostnat.ApplyRequest) (hostnat.Result, error) {
	s.calls++
	s.req = req
	if s.err != nil {
		return hostnat.Result{}, s.err
	}
	return s.result, nil
}

// unreachableStore builds a Store whose DB cannot be reached, so every query
// fails fast without a live database.
func unreachableStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := sql.Open("pgx", "postgres://invalid@127.0.0.1:1/db?sslmode=disable&connect_timeout=1")
	if err != nil {
		t.Skipf("sql.Open unavailable: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &store.Store{DB: db}
}

func TestNetworkNatApplyExecutorRejectsInvalidInput(t *testing.T) {
	executor := &NetworkNatApplyExecutor{}
	cases := []string{`not-json`, `{"actor_id": 5}`, `[1,2,3]`}
	for _, input := range cases {
		op := domain.Operation{Type: "network_nat_apply"}
		if _, err := executor.Execute(t.Context(), op, json.RawMessage(input)); err == nil {
			t.Fatalf("expected %s to fail", input)
		}
	}
}

func TestNetworkNatApplyExecutorSurfacesStoreError(t *testing.T) {
	stub := &stubHostNAT{}
	executor := &NetworkNatApplyExecutor{Store: unreachableStore(t), HostNAT: stub}
	op := domain.Operation{Type: "network_nat_apply"}
	if _, err := executor.Execute(t.Context(), op, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected store error")
	}
	if stub.calls != 0 {
		t.Fatalf("collector must not be called when defaults lookup fails, got %d calls", stub.calls)
	}
}

func TestNetworkNatApplyExecutorPropagatesCollectorError(t *testing.T) {
	stub := &stubHostNAT{err: errors.New("docker socket unavailable")}
	executor := &NetworkNatApplyExecutor{Store: unreachableStore(t), HostNAT: stub}
	op := domain.Operation{Type: "network_nat_apply"}
	if _, err := executor.Execute(t.Context(), op, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected error")
	}
}

var _ = context.Background

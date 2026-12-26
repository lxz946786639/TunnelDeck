package store

import (
	"context"
	"database/sql"
	"math"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func poolTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set; skipping DB-backed pool test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s := &Store{DB: db}
	ctx := context.Background()
	if err := s.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return s, ctx
}

// seedPoolForTest inserts an isolated /24 pool and backdates it so
// FindDefaultPool prefers it over the migration-seeded default pool.
// It returns the pool ID and the "10.77.<x>." address prefix.
func seedPoolForTest(t *testing.T, s *Store, ctx context.Context) (uuid.UUID, string) {
	t.Helper()
	poolID := uuid.New()
	cidr := "10.77." + strconv.Itoa(1+int(uuid.New().ID()%250)) + ".0/24"
	server := "10.77." + cidrOctet(cidr) + ".1"
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO address_pools(id, name, cidr, server_address, state)
		VALUES ($1, $2, $3, $4, 'active')`, poolID, "pool-"+poolID.String()[:8], cidr, server); err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	if _, err := s.DB.ExecContext(ctx, `
		UPDATE address_pools SET created_at = now() - interval '1 day' WHERE id = $1`, poolID); err != nil {
		t.Fatalf("backdate pool: %v", err)
	}
	t.Cleanup(func() {
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM ip_allocations WHERE pool_id = $1`, poolID)
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM address_pools WHERE id = $1`, poolID)
	})
	return poolID, "10.77." + cidrOctet(cidr) + "."
}

// cidrOctet 取出 "10.77.<x>.0/24" 中的第三段 <x>。
func cidrOctet(cidr string) string {
	return strings.Split(cidr, ".")[2]
}

func seedCertificateForTest(t *testing.T, s *Store, ctx context.Context) uuid.UUID {
	t.Helper()
	userID := uuid.New()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '池测试', 'x', 'user', 'long', 'active')`, userID, "pool-"+userID.String()[:8]); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	certID := uuid.New()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO certificates(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, $2, $3, 'other', $4, 'active', true)`, certID, userID, "pool-cert-"+certID.String()[:8], "td-"+certID.String()[:8]); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	t.Cleanup(func() {
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM ip_allocations WHERE certificate_id = $1`, certID)
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE certificate_id = $1`, certID)
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM certificates WHERE id = $1`, certID)
		_, _ = s.DB.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	})
	return certID
}

func seedAllocation(t *testing.T, s *Store, ctx context.Context, poolID, certificateID uuid.UUID, address string) {
	t.Helper()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO ip_allocations(id, pool_id, certificate_id, address, kind, state)
		VALUES (gen_random_uuid(), $1, $2, $3::inet, 'static', 'active')`, poolID, certificateID, address); err != nil {
		t.Fatalf("seed allocation: %v", err)
	}
}

func seedSession(t *testing.T, s *Store, ctx context.Context, epoch, connectionID, vpnIP string) {
	t.Helper()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO vpn_sessions(id, server_epoch, connection_id, common_name, vpn_ip, started_at, last_sampled_at, source, confidence)
		VALUES (gen_random_uuid(), $1, $2, $3, $4::inet, now(), now(), 'agent_snapshot', 'high')`,
		epoch, connectionID, "td-pool-test", vpnIP); err != nil {
		t.Fatalf("seed session: %v", err)
	}
}

func seedEndedSession(t *testing.T, s *Store, ctx context.Context, epoch, connectionID, vpnIP string) {
	t.Helper()
	if _, err := s.DB.ExecContext(ctx, `
		INSERT INTO vpn_sessions(id, server_epoch, connection_id, common_name, vpn_ip, started_at, ended_at, end_reason, last_sampled_at, source, confidence)
		VALUES (gen_random_uuid(), $1, $2, $3, $4::inet, now() - interval '1 hour', now(), 'test', now(), 'agent_snapshot', 'high')`,
		epoch, connectionID, "td-pool-test", vpnIP); err != nil {
		t.Fatalf("seed ended session: %v", err)
	}
}

func TestPoolUsageStatsCountsFixedAndOnlineDynamic(t *testing.T) {
	s, ctx := poolTestStore(t)
	poolID, prefix := seedPoolForTest(t, s, ctx)
	certA := seedCertificateForTest(t, s, ctx)
	certB := seedCertificateForTest(t, s, ctx)

	seedAllocation(t, s, ctx, poolID, certA, prefix+"10")
	seedAllocation(t, s, ctx, poolID, certB, prefix+"11")

	epoch := "pool-usage-" + uuid.NewString()[:8]
	t.Cleanup(func() { _, _ = s.DB.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE server_epoch = $1`, epoch) })
	seedSession(t, s, ctx, epoch, "1", prefix+"11") // 与固定分重复用：去重
	seedSession(t, s, ctx, epoch, "2", prefix+"12") // 新的在线动态占用
	seedSession(t, s, ctx, epoch, "3", prefix+"1")  // 服务器地址：不计入
	seedEndedSession(t, s, ctx, epoch, "4", prefix+"13")
	seedSession(t, s, ctx, epoch, "5", "10.99.0.1") // 池外地址：不计入

	usage, err := s.PoolUsageStats(ctx)
	if err != nil {
		t.Fatalf("PoolUsageStats: %v", err)
	}
	if usage.PoolID != poolID {
		t.Fatalf("pool_id = %s, want %s", usage.PoolID, poolID)
	}
	if usage.Total != 254 {
		t.Errorf("total = %d, want 254 (usable hosts of a /24)", usage.Total)
	}
	if usage.FixedUsed != 2 {
		t.Errorf("fixed_used = %d, want 2", usage.FixedUsed)
	}
	if usage.DynamicUsed != 1 {
		t.Errorf("dynamic_used = %d, want 1 (deduped against fixed and server)", usage.DynamicUsed)
	}
	if usage.Used != 3 {
		t.Errorf("used = %d, want 3", usage.Used)
	}
	if usage.Available != 250 {
		t.Errorf("available = %d, want 250 (254 - 3 used - 1 server)", usage.Available)
	}
	if math.Abs(usage.UsageRatio-3.0/253.0) > 1e-9 {
		t.Errorf("usage_ratio = %v, want %v", usage.UsageRatio, 3.0/253.0)
	}
}

func TestMigrateDefaultPoolSubnetMovesPoolAndReleasesOutsideAllocations(t *testing.T) {
	s, ctx := poolTestStore(t)
	poolID, prefix := seedPoolForTest(t, s, ctx)
	certInside := seedCertificateForTest(t, s, ctx)
	certOutside := seedCertificateForTest(t, s, ctx)

	// certOutside holds an address inside the OLD pool; certInside holds one
	// inside the NEW pool only.
	seedAllocation(t, s, ctx, poolID, certOutside, prefix+"10")
	newCIDR := "10.88.7.0/24"
	seedAllocation(t, s, ctx, poolID, certInside, "10.88.7.20")

	released, err := s.MigrateDefaultPoolSubnet(ctx, newCIDR, "10.88.7.1")
	if err != nil {
		t.Fatalf("MigrateDefaultPoolSubnet: %v", err)
	}
	if len(released) != 1 || released[0] != certOutside {
		t.Fatalf("released = %v, want [%s]", released, certOutside)
	}
	pool, err := s.FindDefaultPool(ctx)
	if err != nil {
		t.Fatalf("FindDefaultPool: %v", err)
	}
	if pool.CIDR != newCIDR || pool.ServerIP != "10.88.7.1" {
		t.Fatalf("pool = %q/%q, want %q/10.88.7.1", pool.CIDR, pool.ServerIP, newCIDR)
	}
	// The inside address stays active; the outside one is released.
	if _, ok, err := s.FindActiveIPAllocation(ctx, certInside); err != nil || !ok {
		t.Fatalf("inside allocation should remain active: ok=%v err=%v", ok, err)
	}
	if _, ok, err := s.FindActiveIPAllocation(ctx, certOutside); err != nil || ok {
		t.Fatalf("outside allocation should be released: ok=%v err=%v", ok, err)
	}

	// Idempotent: repeating the migration releases nothing further.
	released, err = s.MigrateDefaultPoolSubnet(ctx, newCIDR, "10.88.7.1")
	if err != nil {
		t.Fatalf("second MigrateDefaultPoolSubnet: %v", err)
	}
	if len(released) != 0 {
		t.Fatalf("second run released %v, want none", released)
	}
}

func TestPoolAvailableIPsExcludesReservedAllocatedAndLeased(t *testing.T) {
	s, ctx := poolTestStore(t)
	poolID, prefix := seedPoolForTest(t, s, ctx)
	cert := seedCertificateForTest(t, s, ctx)
	seedAllocation(t, s, ctx, poolID, cert, prefix+"5")

	epoch := "pool-avail-" + uuid.NewString()[:8]
	t.Cleanup(func() { _, _ = s.DB.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE server_epoch = $1`, epoch) })
	seedSession(t, s, ctx, epoch, "1", prefix+"6")

	pool, ips, err := s.PoolAvailableIPs(ctx)
	if err != nil {
		t.Fatalf("PoolAvailableIPs: %v", err)
	}
	if pool.ID != poolID {
		t.Fatalf("pool_id = %s, want %s", pool.ID, poolID)
	}
	// 254 个主机位（.1-.254）减去服务器 .1、已分配 .5、在线占用 .6。
	if len(ips) != 251 {
		t.Errorf("len(available) = %d, want 251", len(ips))
	}
	if len(ips) == 0 || ips[0] != prefix+"2" {
		t.Errorf("first available = %v, want %s2", ips, prefix)
	}
	if len(ips) > 3 && (ips[1] != prefix+"3" || ips[2] != prefix+"4" || ips[3] != prefix+"7") {
		t.Errorf("available order wrong around exclusions: %v %v %v %v", ips[1], ips[2], ips[3], ips[4])
	}
	for _, bad := range []string{prefix + "0", prefix + "1", prefix + "5", prefix + "6", prefix + "255"} {
		for _, ip := range ips {
			if ip == bad {
				t.Errorf("available list must not contain %s", bad)
			}
		}
	}
}

func TestValidateFixedIPRejectsServerLeaseAndForeignAllocation(t *testing.T) {
	s, ctx := poolTestStore(t)
	poolID, prefix := seedPoolForTest(t, s, ctx)
	cert := seedCertificateForTest(t, s, ctx)
	other := seedCertificateForTest(t, s, ctx)
	seedAllocation(t, s, ctx, poolID, cert, prefix+"31")

	epoch := "pool-validate-" + uuid.NewString()[:8]
	t.Cleanup(func() { _, _ = s.DB.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE server_epoch = $1`, epoch) })
	seedSession(t, s, ctx, epoch, "1", prefix+"20")

	if err := s.ValidateFixedIP(ctx, nil, prefix+"1"); err == nil {
		t.Error("server address should be rejected")
	}
	if err := s.ValidateFixedIP(ctx, &other, prefix+"20"); err == nil {
		t.Error("address leased by an online session should be rejected")
	}
	if err := s.ValidateFixedIP(ctx, nil, prefix+"30"); err != nil {
		t.Errorf("free address should pass: %v", err)
	}
	if err := s.ValidateFixedIP(ctx, &other, prefix+"31"); err == nil {
		t.Error("another certificate's allocation should be rejected")
	}
	if err := s.ValidateFixedIP(ctx, &cert, prefix+"31"); err != nil {
		t.Errorf("the certificate's own allocation should pass: %v", err)
	}
	if err := s.ValidateFixedIP(ctx, nil, prefix+"0"); err == nil {
		t.Error("network address should be rejected")
	}
	if err := s.ValidateFixedIP(ctx, nil, prefix+"255"); err == nil {
		t.Error("broadcast address should be rejected")
	}
	if err := s.ValidateFixedIP(ctx, nil, "10.78.0.5"); err == nil {
		t.Error("address outside the pool should be rejected")
	}
	if err := s.ValidateFixedIP(ctx, nil, "not-an-ip"); err == nil {
		t.Error("invalid address should be rejected")
	}
}

func TestReserveIPAllocationIdempotentAndConflictAware(t *testing.T) {
	s, ctx := poolTestStore(t)
	poolID, prefix := seedPoolForTest(t, s, ctx)
	certA := seedCertificateForTest(t, s, ctx)
	certB := seedCertificateForTest(t, s, ctx)

	epoch := "pool-reserve-" + uuid.NewString()[:8]
	t.Cleanup(func() { _, _ = s.DB.ExecContext(ctx, `DELETE FROM vpn_sessions WHERE server_epoch = $1`, epoch) })
	seedSession(t, s, ctx, epoch, "1", prefix+"20")

	addr, err := s.ReserveIPAllocation(ctx, certA, prefix+"40")
	if err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if addr != prefix+"40" {
		t.Fatalf("reserved address = %s, want %s40", addr, prefix)
	}
	// 同一证书重复保留（任务重试）：幂等返回，不产生第二行。
	if _, err := s.ReserveIPAllocation(ctx, certA, prefix+"40"); err != nil {
		t.Fatalf("re-reserve by owner: %v", err)
	}
	var count int
	if err := s.DB.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM ip_allocations
		WHERE pool_id = $1 AND address = $2::inet AND state IN ('reserved', 'active')`,
		poolID, prefix+"40").Scan(&count); err != nil {
		t.Fatalf("count allocations: %v", err)
	}
	if count != 1 {
		t.Errorf("active allocation count = %d, want 1", count)
	}
	if _, err := s.ReserveIPAllocation(ctx, certB, prefix+"40"); err == nil {
		t.Error("another certificate's allocation should be rejected")
	}
	if _, err := s.ReserveIPAllocation(ctx, certB, prefix+"1"); err == nil {
		t.Error("server address should be rejected")
	}
	if _, err := s.ReserveIPAllocation(ctx, certB, prefix+"20"); err == nil {
		t.Error("address leased by an online session should be rejected")
	}
}

// TestBroadcastAddr 不依赖数据库，任何环境都执行：验证 IPv4 前缀广播地址
// 的逐 octet 计算（历史实现会把 /24 的广播算成错误值）。
func TestBroadcastAddr(t *testing.T) {
	cases := []struct {
		cidr string
		want string
	}{
		{"10.8.0.0/24", "10.8.0.255"},
		{"10.77.43.0/24", "10.77.43.255"},
		{"192.168.10.128/25", "192.168.10.255"},
		{"172.16.0.0/20", "172.16.15.255"},
		{"10.0.0.0/8", "10.255.255.255"},
		{"192.0.2.0/30", "192.0.2.3"},
		{"10.1.2.3/32", "10.1.2.3"},
	}
	for _, tc := range cases {
		prefix, err := netip.ParsePrefix(tc.cidr)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.cidr, err)
		}
		got := broadcastAddr(prefix).String()
		if got != tc.want {
			t.Errorf("broadcastAddr(%s) = %s, want %s", tc.cidr, got, tc.want)
		}
	}
}

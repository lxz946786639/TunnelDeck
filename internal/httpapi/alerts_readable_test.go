package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/config"
	"ovpn-admin/internal/operations"
	"ovpn-admin/internal/store"
)

// TestAlertsEndpointReadableFieldsWithDB verifies that GET /api/v1/alerts
// returns human-readable title/summary and a business action entry for the
// alert types the alerter generates (pool_low, global_push_conflict) as well
// as for the certificate expiry alert written by the ExpiryWorker. It runs
// against a live database and skips when none is available.
func TestAlertsEndpointReadableFieldsWithDB(t *testing.T) {
	dbURL := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dbURL)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	db := st.DB

	seed := "alerts-api-" + uuid.NewString()[:8]
	poolID := uuid.New()
	poolName := "pool-" + seed
	cidr := "10.1." + strconv.Itoa(1+int(uuid.New().ID()%250)) + ".0/24"
	certCN := "td-" + seed
	userID := uuid.New()
	deviceID := uuid.New()
	revID := uuid.New()
	if _, err := db.ExecContext(ctx, `
		INSERT INTO address_pools(id, name, cidr, server_address, state)
		VALUES ($1, $2, $3, $4, 'active')`, poolID, poolName, cidr, "10.0.0.1"); err != nil {
		t.Fatalf("seed pool: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO users(id, username, display_name, password_hash, role, account_type, state)
		VALUES ($1, $2, '告警测试', 'x', 'user', 'long', 'active')`, userID, "seed-"+seed); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO devices(id, user_id, name, platform, current_cn, state, config_ready)
		VALUES ($1, $2, $3, 'other', $4, 'active', true)`, deviceID, userID, "dev-"+seed, certCN); err != nil {
		t.Fatalf("seed device: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO certificates(id, device_id, common_name, serial, state, not_after)
		VALUES (gen_random_uuid(), $1, $2, $3, 'valid', now() + interval '10 days')`, deviceID, certCN, "SN-"+seed); err != nil {
		t.Fatalf("seed certificate: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO routing_policy_revisions(id, device_id, version, mode, route_cidrs, dns_servers, source, canonical_digest, result)
		VALUES ($1, $2, 1, 'split_tunnel', '["0.0.0.0/0"]'::jsonb, '["223.5.5.5"]'::jsonb, 'admin_custom', $3, 'applied')`, revID, deviceID, "digest-"+seed); err != nil {
		t.Fatalf("seed policy revision: %v", err)
	}
	if _, err := db.ExecContext(ctx, `
		UPDATE devices SET active_routing_policy_revision_id = $1 WHERE id = $2`, revID, deviceID); err != nil {
		t.Fatalf("link policy revision: %v", err)
	}
	t.Cleanup(func() {
		if _, err := db.ExecContext(ctx, `DELETE FROM alerts WHERE fingerprint LIKE '%`+seed+`%'`); err != nil {
			t.Logf("cleanup alerts: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM auth_sessions WHERE user_id IN (SELECT id FROM users WHERE username = 'alerts-api-test')`); err != nil {
			t.Logf("cleanup admin sessions: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE username = 'alerts-api-test'`); err != nil {
			t.Logf("cleanup admin user: %v", err)
		}
		// routing_policy_revisions references devices, so detach the device
		// from its revision and delete the revision before the device.
		if _, err := db.ExecContext(ctx, `UPDATE devices SET active_routing_policy_revision_id = NULL WHERE id = $1`, deviceID); err != nil {
			t.Logf("unlink policy revision: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM certificates WHERE device_id = $1`, deviceID); err != nil {
			t.Logf("cleanup certificates: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM routing_policy_revisions WHERE id = $1`, revID); err != nil {
			t.Logf("cleanup policy revision: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM devices WHERE id = $1`, deviceID); err != nil {
			t.Logf("cleanup device: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID); err != nil {
			t.Logf("cleanup user: %v", err)
		}
		if _, err := db.ExecContext(ctx, `DELETE FROM address_pools WHERE id = $1`, poolID); err != nil {
			t.Logf("cleanup pool: %v", err)
		}
		_ = st.Close()
	})

	// Generate the three alert families the alerter owns.
	worker := &operations.ExpiryWorker{Store: st, Warning: 30}
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("expiry worker: %v", err)
	}
	if _, _, err := st.UpsertAlert(ctx, "pool_low", "warning", "pool:"+poolID.String(), "pool", &poolID,
		"地址池可用 IP 不足", "地址池「"+poolName+"」使用率已达 81%（4/4），建议扩容或清理。",
		map[string]any{"label": "前往网络管理", "to": "/admin/network"},
		map[string]any{"pool": poolName, "ratio": 0.81},
	); err != nil {
		t.Fatalf("upsert pool alert: %v", err)
	}
	if _, _, err := st.UpsertAlert(ctx, "global_push_conflict", "info", "global-push", "system", nil,
		"分流策略与全局默认可能不一致", "检测到 1 台设备使用分流（split tunnel），全局默认路由变更后可能产生偏差，请核对。",
		map[string]any{"label": "前往设备与证书", "to": "/admin/devices"},
		map[string]any{"count": 1},
	); err != nil {
		t.Fatalf("upsert conflict alert: %v", err)
	}

	// Admin login so the protected endpoint can be called.
	cfg := config.Config{
		CookieName:      "tunneldeck_session",
		CSRFHeader:      "X-CSRF-Token",
		SessionIdle:     30000000000,
		SessionAbsolute: 3600000000000,
		LoginLimit:      5,
		LoginLock:       60000000000,
		CookieSecure:    false,
		CSRFSecret:      "test-alerts-secret",
	}
	s := NewServer(cfg, st, agentclient.Client{})
	handler := s.Handler()
	pass := "AlertsTest!227"
	hash, err := s.Auth.HashPassword(pass)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	_, _ = db.ExecContext(ctx, `INSERT INTO users(id, username, password_hash, display_name, role, account_type, state, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, 'alerts-api-test', 'admin', 'long', 'active', now(), now())
		ON CONFLICT (username) DO UPDATE SET password_hash = EXCLUDED.password_hash, state = 'active'`, "alerts-api-test", hash)
	loginBody := `{"username":"alerts-api-test","password":"` + pass + `"}`
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginBody))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	var loginResp struct {
		CSRFToken string `json:"csrf_token"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	cookie := sessionCookieFromRecorder(t, loginRec, cfg.CookieName)

	// Query each alert family separately by its unique fingerprint so the
	// assertions are independent of other alerts (global-push is a shared
	// fingerprint that other tests may resolve concurrently).
	type alertItem struct {
		Code        string `json:"code"`
		Fingerprint string `json:"fingerprint"`
		State       string `json:"state"`
		Title       string `json:"title"`
		Summary     string `json:"summary"`
		Action      struct {
			Label string `json:"label"`
			To    string `json:"to"`
		} `json:"action"`
	}
	byFP := make(map[string]alertItem, 3)
	for _, fp := range []string{"pool:" + poolID.String(), "global-push", "cert-expiring:" + certCN} {
		listReq := httptest.NewRequest(http.MethodGet, "/api/v1/alerts?state=open&limit=200", nil)
		listReq.AddCookie(cookie)
		listRec := httptest.NewRecorder()
		handler.ServeHTTP(listRec, listReq)
		if listRec.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/alerts failed: %d %s", listRec.Code, listRec.Body.String())
		}
		var resp struct {
			Items []alertItem `json:"items"`
		}
		if err := json.Unmarshal(listRec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode alerts: %v", err)
		}
		for _, item := range resp.Items {
			if item.Fingerprint == fp {
				byFP[fp] = item
			}
		}
	}
	cases := []struct {
		fp        string
		wantTitle string
		wantLabel string
		wantTo    string
	}{
		{"pool:" + poolID.String(), "地址池可用 IP 不足", "前往网络管理", "/admin/network"},
		{"global-push", "分流策略与全局默认可能不一致", "前往设备与证书", "/admin/devices"},
		{"cert-expiring:" + certCN, "证书即将到期", "前往设备与证书", "/admin/devices?cert=1"},
	}
	for _, tc := range cases {
		got, ok := byFP[tc.fp]
		if !ok {
			t.Errorf("fingerprint %s not present in response", tc.fp)
			continue
		}
		if got.State != "open" {
			t.Errorf("%s state = %q, want open", tc.fp, got.State)
		}
		if got.Title != tc.wantTitle {
			t.Errorf("%s title = %q, want %q", tc.fp, got.Title, tc.wantTitle)
		}
		if got.Summary == "" {
			t.Errorf("%s summary is empty, want a human-readable summary", tc.fp)
		}
		if got.Action.Label != tc.wantLabel || got.Action.To != tc.wantTo {
			t.Errorf("%s action = %q -> %q, want %q -> %q", tc.fp, got.Action.Label, got.Action.To, tc.wantLabel, tc.wantTo)
		}
	}
}

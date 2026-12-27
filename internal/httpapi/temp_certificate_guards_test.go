package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
)

func TestTempCertificateSettingsMethodAndRoleGuards(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.tempCertificateSettings, http.MethodDelete, "/api/v1/system/temp-certificate-settings", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for DELETE, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.tempCertificateSettings, http.MethodGet, "/api/v1/system/temp-certificate-settings", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET, got %d: %s", rec.Code, rec.Body.String())
	}
	// Valid input passes validation and only fails when the test Store tries to
	// load system settings from its intentionally unreachable database.
	rec = callHandler(t, s, s.tempCertificateSettings, http.MethodPut, "/api/v1/system/temp-certificate-settings", `{"temp_cert_enabled":true,"temp_cert_allowed_routes":["10.8.0.0/24"],"temp_cert_validity_hours":12,"temp_cert_limit_per_user":2}`)
	if rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != "TEMP_CERT_SETTINGS_INVALID" || !strings.Contains(decodeError(t, rec).Message, "connect") {
		t.Fatalf("expected validated PUT to fail only at DB, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMyQuickCertificateRequestsMethodGuard(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.myQuickCertificateRequests, http.MethodGet, "/api/v1/me/quick-certificate-requests", "")
	if rec.Code != http.StatusMethodNotAllowed || decodeError(t, rec).Code != "METHOD_NOT_ALLOWED" {
		t.Fatalf("expected 405 METHOD_NOT_ALLOWED, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMyCertificateAssetRenewRejectsValidityDays(t *testing.T) {
	s := newTestServer(t)
	id := uuid.NewString()
	for _, body := range []string{`{"validity_days":7}`, `{"validity_days":0}`} {
		rec := callHandlerAsUser(t, s, s.myCertificateAssetRenew, uuid.New(), http.MethodPost, "/api/v1/me/certificates/"+id+"/renew", body)
		if rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != "TEMP_CERT_VALIDITY_IMMUTABLE" {
			t.Fatalf("body=%s expected 400 TEMP_CERT_VALIDITY_IMMUTABLE, got %d: %s", body, rec.Code, rec.Body.String())
		}
	}
}

func TestMySystemSettingsExposesTemporaryCertificateConfig(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.mySystemSettings, http.MethodGet, "/api/v1/me/system-settings", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	want := map[string]any{
		"temp_cert_enabled":        true,
		"temp_cert_allowed_routes": []any{},
		"temp_cert_validity_hours": float64(24),
		"temp_cert_limit_per_user": float64(1),
	}
	var resp struct {
		Settings map[string]any `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for key, value := range want {
		if got, ok := resp.Settings[key]; !ok || gotString(got) != gotString(value) {
			t.Errorf("settings[%s] = %v, want %v", key, got, value)
		}
	}
}

func gotString(v any) string {
	return fmt.Sprintf("%v", v)
}

func TestTempCertificatePortalGuardsWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "临时证书用户", domain.RoleUser, domain.AccountActive)
	certID := uuid.New()
	cn := "td-temp-" + certID.String()[:8]
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificates(id, user_id, name, platform, current_cn, certificate_type, state, config_ready, created_at)
		VALUES ($1, $2, $3, 'Linux', $4, 'temp', 'active', true, now())`, certID, userID, cn, cn); err != nil {
		t.Fatalf("insert temp certificate: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificates WHERE id=$1", certID)
	})
	// The renew guard resolves the latest issued version first; a real temp
	// certificate always has one, so seed a valid version to reach the
	// not-expired conflict instead of a 404.
	versionID := uuid.New()
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificate_versions(id, certificate_id, common_name, serial, fingerprint, state, not_after, issued_at, config_ready, metadata)
		VALUES ($1, $2, $3, $4, '', 'valid', now() + interval '12 hours', now(), true, '{}'::jsonb)`, versionID, certID, cn, "SN-"+certID.String()[:8]); err != nil {
		t.Fatalf("insert temp certificate version: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificate_versions WHERE certificate_id=$1", certID)
	})

	cases := []struct {
		name    string
		handler http.HandlerFunc
		method  string
		path    string
		body    string
	}{
		{"rename", s.myCertificateAssetRename, http.MethodPost, "/api/v1/me/certificates/" + certID.String() + "/rename", `{"name":"hacked-name"}`},
		{"vpn_password", s.myCertificateVpnCredential, http.MethodPost, "/api/v1/me/certificates/" + certID.String() + "/vpn-credential/password", `{"password":"NewPassword123!"}`},
		{"reissue", s.myCertificateRequests, http.MethodPost, "/api/v1/me/certificate-requests", `{"kind":"reissue","certificate_id":"` + certID.String() + `","certificate_name":"reissue-hack","platform":"Linux","reason":"hack"}`},
		{"renew_active", s.myCertificateAssetRenew, http.MethodPost, "/api/v1/me/certificates/" + certID.String() + "/renew", `{}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := callHandlerAsUser(t, s, tc.handler, userID, tc.method, tc.path, tc.body)
			want := "CERTIFICATE_TYPE_IMMUTABLE"
			if tc.name == "renew_active" {
				want = "TEMP_CERT_NOT_EXPIRED"
			}
			if rec.Code != http.StatusConflict || decodeError(t, rec).Code != want {
				t.Fatalf("%s: got %d %s, want 409 %s (body=%s)", tc.name, rec.Code, decodeError(t, rec).Code, want, rec.Body.String())
			}
		})
	}
	// Read-only policy access is allowed for temporary certificates so the
	// admin detail drawer can show their fixed routing policy.
	rec := callHandlerAsAdmin(t, s, s.certificateRoutingPolicy, http.MethodGet, "/api/v1/certificates/"+certID.String()+"/routing-policy", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("temp routing policy read: got %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
}

func callHandlerAsAdmin(t *testing.T, s *Server, handler http.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	adminID := uuid.New()
	session := auth.Session{
		ID:        uuid.New(),
		User:      domain.User{ID: adminID, Username: "admin", Role: domain.RoleAdmin},
		Token:     "test-token",
		CSRFToken: "test-csrf",
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withRequestContext(session))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestTempCertificateCredentialCanBeViewedRepeatedlyWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "临时证书凭据用户", domain.RoleUser, domain.AccountActive)
	certID := uuid.New()
	cn := domain.TempCertificateCommonName("temp-user", "Ab12Cd")
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificates(id, user_id, name, platform, current_cn, certificate_type, state, config_ready, created_at)
		VALUES ($1, $2, $3, 'Linux', $4, 'temp', 'active', true, now())`, certID, userID, cn, cn); err != nil {
		t.Fatalf("insert temp certificate: %v", err)
	}
	requestID := uuid.New()
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificate_requests WHERE id=$1", requestID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificate_vpn_credentials WHERE certificate_id=$1", certID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificates WHERE id=$1", certID)
	})

	const tempPassword = "TempPass123!"
	encrypted, err := s.Auth.EncryptVpnSecret(tempPassword)
	if err != nil {
		t.Fatalf("encrypt temp password: %v", err)
	}
	hash, err := s.Auth.HashPassword(tempPassword)
	if err != nil {
		t.Fatalf("hash temp password: %v", err)
	}
	if _, err := st.SetVpnCredentialInitial(ctx, certID, cn, hash, encrypted, "auto"); err != nil {
		t.Fatalf("seed temp credential: %v", err)
	}
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificate_requests(id, user_id, certificate_id, kind, certificate_type, certificate_name, platform, reason, state, created_at)
		VALUES ($1, $2, $3, 'quick_temp', 'temp', $4, 'Linux', '临时证书免审批快速申请', 'approved', now())`, requestID, userID, certID, cn); err != nil {
		t.Fatalf("insert quick temp request: %v", err)
	}

	portalPath := "/api/v1/me/certificates/" + certID.String() + "/vpn-credential/initial-password"
	for attempt := 1; attempt <= 2; attempt++ {
		rec := callHandlerAsUser(t, s, s.myCertificateVpnCredential, userID, http.MethodGet, portalPath, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("portal view %d: status=%d body=%s", attempt, rec.Code, rec.Body.String())
		}
		var resp struct {
			CertificateID uuid.UUID `json:"certificate_id"`
			VpnUsername   string    `json:"vpn_username"`
			Password      string    `json:"password"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode portal credential %d: %v", attempt, err)
		}
		if resp.CertificateID != certID || resp.VpnUsername != cn || resp.Password != tempPassword {
			t.Fatalf("portal view %d returned unexpected credential: %+v", attempt, resp)
		}
	}
	var revealed bool
	if err := st.DB.QueryRowContext(ctx, `SELECT password_revealed_at IS NOT NULL FROM certificate_requests WHERE id=$1`, requestID).Scan(&revealed); err != nil {
		t.Fatalf("read request revealed flag: %v", err)
	}
	if !revealed {
		t.Fatal("temporary certificate credential view must acknowledge the request delivery")
	}

	adminPath := "/api/v1/certificates/" + certID.String() + "/vpn-credential/initial-password"
	for attempt := 1; attempt <= 2; attempt++ {
		rec := callHandlerAsAdmin(t, s, s.certificateVpnCredentialAction, http.MethodGet, adminPath, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("admin view %d: status=%d body=%s", attempt, rec.Code, rec.Body.String())
		}
		var resp struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode admin credential %d: %v", attempt, err)
		}
		if resp.Username != cn || resp.Password != tempPassword {
			t.Fatalf("admin view %d returned unexpected credential: %+v", attempt, resp)
		}
	}
}

func TestAdminCertificateRequestApprovalGuardsWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	ctx := context.Background()
	userID := insertUser(t, st, "临时证书用户", domain.RoleUser, domain.AccountActive)
	certID := uuid.New()
	cn := "td-temp-" + certID.String()[:8]
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificates(id, user_id, name, platform, current_cn, certificate_type, state, config_ready, created_at)
		VALUES ($1, $2, $3, 'Linux', $4, 'temp', 'active', true, now())`, certID, userID, cn, cn); err != nil {
		t.Fatalf("insert temp certificate: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificates WHERE id=$1", certID)
	})

	reqID := uuid.New()
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificate_requests(id, user_id, certificate_id, kind, certificate_type, certificate_name, platform, reason, state, created_at)
		VALUES ($1, $2, $3, 'reissue', 'normal', 'reissue-hack', 'Linux', 'hack', 'pending', now())`, reqID, userID, certID); err != nil {
		t.Fatalf("insert reissue request: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificate_requests WHERE id=$1", reqID)
	})

	for _, action := range []string{"approve", "reject"} {
		t.Run(action, func(t *testing.T) {
			rec := callHandlerAsAdmin(t, s, s.certificateRequestAction, http.MethodPost,
				"/api/v1/certificate-requests/"+reqID.String()+"/"+action, `{"review_note":"temp guard check"}`)
			if rec.Code != http.StatusConflict || decodeError(t, rec).Code != "CERTIFICATE_TYPE_IMMUTABLE" {
				t.Fatalf("%s: got %d %s, want 409 CERTIFICATE_TYPE_IMMUTABLE (body=%s)", action, rec.Code, decodeError(t, rec).Code, rec.Body.String())
			}
		})
	}

	// A normal request with a valid approval body must parse the body once
	// without EOF; it only fails later because the test store has no Agent.
	normalReqID := uuid.New()
	if _, err := st.DB.ExecContext(ctx, `INSERT INTO certificate_requests(id, user_id, kind, certificate_type, certificate_name, platform, reason, state, created_at)
		VALUES ($1, $2, 'new_certificate', 'normal', 'normal-cert', 'Linux', 'work', 'pending', now())`, normalReqID, userID); err != nil {
		t.Fatalf("insert normal request: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM certificate_requests WHERE id=$1", normalReqID)
	})
	rec := callHandlerAsAdmin(t, s, s.certificateRequestAction, http.MethodPost,
		"/api/v1/certificate-requests/"+normalReqID.String()+"/approve", `{"review_note":"looks good"}`)
	if rec.Code == http.StatusBadRequest && decodeError(t, rec).Code == "INVALID_JSON" {
		t.Fatalf("approve hit JSON EOF regression: %s", rec.Body.String())
	}
}

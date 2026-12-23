package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSystemSettingsGetRequiresSession(t *testing.T) {
	s := newTestServer(t)
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/system/settings", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
		t.Fatalf("expected 401/403 without session, got %d", rec.Code)
	}
}

func TestSystemSettingsGetReturnsDefaultsWhenUnprimed(t *testing.T) {
	s := newTestServer(t)
	// A zero-value store falls back to built-in defaults, so the endpoint is
	// usable (without a database) and reports the same defaults the UI shows.
	rec := callHandler(t, s, s.systemSettings, http.MethodGet, "/api/v1/system/settings", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Settings struct {
			CertificateAssetLimitPerUser int `json:"certificate_limit_per_user"`
			AccountExpiryWarnDays        int `json:"account_expiry_warn_days"`
			PasswordMinLength            int `json:"password_min_length"`
			SessionAbsoluteMinutes       int `json:"session_absolute_minutes"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if resp.Settings.CertificateAssetLimitPerUser != 3 || resp.Settings.PasswordMinLength != 6 || resp.Settings.SessionAbsoluteMinutes != 720 || resp.Settings.AccountExpiryWarnDays != 3 {
		t.Fatalf("unexpected defaults: %+v", resp.Settings)
	}
}

func TestSystemSettingsPutRejectsUnknownFields(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.systemSettings, http.MethodPut, "/api/v1/system/settings", `{"certificate_limit_per_user":3,"hacker":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_JSON" {
		t.Fatalf("expected INVALID_JSON, got %s", code)
	}
}

func TestSystemSettingsPutRejectsInvalidValues(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.systemSettings, http.MethodPut, "/api/v1/system/settings", `{"default_account_type":"forever"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "SYSTEM_SETTINGS_INVALID" {
		t.Fatalf("expected SYSTEM_SETTINGS_INVALID, got %s", code)
	}
}

func TestSystemSettingsRejectsWrongMethod(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.systemSettings, http.MethodDelete, "/api/v1/system/settings", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}

func TestMySystemSettingsIsUserReadable(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.mySystemSettings, http.MethodGet, "/api/v1/me/system-settings", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Settings struct {
			PasswordMinLength int `json:"password_min_length"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Settings.PasswordMinLength != 6 {
		t.Fatalf("unexpected password_min_length: %+v", resp.Settings)
	}
}

func TestSystemSettingsCookieAgeFromSettings(t *testing.T) {
	s := newTestServer(t)
	if got := s.systemSettingsCookieAge(); got != 720*60 {
		t.Fatalf("cookie age = %d, want %d", got, 720*60)
	}
}

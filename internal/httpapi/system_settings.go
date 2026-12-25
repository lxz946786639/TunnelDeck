package httpapi

import (
	"net/http"
	"time"

	"tunneldeck-openvpn/internal/store"
)

// mySystemSettings exposes only the settings a portal user needs for input
// validation (password minimum length). The full policy stays admin-only.
func (s *Server) mySystemSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	settings := s.Store.SystemSettingsValue()
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": map[string]any{
			"password_min_length":        settings.PasswordMinLength,
			"certificate_limit_per_user": settings.CertificateAssetLimitPerUser,
			"temp_cert_enabled":          settings.TempCertEnabled,
			"temp_cert_allowed_routes":   settings.TempCertAllowedRoutes,
			"temp_cert_validity_hours":   settings.TempCertValidityHours,
			"temp_cert_limit_per_user":   settings.TempCertLimitPerUser,
		},
	})
}

// tempCertificateSettings reads and updates only the temporary certificate
// configuration from the admin certificate management page.
func (s *Server) tempCertificateSettings(w http.ResponseWriter, r *http.Request) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		value := s.Store.SystemSettingsValue()
		if value.UpdatedAt.IsZero() {
			if loaded, err := s.Store.GetSystemSettings(r.Context()); err == nil {
				value = loaded
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"settings": map[string]any{
			"temp_cert_enabled":        value.TempCertEnabled,
			"temp_cert_allowed_routes": value.TempCertAllowedRoutes,
			"temp_cert_validity_hours": value.TempCertValidityHours,
			"temp_cert_limit_per_user": value.TempCertLimitPerUser,
		}})
	case http.MethodPut:
		var input struct {
			TempCertEnabled        bool     `json:"temp_cert_enabled"`
			TempCertAllowedRoutes  []string `json:"temp_cert_allowed_routes"`
			TempCertValidityHours  int      `json:"temp_cert_validity_hours"`
			TempCertLimitPerUser   int      `json:"temp_cert_limit_per_user"`
		}
		if !decodeJSON(w, r, &input) {
			return
		}
		oldValue := s.Store.SystemSettingsValue()
		saved, err := s.Store.SaveTempCertificateSettings(r.Context(), input.TempCertEnabled, input.TempCertAllowedRoutes, input.TempCertValidityHours, input.TempCertLimitPerUser, &session.User.ID)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "TEMP_CERT_SETTINGS_INVALID", err.Error(), nil)
			return
		}
		diff := map[string]any{
			"temp_cert_enabled":        map[string]any{"old": oldValue.TempCertEnabled, "new": saved.TempCertEnabled},
			"temp_cert_allowed_routes": map[string]any{"old": oldValue.TempCertAllowedRoutes, "new": saved.TempCertAllowedRoutes},
			"temp_cert_validity_hours": map[string]any{"old": oldValue.TempCertValidityHours, "new": saved.TempCertValidityHours},
			"temp_cert_limit_per_user": map[string]any{"old": oldValue.TempCertLimitPerUser, "new": saved.TempCertLimitPerUser},
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "system.temp_certificate_settings_updated", "system", nil, requestIDFromContext(r.Context()), "api", "succeeded", diff)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": map[string]any{
			"temp_cert_enabled":        saved.TempCertEnabled,
			"temp_cert_allowed_routes": saved.TempCertAllowedRoutes,
			"temp_cert_validity_hours": saved.TempCertValidityHours,
			"temp_cert_limit_per_user": saved.TempCertLimitPerUser,
		}})
	default:
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
	}
}

func (s *Server) systemSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		value := s.Store.SystemSettingsValue()
		if value.UpdatedAt.IsZero() {
			// The API primes the cache at startup; a failed reload here is
			// non-fatal because the built-in defaults are always usable.
			if loaded, err := s.Store.GetSystemSettings(r.Context()); err == nil {
				value = loaded
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"settings": value})
	case http.MethodPut:
		var input store.SystemSettings
		if !decodeJSON(w, r, &input) {
			return
		}
		session, _ := sessionFromContext(r.Context())
		oldValue := s.Store.SystemSettingsValue()
		saved, err := s.Store.SaveSystemSettings(r.Context(), input, &session.User.ID)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "SYSTEM_SETTINGS_INVALID", err.Error(), nil)
			return
		}
		diff := store.SystemSettingsDiff(oldValue, saved)
		if len(diff) == 0 {
			diff = map[string]any{"changed": false}
		} else {
			diff["changed"] = true
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "system.settings_updated", "system", nil, requestIDFromContext(r.Context()), "api", "succeeded", diff)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": saved})
	default:
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
	}
}

// systemSettingsCookieAge returns the current database-backed absolute session
// lifetime. Falling back to the zero value preserves the previous hard-coded
// configuration only for tests that intentionally use an in-memory Store.
func (s *Server) systemSettingsCookieAge() int {
	settings := s.Store.SystemSettingsValue()
	if settings.SessionAbsoluteMinutes <= 0 {
		return 0
	}
	return int(time.Duration(settings.SessionAbsoluteMinutes) * time.Minute / time.Second)
}

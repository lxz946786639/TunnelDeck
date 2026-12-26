package httpapi

import (
	"net/http"
)

// validateEndpointMonitorInput enforces the console/API bounds shared with
// migration 036's CHECK constraints. Keeping validation here (before any DB
// access) lets the rules be unit-tested without a database.
func validateEndpointMonitorInput(enabled *bool, intervalSeconds, windowDays int) string {
	if enabled == nil {
		return "缺少 enabled 字段"
	}
	if intervalSeconds < 30 || intervalSeconds > 3600 {
		return "探测间隔必须在 30-3600 秒之间"
	}
	if windowDays < 1 || windowDays > 30 {
		return "统计窗口必须在 1-30 天之间"
	}
	return ""
}

// clientEndpointMonitorGet returns the monitor settings together with the
// aggregated statistics inside the configured window.
func (s *Server) clientEndpointMonitorGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	settings, err := s.Store.GetEndpointMonitorSettings(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "ENDPOINT_MONITOR_READ_FAILED", "可用性监控设置读取失败", nil)
		return
	}
	stats, err := s.Store.GetEndpointMonitorStats(r.Context(), settings.WindowDays)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "ENDPOINT_MONITOR_READ_FAILED", "可用性监控数据读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings, "stats": stats})
}

// myEndpointMonitor exposes the monitor state to portal users. The portal
// availability card renders only while the admin has monitoring enabled, so
// a disabled monitor short-circuits without touching the checks table. Any
// authenticated session may read it (mirrors /me/sessions: withSession
// enforces login, no role gate), letting admins preview the portal too.
func (s *Server) myEndpointMonitor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	settings, err := s.Store.GetEndpointMonitorSettings(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "ENDPOINT_MONITOR_READ_FAILED", "可用性监控设置读取失败", nil)
		return
	}
	if !settings.Enabled {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":     false,
			"window_days": settings.WindowDays,
			"stats":       nil,
		})
		return
	}
	stats, err := s.Store.GetEndpointMonitorStats(r.Context(), settings.WindowDays)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "ENDPOINT_MONITOR_READ_FAILED", "可用性监控数据读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":     true,
		"window_days": settings.WindowDays,
		"stats":       stats,
	})
}

// clientEndpointMonitorUpdate upserts the singleton monitor settings.
// Interval/window changes take effect on the worker's next tick.
func (s *Server) clientEndpointMonitorUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		Enabled         *bool `json:"enabled"`
		IntervalSeconds int   `json:"interval_seconds"`
		WindowDays      int   `json:"window_days"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if message := validateEndpointMonitorInput(input.Enabled, input.IntervalSeconds, input.WindowDays); message != "" {
		writeError(w, r, http.StatusBadRequest, "INVALID_ENDPOINT_MONITOR", message, nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	if err := s.Store.SaveEndpointMonitorSettings(r.Context(), *input.Enabled, input.IntervalSeconds, input.WindowDays, &session.User.ID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "ENDPOINT_MONITOR_WRITE_FAILED", "可用性监控设置保存失败", nil)
		return
	}
	settings, err := s.Store.GetEndpointMonitorSettings(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "ENDPOINT_MONITOR_READ_FAILED", "可用性监控设置读取失败", nil)
		return
	}
	s.audit(r, &session.User.ID, "client_endpoint.monitor_update", "system", nil, "succeeded",
		map[string]any{"enabled": settings.Enabled, "interval_seconds": settings.IntervalSeconds, "window_days": settings.WindowDays})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": settings})
}

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

func (s *Server) trafficSeries(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	window := strings.TrimSpace(r.URL.Query().Get("window"))
	if window == "" {
		window = "day"
	}
	points, err := s.Store.TrafficSeries(r.Context(), window)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "TRAFFIC_WINDOW_INVALID", "流量统计窗口无效", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"window": window, "items": points, "unit": trafficSeriesUnit(window)})
}

func trafficSeriesUnit(window string) string {
	switch window {
	case "week":
		return "day"
	case "month":
		return "week"
	default:
		return "hour"
	}
}

func (s *Server) trafficRanks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	window := strings.TrimSpace(r.URL.Query().Get("window"))
	if window == "" {
		window = "day"
	}
	limit := queryLimit(r)
	if limit > 20 {
		limit = 20
	}
	items, err := s.Store.TrafficRanks(r.Context(), window, limit)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "TRAFFIC_WINDOW_INVALID", "流量统计窗口无效", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"window": window, "items": items, "next_cursor": nil})
}

// myDeviceCertificates returns the active certificate metadata for one owned
// device. Private keys, fingerprints and PKI paths are never returned.
func (s *Server) myDeviceCertificates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/me/devices/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || parts[1] != "certificates" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "设备标识无效", nil)
		return
	}
	device, err := s.Store.FindOwnedDevice(r.Context(), session.User.ID, id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在或不属于当前账号", nil)
		return
	}
	certificates, err := s.Store.DeviceCertificates(r.Context(), session.User.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_LIST_FAILED", "证书状态读取失败", nil)
		return
	}
	items := make([]map[string]any, 0)
	for _, certificate := range certificates {
		if certificate.DeviceID != device.ID {
			continue
		}
		items = append(items, map[string]any{
			"id": certificate.ID, "state": certificate.State,
			"serial": certificate.Serial, "not_before": certificate.NotBefore,
			"not_after": certificate.NotAfter, "config_ready": certificate.ConfigReady,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

// myDeviceRename changes only the device display name after ownership and
// length checks. It does not alter CN, policy, certificate or IP state.
func (s *Server) myDeviceRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/me/devices/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || parts[1] != "rename" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "设备标识无效", nil)
		return
	}
	var input struct {
		Name string `json:"name"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len([]rune(name)) > 64 {
		writeError(w, r, http.StatusBadRequest, "DEVICE_NAME_INVALID", "设备名称须为 1–64 个字符", nil)
		return
	}
	if _, err := s.Store.FindOwnedDevice(r.Context(), session.User.ID, id); err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在或不属于当前账号", nil)
		return
	}
	if err := s.Store.RenameOwnedDevice(r.Context(), session.User.ID, id, name); err != nil {
		writeError(w, r, http.StatusInternalServerError, "DEVICE_RENAME_FAILED", "设备名称更新失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.rename", "device", &id, requestIDFromContext(r.Context()), "portal", "succeeded", map[string]any{"name": name})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func queryLimitPositive(r *http.Request, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	if err != nil || value <= 0 {
		value = fallback
	}
	if value > 200 {
		value = 200
	}
	return value
}

func decodeJSONStrict(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "请求 JSON 无效", nil)
		return false
	}
	return true
}

func decodeOptionalJSONStrict(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.Body == nil {
		return true
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "请求 JSON 无效", nil)
		return false
	}
	return true
}

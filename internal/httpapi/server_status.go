package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/serverconf"
	"tunneldeck-openvpn/internal/store"
)

// serverStatus reports the OpenVPN service state for the service information
// card. The agent collects the management snapshot (online/version/sessions),
// the PID file published by the openvpn supervisor and the tunnel network from
// server.conf; the API merges the device name and virtual address parsed from
// the same mounted file so the endpoint does not depend on the agent's mounts.
func (s *Server) serverStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	payload, err := s.Agent.ReadServiceStatus(r.Context(), requestIDFromContext(r.Context()))
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "SERVER_STATUS_FAILED", "服务状态读取失败", map[string]any{"detail": err.Error()})
		return
	}
	status := normalizeServiceStatus(payload)
	if status["device"] == nil || status["virtual_address"] == nil {
		if values, parseErr := serverconf.ParseWithNetwork(s.Config.ServerConfPath); parseErr == nil {
			if status["device"] == nil {
				if dev, ok := values["dev"].(string); ok && dev != "" {
					status["device"] = dev
				}
			}
			if status["virtual_address"] == nil {
				if network, ok := values["server"].(string); ok && network != "" {
					status["virtual_address"] = network
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, status)
}

// normalizeServiceStatus flattens the agent's map payload into the shape the
// service information card renders. Unknown payloads degrade to online=false
// instead of failing the page.
func normalizeServiceStatus(payload any) map[string]any {
	status := map[string]any{
		"online":          false,
		"checked_at":      time.Now().UTC(),
		"sessions":        0,
		"version":         "",
		"pid":             nil,
		"uptime":          "",
		"device":          nil,
		"virtual_address": nil,
	}
	values, ok := payload.(map[string]any)
	if !ok {
		return status
	}
	if online, ok := values["online"].(bool); ok {
		status["online"] = online
	}
	for _, key := range []string{"version", "uptime"} {
		if text, ok := values[key].(string); ok {
			status[key] = text
		}
	}
	for _, key := range []string{"device", "virtual_address"} {
		if text, ok := values[key].(string); ok && text != "" {
			status[key] = text
		}
	}
	if number, ok := values["pid"].(float64); ok {
		status["pid"] = int(number)
	}
	if number, ok := values["pid"].(int); ok {
		status["pid"] = number
	}
	if number, ok := values["sessions"].(float64); ok {
		status["sessions"] = int(number)
	}
	if number, ok := values["sessions"].(int); ok {
		status["sessions"] = number
	}
	if captured, ok := values["captured_at"].(time.Time); ok {
		status["checked_at"] = captured.UTC()
	}
	return status
}

// serverConfigDetail returns the deployed server.conf verbatim, line-split for
// the detail dialog. The endpoint is read-only: editing stays on the structured
// form + precheck flow.
func (s *Server) serverConfigDetail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	if s.Config.ServerConfPath == "" {
		writeError(w, r, http.StatusNotFound, "SERVER_CONF_NOT_CONFIGURED", "未配置 server.conf 路径", nil)
		return
	}
	lines, err := serverconf.ParseRaw(s.Config.ServerConfPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_CONF_READ_FAILED", "服务器配置读取失败", map[string]any{"detail": err.Error()})
		return
	}
	session, _ := sessionFromContext(r.Context())
	s.audit(r, &session.User.ID, "server.config_detail_read", "system", nil, "succeeded", map[string]any{"lines": len(lines)})
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines, "total": len(lines)})
}

// serverRoutes lists the authoritative server route table.
func (s *Server) serverRoutes(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	routes, err := s.Store.ListServerRoutes(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_ROUTES_FAILED", "路由表读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": routes})
}

// serverRouteCreate adds one route (CIDR form, e.g. 172.16.20.0/24).
func (s *Server) serverRouteCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		CIDR string `json:"cidr"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	route, err := s.Store.CreateServerRoute(r.Context(), strings.TrimSpace(input.CIDR), s.actorFromRequest(r))
	if err != nil {
		if strings.Contains(err.Error(), "invalid route CIDR") {
			writeError(w, r, http.StatusBadRequest, "SERVER_ROUTE_INVALID", "路由网段格式无效，请输入合法 IPv4 CIDR", map[string]any{"detail": err.Error()})
			return
		}
		writeError(w, r, http.StatusInternalServerError, "SERVER_ROUTE_CREATE_FAILED", "路由新增失败", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	s.audit(r, &session.User.ID, "server.route_create", "system", &route.ID, "succeeded", map[string]any{"cidr": route.CIDR()})
	writeJSON(w, http.StatusCreated, map[string]any{"route": route})
}

// serverRouteImport batch-imports discovered routes (all-or-nothing). Existing
// CIDRs are skipped; any invalid CIDR rejects the whole batch.
func (s *Server) serverRouteImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		CIDRs []string `json:"cidrs"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	imported, err := s.Store.ImportServerRoutes(r.Context(), input.CIDRs, s.actorFromRequest(r))
	if err != nil {
		if strings.Contains(err.Error(), "invalid route CIDR") {
			writeError(w, r, http.StatusBadRequest, "SERVER_ROUTE_INVALID", "路由网段格式无效，请输入合法 IPv4 CIDR", map[string]any{"detail": err.Error()})
			return
		}
		writeError(w, r, http.StatusInternalServerError, "SERVER_ROUTE_IMPORT_FAILED", "路由批量导入失败", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	cidrs := make([]string, 0, len(imported))
	for _, route := range imported {
		cidrs = append(cidrs, route.CIDR())
	}
	s.audit(r, &session.User.ID, "server.route_import", "system", nil, "succeeded", map[string]any{"imported": len(imported), "cidrs": cidrs})
	writeJSON(w, http.StatusOK, map[string]any{"imported": imported, "count": len(imported)})
}

// serverRouteDelete removes one route; later issuances stop inheriting it.
// Already-issued certificates keep their frozen policy.
func (s *Server) serverRouteDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	id, err := uuidFromPath(r.URL.Path, "/api/v1/server/routes/")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "路由标识无效", nil)
		return
	}
	if err := s.Store.DeleteServerRoute(r.Context(), id); err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_ROUTE_DELETE_FAILED", "路由删除失败", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	s.audit(r, &session.User.ID, "server.route_delete", "system", &id, "succeeded", nil)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// actorFromRequest returns the acting user id for audit attribution.
func (s *Server) actorFromRequest(r *http.Request) *uuid.UUID {
	session, ok := sessionFromContext(r.Context())
	if !ok || session.User.ID.String() == "" {
		return nil
	}
	return &session.User.ID
}

var _ = store.ServerRoute{}

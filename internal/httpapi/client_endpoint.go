package httpapi

import (
	"errors"
	"net/http"

	"tunneldeck-openvpn/internal/profile"
	"tunneldeck-openvpn/internal/store"
)

// clientEndpointGet returns the current client endpoint (the address embedded
// as "remote" in generated .ovpn profiles).
func (s *Server) clientEndpointGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	endpoint, err := s.Store.GetClientEndpoint(r.Context())
	if errors.Is(err, store.ErrClientEndpointUnconfigured) {
		writeJSON(w, http.StatusOK, map[string]any{"endpoint": nil, "configured": false})
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_ENDPOINT_READ_FAILED", "客户端接入地址读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoint": endpoint, "configured": true})
}

// clientEndpointUpdate replaces the client endpoint. The change takes effect
// immediately for every subsequent profile download; already-downloaded .ovpn
// files keep the values they were generated with.
func (s *Server) clientEndpointUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		RemoteHost string `json:"remote_host"`
		RemotePort int    `json:"remote_port"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	host, err := profile.NormalizeRemoteHost(input.RemoteHost)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_CLIENT_ENDPOINT", "连接地址无效：仅支持 IPv4、IPv6 或域名", nil)
		return
	}
	if input.RemotePort < 1 || input.RemotePort > 65535 {
		writeError(w, r, http.StatusBadRequest, "INVALID_CLIENT_ENDPOINT", "连接端口必须在 1-65535 之间", nil)
		return
	}
	if err := s.Store.UpsertClientEndpoint(r.Context(), host, input.RemotePort); err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_ENDPOINT_WRITE_FAILED", "客户端接入地址保存失败", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	s.audit(r, &session.User.ID, "client_endpoint.update", "system", nil, "succeeded",
		map[string]any{"remote_host": host, "remote_port": input.RemotePort})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "configured": true, "endpoint": map[string]any{
		"remote_host": host, "remote_port": input.RemotePort,
	}})
}

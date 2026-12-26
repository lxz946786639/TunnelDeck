package httpapi

import (
	"context"
	"errors"
	"net/http"

	"tunneldeck-openvpn/internal/endpointcheck"
	"tunneldeck-openvpn/internal/profile"
	"tunneldeck-openvpn/internal/store"
)

// effectiveClientEndpoint decides which address .ovpn profiles and the
// console should use right now. Priority: an explicitly saved row wins; a
// runtime-discovered host IP plus the configured default port is the
// "auto" fallback (a brand-new deployment can download configs immediately);
// with neither, no endpoint exists and downloads must fail with 409.
// The source string ("saved"/"auto"/"") is returned for UI/API display.
func effectiveClientEndpoint(saved store.ClientEndpoint, savedErr error, hostIP string, defaultPort int) (string, int, string, error) {
	if savedErr == nil {
		return saved.RemoteHost, saved.RemotePort, "saved", nil
	}
	if !errors.Is(savedErr, store.ErrClientEndpointUnconfigured) {
		return "", 0, "", savedErr
	}
	if hostIP != "" {
		if defaultPort <= 0 || defaultPort > 65535 {
			defaultPort = 1195
		}
		return hostIP, defaultPort, "auto", nil
	}
	return "", 0, "", nil
}

// resolveClientEndpoint returns the effective (host, port) pair and its
// source. It refreshes the cached host IP lazily so a probe that failed at
// startup gets another chance without an operator doing anything.
func (s *Server) resolveClientEndpoint(ctx context.Context) (string, int, string, error) {
	saved, savedErr := s.Store.GetClientEndpoint(ctx)
	s.HostIP.MaybeRefresh()
	hostIP := s.HostIP.Value()
	host, port, source, err := effectiveClientEndpoint(saved, savedErr, hostIP, s.Config.ClientEndpointDefaultPort)
	if err != nil {
		return "", 0, "", err
	}
	return host, port, source, nil
}

// ResolveClientEndpoint is the exported resolver used by the endpoint monitor
// worker. It reports ("", 0, nil) when no endpoint exists yet, mirroring the
// worker's idle-loop contract.
func (s *Server) ResolveClientEndpoint(ctx context.Context) (string, int, error) {
	host, port, source, err := s.resolveClientEndpoint(ctx)
	if err != nil || source == "" {
		return "", 0, err
	}
	return host, port, nil
}

// clientEndpointGet returns the current client endpoint (the address embedded
// as "remote" in generated .ovpn profiles).
func (s *Server) clientEndpointGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	endpoint, err := s.Store.GetClientEndpoint(r.Context())
	if errors.Is(err, store.ErrClientEndpointUnconfigured) {
		host, port, source, resolveErr := s.resolveClientEndpoint(r.Context())
		if resolveErr != nil {
			writeError(w, r, http.StatusInternalServerError, "CLIENT_ENDPOINT_READ_FAILED", "客户端接入地址读取失败", nil)
			return
		}
		effective := map[string]any(nil)
		if source != "" {
			effective = map[string]any{"remote_host": host, "remote_port": port, "source": source}
		}
		writeJSON(w, http.StatusOK, map[string]any{"endpoint": nil, "configured": false, "effective": effective})
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_ENDPOINT_READ_FAILED", "客户端接入地址读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"endpoint": endpoint, "configured": true, "effective": map[string]any{
		"remote_host": endpoint.RemoteHost, "remote_port": endpoint.RemotePort, "source": "saved",
	}})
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

// clientEndpointTest performs one on-demand TCP probe of the effective
// endpoint from the API container. The result is shown immediately and never
// persisted — the availability monitor owns the recorded history.
func (s *Server) clientEndpointTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	host, port, source, err := s.resolveClientEndpoint(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_ENDPOINT_READ_FAILED", "客户端接入地址读取失败", nil)
		return
	}
	if source == "" {
		writeError(w, r, http.StatusConflict, "CLIENT_ENDPOINT_UNCONFIGURED", "没有可用的接入地址，请先保存连接地址", nil)
		return
	}
	result := endpointcheck.Check(r.Context(), host, port, endpointcheck.DefaultDialTimeout, endpointcheck.DefaultHoldWindow)
	session, _ := sessionFromContext(r.Context())
	s.audit(r, &session.User.ID, "client_endpoint.test", "system", nil, resultStatus(result.OK),
		map[string]any{"remote_host": host, "remote_port": port, "ok": result.OK, "latency_ms": result.LatencyMS, "error": result.Error})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": result.OK, "latency_ms": result.LatencyMS, "error": result.Error,
		"remote_host": host, "remote_port": port, "source": source,
		"checked_at": result.CheckedAt,
	})
}

func resultStatus(ok bool) string {
	if ok {
		return "succeeded"
	}
	return "failed"
}

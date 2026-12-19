package httpapi

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

// deviceVpnCredentialAction routes the administrative VPN credential actions
// for one device:
//
//	GET  /api/v1/devices/{id}/vpn-credential            show safe state
//	POST /api/v1/devices/{id}/vpn-credential/reset      generate one-time password
//	POST /api/v1/devices/{id}/vpn-credential/enable     enable second factor
//	POST /api/v1/devices/{id}/vpn-credential/disable    disable second factor
//	POST /api/v1/devices/{id}/vpn-credential/unlock     clear lock state
//
// The reset response is the only place a plaintext password is ever returned;
// it is not persisted, logged or audited.
func (s *Server) deviceVpnCredentialAction(w http.ResponseWriter, r *http.Request) {
	id, sub, ok := vpnCredentialRoute(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet && sub == "" {
		s.vpnCredentialGetID(w, r, id)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	if sub == "" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	device, err := s.Store.FindDevice(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	switch sub {
	case "reset":
		password, err := s.Auth.ResetVpnPassword(r.Context(), id)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "VPN_CREDENTIAL_RESET_FAILED", "凭据重置失败", nil)
			return
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.vpn_credential_reset", "device", &id, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"device_name": device.Name})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": store.GenerateVpnUsername(id), "password": password})
	case "enable":
		if err := s.Store.SetVpnCredentialEnabled(r.Context(), id, true); err != nil {
			writeError(w, r, http.StatusNotFound, "VPN_CREDENTIAL_NOT_FOUND", "凭据不存在", nil)
			return
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.vpn_credential_enabled", "device", &id, requestIDFromContext(r.Context()), "api", "succeeded", nil)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "disable":
		if err := s.Store.SetVpnCredentialEnabled(r.Context(), id, false); err != nil {
			writeError(w, r, http.StatusNotFound, "VPN_CREDENTIAL_NOT_FOUND", "凭据不存在", nil)
			return
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.vpn_credential_disabled", "device", &id, requestIDFromContext(r.Context()), "api", "succeeded", nil)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "unlock":
		if err := s.Store.UnlockVpnCredential(r.Context(), id); err != nil {
			writeError(w, r, http.StatusNotFound, "VPN_CREDENTIAL_NOT_FOUND", "凭据不存在", nil)
			return
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.vpn_credential_unlocked", "device", &id, requestIDFromContext(r.Context()), "api", "succeeded", nil)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
	}
}

// myDeviceVpnCredential returns the safe credential state for one device the
// user owns. It never includes any password or hash material.
func (s *Server) myDeviceVpnCredential(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	id, err := uuid.Parse(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/me/devices/"), "/"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "设备标识无效", nil)
		return
	}
	device, err := s.Store.FindOwnedDevice(r.Context(), session.User.ID, id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在或不属于当前账号", nil)
		return
	}
	state := domain.VpnCredentialState{Exists: false, DeviceID: device.ID}
	if cred, err := s.Store.FindVpnCredentialByDevice(r.Context(), id); err == nil {
		state = cred.StateOf()
	}
	writeJSON(w, http.StatusOK, map[string]any{"credential": state})
}

func (s *Server) vpnCredentialGet(w http.ResponseWriter, r *http.Request) {
	id, _, ok := vpnCredentialRoute(w, r)
	if !ok {
		return
	}
	s.vpnCredentialGetID(w, r, id)
}

// vpnCredentialRoute parses the device id and optional sub-action from an
// administrative VPN credential path such as
func vpnCredentialRoute(w http.ResponseWriter, r *http.Request) (id uuid.UUID, sub string, ok bool) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/devices/"), "/")
	parts := strings.Split(path, "/")
	var err error
	id, err = uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "设备标识无效", nil)
		return id, "", false
	}
	// parts[1] is the "vpn-credential" segment; the optional action
	// (reset/enable/disable/unlock) is parts[2]. The bare GET endpoint
	// has no action segment and therefore reports an empty sub.
	if len(parts) > 2 {
		sub = parts[2]
	}
	return id, sub, true
}

// vpnCredentialGetID renders the safe credential state for a device id.
func (s *Server) vpnCredentialGetID(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	state, err := s.vpnCredentialState(r, id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"credential": state})
}

// vpnCredentialState projects the credential row for a device into its safe
// display state. Devices without a credential row report exists=false.
func (s *Server) vpnCredentialState(r *http.Request, deviceID uuid.UUID) (domain.VpnCredentialState, error) {
	if _, err := s.Store.FindDevice(r.Context(), deviceID); err != nil {
		return domain.VpnCredentialState{}, err
	}
	state := domain.VpnCredentialState{Exists: false, DeviceID: deviceID}
	cred, err := s.Store.FindVpnCredentialByDevice(r.Context(), deviceID)
	if err != nil {
		return state, nil
	}
	return cred.StateOf(), nil
}

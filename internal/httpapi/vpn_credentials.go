package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/operations"
)

// deviceVpnCredentialAction routes administrative device VPN credential
// actions:
//
//	GET  /api/v1/devices/{id}/vpn-credential
//	GET  /api/v1/devices/{id}/vpn-credential/initial-password
//	POST /api/v1/devices/{id}/vpn-credential/password
//	POST /api/v1/devices/{id}/vpn-credential/unlock
func (s *Server) deviceVpnCredentialAction(w http.ResponseWriter, r *http.Request) {
	id, sub, ok := vpnCredentialRoute(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet && sub == "" {
		s.vpnCredentialGetID(w, r, id)
		return
	}
	if r.Method == http.MethodGet && sub == "initial-password" {
		s.vpnCredentialRevealInitial(w, r, id)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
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
	case "password":
		s.adminSetVpnPassword(w, r, device, session.User.ID)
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

// myDeviceVpnCredential exposes the safe state and accepts password changes
// for one device owned by the current portal user.
func (s *Server) myDeviceVpnCredential(w http.ResponseWriter, r *http.Request) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/me/devices/"), "/"), "/")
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
	if len(parts) >= 3 && parts[2] == "password" {
		if r.Method != http.MethodPost {
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
			return
		}
		s.userChangeVpnPassword(w, r, device, session.User.ID)
		return
	}
	if r.Method != http.MethodGet || len(parts) != 2 {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	state := domain.VpnCredentialState{Exists: false, DeviceID: device.ID}
	if cred, err := s.Store.FindVpnCredentialByDevice(r.Context(), id); err == nil {
		state = cred.StateOf()
	}
	writeJSON(w, http.StatusOK, map[string]any{"credential": state})
}

// vpnCredentialRevealInitial returns the encrypted initial password only while
// it is still in its initial state. Each reveal is audited without the secret.
func (s *Server) vpnCredentialRevealInitial(w http.ResponseWriter, r *http.Request, deviceID uuid.UUID) {
	if _, err := s.Store.FindDevice(r.Context(), deviceID); err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	ciphertext, err := s.Store.FindInitialVpnPassword(r.Context(), deviceID)
	if err != nil {
		writeError(w, r, http.StatusConflict, "INITIAL_PASSWORD_UNAVAILABLE", "初始密码已被修改或尚未初始化", nil)
		return
	}
	password, err := s.Auth.DecryptVpnSecret(ciphertext)
	if err != nil || password == "" {
		writeError(w, r, http.StatusInternalServerError, "INITIAL_PASSWORD_DECRYPT_FAILED", "初始密码读取失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.vpn_credential_initial_revealed", "device", &deviceID, requestIDFromContext(r.Context()), "api", "succeeded", nil)
	username, err := s.Store.VpnUsernameForDevice(r.Context(), deviceID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "VPN_USERNAME_DERIVE_FAILED", "用户名生成失败", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"username":        username,
		"password":        password,
		"password_status": "initial",
	})
}

// adminSetVpnPassword stores a manual or generated replacement password and
// marks the credential as changed. Generated passwords are returned once.
func (s *Server) adminSetVpnPassword(w http.ResponseWriter, r *http.Request, device domain.Device, actorID uuid.UUID) {
	var input struct {
		Mode     string `json:"mode"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	mode, err := operations.NormalizeIssueCredentialMode(input.Mode)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_VPN_CREDENTIAL_MODE", "密码方式必须为 auto 或 manual", nil)
		return
	}
	password := strings.TrimSpace(input.Password)
	if mode == "manual" {
		if err := operations.ValidateManualVpnPassword(password, s.Store.SystemSettingsValue().PasswordMinLength); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_VPN_PASSWORD", fmt.Sprintf("手动密码至少 %d 位", s.Store.SystemSettingsValue().PasswordMinLength), nil)
			return
		}
	} else {
		password, err = auth.GenerateVpnPassword()
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_GENERATE_FAILED", "密码生成失败", nil)
			return
		}
	}
	hash, err := s.Auth.HashPassword(password)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_HASH_FAILED", "密码处理失败", nil)
		return
	}
	if _, err := s.Store.SetVpnCredentialChanged(r.Context(), device.ID, hash); err != nil {
		writeError(w, r, http.StatusNotFound, "VPN_CREDENTIAL_NOT_FOUND", "凭据不存在", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &actorID, "device.vpn_credential_password_changed", "device", &device.ID, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"mode": mode})
	vpnUsername, err := s.Store.VpnUsernameForDevice(r.Context(), device.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "VPN_USERNAME_DERIVE_FAILED", "用户名生成失败", nil)
		return
	}
	response := map[string]any{"ok": true, "username": vpnUsername, "password_status": "changed"}
	if mode == "auto" {
		w.Header().Set("Cache-Control", "no-store")
		response["password"] = password
	}
	writeJSON(w, http.StatusOK, response)
}

// userChangeVpnPassword verifies the current password before installing a new
// one. Any password change discards the original initial password.
func (s *Server) userChangeVpnPassword(w http.ResponseWriter, r *http.Request, device domain.Device, actorID uuid.UUID) {
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
		ConfirmPassword string `json:"confirm_password"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	cred, err := s.Store.FindVpnCredentialByDevice(r.Context(), device.ID)
	if err != nil {
		writeError(w, r, http.StatusConflict, "VPN_CREDENTIAL_NOT_FOUND", "凭据尚未初始化", nil)
		return
	}
	if !s.Auth.VerifyPassword(cred.PasswordHash, input.CurrentPassword) {
		writeError(w, r, http.StatusBadRequest, "CURRENT_PASSWORD_INVALID", "当前密码不正确", nil)
		return
	}
	next := strings.TrimSpace(input.NewPassword)
	if err := operations.ValidateManualVpnPassword(next, s.Store.SystemSettingsValue().PasswordMinLength); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_VPN_PASSWORD", fmt.Sprintf("新密码至少 %d 位", s.Store.SystemSettingsValue().PasswordMinLength), nil)
		return
	}
	if next != input.ConfirmPassword {
		writeError(w, r, http.StatusBadRequest, "PASSWORD_MISMATCH", "两次输入的新密码不一致", nil)
		return
	}
	hash, err := s.Auth.HashPassword(next)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_HASH_FAILED", "密码处理失败", nil)
		return
	}
	if _, err := s.Store.SetVpnCredentialChanged(r.Context(), device.ID, hash); err != nil {
		writeError(w, r, http.StatusInternalServerError, "VPN_CREDENTIAL_UPDATE_FAILED", "密码修改失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &actorID, "device.vpn_credential_password_changed", "device", &device.ID, requestIDFromContext(r.Context()), "portal", "succeeded", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "username": cred.Username, "password_status": "changed"})
}

func vpnCredentialRoute(w http.ResponseWriter, r *http.Request) (id uuid.UUID, sub string, ok bool) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/devices/"), "/")
	parts := strings.Split(path, "/")
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "设备标识无效", nil)
		return id, "", false
	}
	if len(parts) > 2 {
		sub = parts[2]
	}
	return id, sub, true
}

// vpnCredentialGet is retained for route compatibility with tests and older
// callers that dispatch the bare credential path separately.
func (s *Server) vpnCredentialGet(w http.ResponseWriter, r *http.Request) {
	id, _, ok := vpnCredentialRoute(w, r)
	if !ok {
		return
	}
	s.vpnCredentialGetID(w, r, id)
}

func (s *Server) vpnCredentialGetID(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	state, err := s.vpnCredentialState(r, id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"credential": state})
}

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

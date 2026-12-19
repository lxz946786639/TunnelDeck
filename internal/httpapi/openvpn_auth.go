package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

)

// vpnAuthRequest is the JSON payload of the restricted OpenVPN
// auth-user-pass-verify endpoint. It is only called by the verification
// script running next to the OpenVPN server, authenticated with the shared
// secret; it is never exposed to browsers or admin sessions.
type vpnAuthRequest struct {
	Username   string `json:"username"`
	Password   string `json:"password"`
	CommonName string `json:"common_name"`
}

type vpnAuthResponse struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
}

// openvpnAuth handles POST /api/v1/openvpn/auth. The endpoint performs the
// second-factor check and returns 200 only when the certificate CN and the
// username/password pair both validate. Every rejection returns 200 with
// allowed=false so the verification script never sees transport errors as
// auth success.
func (s *Server) openvpnAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	if s.Config.VpnAuthSharedSecret == "" {
		writeError(w, r, http.StatusServiceUnavailable, "VPN_AUTH_NOT_CONFIGURED", "VPN 认证未配置共享密钥", nil)
		return
	}
	provided := strings.TrimSpace(r.Header.Get("X-TunnelDeck-VPN-Auth"))
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(s.Config.VpnAuthSharedSecret)) != 1 {
		writeError(w, r, http.StatusUnauthorized, "VPN_AUTH_UNAUTHORIZED", "认证密钥无效", nil)
		return
	}
	var input vpnAuthRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	result, err := s.Auth.VerifyVpnAuth(r.Context(), input.Username, input.Password, strings.TrimSpace(input.CommonName))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "VPN_AUTH_FAILED", "认证校验失败", nil)
		return
	}
	body, _ := json.Marshal(vpnAuthResponse{Allowed: !result.Rejected, Reason: result.Reason})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}


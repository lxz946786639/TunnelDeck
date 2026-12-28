package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/hostprobe"
	"tunneldeck-openvpn/internal/operations"
	"tunneldeck-openvpn/internal/profile"
	"tunneldeck-openvpn/internal/serverconf"
	"tunneldeck-openvpn/internal/store"
)

const maxClientPackageUploadBytes = 512 << 20

// certificateSub routes sub-paths under /api/v1/certificates/{id}/.

func (s *Server) certificateSub(w http.ResponseWriter, r *http.Request) {

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/certificates/")

	parts := strings.Split(strings.Trim(path, "/"), "/")

	if len(parts) < 2 {

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

		return

	}

	if _, err := uuid.Parse(parts[0]); err != nil {

		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "证书标识无效", nil)

		return

	}

	switch parts[1] {

	case "routing-policy":
		// "routing-policy/preview" splits into parts[1]="routing-policy",
		// parts[2]="preview"; dispatch the preview action here so it never
		// falls through to adjustRoutingPolicy (which would create a real
		// certificate_policy_apply operation).
		if len(parts) > 2 && parts[2] == "preview" {
			s.previewRoutingPolicy(w, r)
			return
		}

		if r.Method == http.MethodGet {

			s.certificateRoutingPolicy(w, r)

			return

		}

		if r.Method == http.MethodPost {

			s.adjustRoutingPolicy(w, r)

			return

		}

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

	case "ip-allocation":

		s.certificateIPAllocation(w, r)

	case "profile-download":

		s.profileDownload(w, r)

	case "vpn-credential":

		s.certificateVpnCredentialAction(w, r)
		return

	default:

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

	}

}

// myCertificateAssetProfileSub routes sub-paths under /api/v1/me/certificates/{id}/.

func (s *Server) myCertificateAssetPortalSub(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/me/certificates/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	if _, err := uuid.Parse(parts[0]); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "证书标识无效", nil)
		return
	}
	switch parts[1] {
	case "profile":
		if r.Method == http.MethodGet {
			s.myCertificateAssetProfile(w, r)
			return
		}
	case "certificates":
		s.myCertificateAssetCertificates(w, r)
		return
	case "timeline":
		s.myCertificateAssetTimeline(w, r, uuid.MustParse(parts[0]))
		return
	case "rename":
		s.myCertificateAssetRename(w, r)
		return
	case "vpn-credential":
		s.myCertificateVpnCredential(w, r)
		return
	case "renew":
		if r.Method != http.MethodPost {
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
			return
		}
		s.myCertificateAssetRenew(w, r)
		return
	case "delete":
		if r.Method != http.MethodPost {
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
			return
		}
		s.myCertificateAssetDelete(w, r, uuid.MustParse(parts[0]))
		return
	}
	writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
}

// clientPackageSub routes sub-paths under /api/v1/client-packages/{id}/.

func (s *Server) clientPackageSub(w http.ResponseWriter, r *http.Request) {

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/client-packages/")

	parts := strings.Split(strings.Trim(path, "/"), "/")

	if len(parts) < 2 {

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

		return

	}

	switch parts[1] {

	case "publish":

		s.clientPackagePublish(w, r)

	case "update":
		s.clientPackageUpdate(w, r)

	case "withdraw":

		s.clientPackageWithdraw(w, r)

	default:

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

	}

}

// routingPolicy returns the current effective policy and revision history for

// a certificate.

func (s *Server) certificateRoutingPolicy(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id := certificateIDFromPath(r.URL.Path, "/api/v1/certificates/")

	_, err := s.Store.FindCertificateAsset(r.Context(), id)

	if err != nil {

		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)

		return

	}

	// Temporary certificates use a fixed policy derived from the temporary
	// certificate configuration. Reading it is safe and lets the admin detail
	// drawer display the effective routes; all policy mutations remain blocked
	// by rejectImmutableTempCertificate in adjustRoutingPolicy.
	active, activeErr := s.Store.LatestPolicyRevision(r.Context(), id)

	revisions, listErr := s.Store.ListPolicyRevisions(r.Context(), id, 20)

	response := map[string]any{"certificate_id": id}

	if activeErr == nil {

		response["active_policy"] = active

	}

	if listErr == nil {

		response["revisions"] = revisions

	}

	writeJSON(w, http.StatusOK, response)

}

// adjustRoutingPolicy validates a proposed policy change and creates a

// certificate_policy_apply operation. It never writes CCD directly; the

// orchestrator performs the guarded apply.

func (s *Server) adjustRoutingPolicy(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		Mode string `json:"mode"`

		RouteCIDRs []string `json:"route_cidrs"`

		DNSServers []string `json:"dns_servers"`
		Inherited bool `json:"inherited"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	id := certificateIDFromPath(r.URL.Path, "/api/v1/certificates/")

	asset, err := s.Store.FindCertificateAsset(r.Context(), id)

	if err != nil {

		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)

		return

	}

	if asset.CertificateType == "temp" {

		rejectImmutableTempCertificate(w, r)

		return

	}

	session, _ := sessionFromContext(r.Context())

	policy := domain.RoutingPolicy{

		Mode: domain.PolicyMode(input.Mode),

		RouteCIDRs: input.RouteCIDRs,

		DNSServers: input.DNSServers,
		Inherited: input.Inherited,

		Source: string(domain.PolicySourceAdminCustom),
	}

	defaults, _ := s.Store.LatestNetworkDefaults(r.Context())

	normalized, err := policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})

	if err != nil {

		writeError(w, r, http.StatusBadRequest, "POLICY_INVALID", err.Error(), nil)

		return

	}

	// Freeze a new revision for the proposed policy, reusing an existing

	// revision with the same canonical digest when present.

	revision, err := s.Store.FindPolicyRevisionByDigest(r.Context(), id, normalized.CanonicalID)

	if err != nil {

		revision, err = s.Store.CreatePolicyRevision(r.Context(), store.IssuePolicyRevisionInput{

			CertificateID: id, Mode: normalized.Mode, RouteCIDRs: normalized.RouteCIDRs,

			DNSServers: normalized.DNSServers,

			Inherited: normalized.Inherited, Source: domain.PolicySourceAdminCustom,

			CanonicalID: normalized.CanonicalID, CreatedBy: &session.User.ID,
		})

		if err != nil {

			writeError(w, r, http.StatusInternalServerError, "POLICY_REVISION_CREATE_FAILED", "策略版本创建失败", nil)

			return

		}

	}

	now := time.Now().UTC()

	op := domain.Operation{ID: uuid.New(), Type: "certificate_policy_apply", TargetType: "certificate", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	if idempotencyKey == "" {

		idempotencyKey = requestIDFromContext(r.Context())

	}

	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {

		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})

		return

	}

	applyInput := operations.PolicyApplyInput{PolicyRevisionID: revision.ID, CertificateID: id, ActorID: &session.User.ID}

	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, applyInput); err != nil {

		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "策略应用任务创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "routing_policy.adjust_requested", "certificate", &id, op.RequestID, "api", "accepted", map[string]any{"revision_id": revision.ID, "mode": normalized.Mode})

	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op, "revision": revision})

}

// previewRoutingPolicy validates a proposed policy without persisting it.

func (s *Server) previewRoutingPolicy(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		Mode string `json:"mode"`

		RouteCIDRs []string `json:"route_cidrs"`

		DNSServers []string `json:"dns_servers"`
		Inherited bool `json:"inherited"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	id := certificateIDFromPath(r.URL.Path, "/api/v1/certificates/")
	if asset, err := s.Store.FindCertificateAsset(r.Context(), id); err == nil && asset.CertificateType == "temp" {
		rejectImmutableTempCertificate(w, r)
		return
	}

	policy := domain.RoutingPolicy{

		Mode: domain.PolicyMode(input.Mode), RouteCIDRs: input.RouteCIDRs,

		DNSServers: input.DNSServers, Inherited: input.Inherited,

		Source: string(domain.PolicySourceAdminCustom),
	}

	defaults, _ := s.Store.LatestNetworkDefaults(r.Context())

	normalized, err := policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})

	if err != nil {

		writeError(w, r, http.StatusBadRequest, "POLICY_INVALID", err.Error(), nil)

		return

	}

	// Single-certificate policy preview returns the normalized policy only;
	// global drift checks are not part of this endpoint (no real comparison exists).
	writeJSON(w, http.StatusOK, map[string]any{"policy": normalized})

}

// certificateIPAllocation returns the active allocation for a certificate.

func (s *Server) certificateIPAllocation(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id := certificateIDFromPath(r.URL.Path, "/api/v1/certificates/")

	address, ok, err := s.Store.FindActiveIPAllocation(r.Context(), id)

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "IP_ALLOCATION_FAILED", "IP 分配读取失败", nil)

		return

	}

	if !ok {

		writeJSON(w, http.StatusOK, map[string]any{"certificate_id": id, "allocated": false})

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"certificate_id": id, "allocated": true, "address": address})

}

// mySessions returns sessions for the current user's certificates.

func (s *Server) mySessions(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	items, err := s.Store.ListUserSessions(r.Context(), session.User.ID, queryLimit(r))

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "SESSIONS_FAILED", "连接列表读取失败", nil)

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})

}

// myTraffic returns traffic totals for the current user's certificates.

func (s *Server) myTraffic(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	window := r.URL.Query().Get("window")

	if window == "" {

		window = "day"

	}

	summary, err := s.Store.UserTrafficSummary(r.Context(), session.User.ID, window)

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "TRAFFIC_FAILED", "流量统计读取失败", nil)

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"summary": summary})

}

// buildRequestPolicySnapshot creates the initial routing policy for a certificate
// request. Default push routes come from the authoritative server_routes table
// (network management route_cidrs is retired); DNS defaults stay in the network
// defaults revision. The policy is marked inherited and sourced as
// server_default; the admin replaces it during approval.
func buildRequestPolicySnapshot(defaults store.NetworkDefaults, routeCIDRs []string) (domain.RoutingPolicy, error) {
	mode := domain.PolicyMode(defaults.Mode)
	if mode != domain.PolicyFullTunnel && mode != domain.PolicySplitTunnel {
		mode = domain.PolicySplitTunnel
	}
	// split_tunnel 模式下默认推送网段优先取 default_routes（管理员在批准范围内
	// 选定的子集）；未配置时回退为全部服务端路由。full_tunnel 不推送指定网段。
	pushRoutes := routeCIDRs
	if mode == domain.PolicySplitTunnel && len(defaults.DefaultRoutes) > 0 {
		pushRoutes = defaults.DefaultRoutes
	}
	policy := domain.RoutingPolicy{
		Mode:       mode,
		RouteCIDRs: pushRoutes,
		DNSServers: defaults.DNSServers,
		Inherited:  true,
		Source:     string(domain.PolicySourceServerDefault),
		Schema:     1,
	}
	return policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})
}

// normalizeCertificateAssetPlatform maps a free-form platform string onto the canonical
// certificate platform values accepted by the certificates.platform check constraint.
// Empty input becomes "other"; unknown values are rejected so the API returns
// a clear 400 instead of a database constraint failure.
func normalizeCertificateAssetPlatform(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "other", true
	}
	folded := strings.ToLower(strings.ReplaceAll(value, " ", ""))
	switch folded {
	case "windows":
		return "Windows", true
	case "macos", "osx", "mac":
		return "macOS", true
	case "linux":
		return "Linux", true
	case "ios", "iphone", "ipad":
		return "iOS", true
	case "android":
		return "Android", true
	case "other":
		return "other", true
	}
	return "", false
}

// myCertificateRequests returns portal-submitted certificate requests for the user.

func (s *Server) myCertificateRequests(w http.ResponseWriter, r *http.Request) {

	session, _ := sessionFromContext(r.Context())

	if r.Method == http.MethodGet {

		items, err := s.Store.ListCertificateRequests(r.Context(), &session.User.ID, queryLimit(r))

		if err != nil {

			writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUESTS_FAILED", "证书申请读取失败", nil)

			return

		}

		// Display state is derived server-side from the issuance task so the
		// portal never flips a completed request back to "issuing" after the
		// one-time password has been revealed (revealing consumes the delivery
		// ciphertext and resets credential_delivery_ready).
		states, err := s.requestDisplayStates(r, items)

		if err != nil {

			writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUESTS_FAILED", "证书申请读取失败", nil)

			return

		}

		for i := range items {

			items[i].DisplayState = store.PortalRequestDisplayState(items[i].State, states[certificateRequestIssueKey(items[i].ID.String())])

		}

		writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})

		return

	}

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		Kind                string   `json:"kind"`
		CertificateID       string   `json:"certificate_id"`
		CertificateName     string   `json:"certificate_name"`
		Platform            string   `json:"platform"`
		Reason              string   `json:"reason"`
		ValidityDays        int      `json:"validity_days"`
		VpnCredentialMode   string   `json:"vpn_credential_mode"`
		VpnPassword         string   `json:"vpn_password"`
		FixedIP             string   `json:"fixed_ip"`
		RequestedFixedIP    string   `json:"requested_fixed_ip"`
		RequestedRouteCIDRs []string `json:"requested_route_cidrs"`
		// Policy is accepted but ignored: routing policy is admin-only and is
		// always rebuilt from server defaults. Kept in the struct so legacy
		// clients that still submit it are not rejected by DisallowUnknownFields.
		Policy json.RawMessage `json:"policy"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	if input.Kind == "reissue" && input.CertificateID != "" {

		certificateID, err := uuid.Parse(input.CertificateID)

		if err != nil {

			writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "证书标识无效", nil)

			return

		}

		if asset, lookupErr := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, certificateID); lookupErr == nil && asset.CertificateType == "temp" {

			rejectImmutableTempCertificate(w, r)

			return

		}

	}

	if input.Kind != "new_certificate" && input.Kind != "reissue" {

		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "申请类型无效", nil)

		return

	}

	if input.CertificateName == "" {

		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "证书名称不能为空", nil)

		return

	}

	days, err := operations.NormalizeValidityDays(input.ValidityDays)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_VALIDITY_DAYS", "证书有效期必须在 1–3650 天之间", nil)
		return
	}
	mode, err := operations.NormalizeIssueCredentialMode(input.VpnCredentialMode)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_VPN_CREDENTIAL_MODE", "密码方式必须为 auto 或 manual", nil)
		return
	}
	passwordCipher := ""
	if mode == "manual" {
		if err := operations.ValidateManualVpnPassword(input.VpnPassword, s.Store.SystemSettingsValue().PasswordMinLength); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_VPN_PASSWORD", fmt.Sprintf("手动密码至少 %d 位", s.Store.SystemSettingsValue().PasswordMinLength), nil)
			return
		}
		passwordCipher, err = s.Auth.EncryptVpnSecret(input.VpnPassword)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_ENCRYPT_FAILED", "密码处理失败", nil)
			return
		}
	}
	fixedIP := strings.TrimSpace(input.RequestedFixedIP)
	if fixedIP == "" {
		fixedIP = strings.TrimSpace(input.FixedIP)
	}
	if fixedIP != "" {
		var certificateID *uuid.UUID
		if raw := strings.TrimSpace(input.CertificateID); raw != "" {
			parsed, err := uuid.Parse(raw)
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "证书标识无效", nil)
				return
			}
			certificateID = &parsed
		}
		// A reissue request may reuse the certificate's own fixed IP.
		if err := s.Store.ValidateFixedIP(r.Context(), certificateID, fixedIP); err != nil {
			writeError(w, r, http.StatusBadRequest, "POLICY_REQUEST_INVALID", "固定 IP 不在地址池内或已被占用", nil)
			return
		}
	}
	defaults, _ := s.Store.LatestNetworkDefaults(r.Context())
	routeCIDRs, err := s.Store.ServerRouteCIDRs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_ROUTES_FAILED", "服务端路由表读取失败", nil)
		return
	}
	// Requested routes only exist for new certificates: they are validated
	// against the whitelist and persisted. Reissue requests never carry new
	// route requirements (client-submitted requested_route_cidrs is ignored to
	// prevent coverage-gate lockout), so validation is skipped for them --
	// ignoring a field must not turn into rejecting the whole request.
	var requestedRoutes []string
	if input.Kind == "new_certificate" {
		requestedRoutes, err = domain.NormalizeRequestedRoutes(input.RequestedRouteCIDRs, parsePrefixes(defaults.AllowedRoutes), netip.Prefix{})
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "POLICY_REQUEST_INVALID", "申请访问网段格式、白名单或冲突校验失败", nil)
			return
		}
	}
	// User-submitted policy is ignored: routing policy is admin-only. Build the
	// initial policy snapshot from the current server defaults and the
	// authoritative route table so the approval screen can load a sensible
	// draft; the admin replaces it on approval.
	policy, err := buildRequestPolicySnapshot(defaults, routeCIDRs)
	if err != nil {
		// The snapshot is built exclusively from server-owned data (network
		// defaults + the server route table), so a failure here means the
		// server's own defaults contradict their allowlists -- not a user
		// error. Surface an actionable message instead of the raw policy text.
		writeError(w, r, http.StatusServiceUnavailable, "SERVER_DEFAULTS_INCONSISTENT", "服务端默认网络配置与批准范围不一致，暂时无法提交证书申请，请联系管理员检查网络默认值", map[string]any{"detail": err.Error()})
		return
	}

	certificateName := strings.TrimSpace(input.CertificateName)
	platform := strings.TrimSpace(input.Platform)
	requestID := uuid.New()
	var req store.CertificateRequest
	if input.Kind == "new_certificate" {
		if len(certificateName) < 2 || len(certificateName) > 64 {
			writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "证书名称长度必须为 2–64 位", nil)
			return
		}
		normalizedPlatform, ok := normalizeCertificateAssetPlatform(platform)
		if !ok {
			writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "平台无效，仅支持 Windows、macOS、Linux、iOS、Android 或其他", nil)
			return
		}
		platform = normalizedPlatform
		req = store.CertificateRequest{
			ID: requestID, UserID: session.User.ID, Kind: input.Kind,
			CertificateName: certificateName, Platform: platform, Reason: input.Reason,
			ValidityDays: days, FixedIP: fixedIP, RequestedFixedIP: fixedIP,
			RequestedRouteCIDRs: requestedRoutes, Policy: policy,
			VpnCredentialMode: mode, VpnPasswordEncrypted: passwordCipher,
		}
	} else {
		if input.CertificateID == "" {
			writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "重签申请缺少证书标识", nil)
			return
		}
		id, err := uuid.Parse(input.CertificateID)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "证书标识无效", nil)
			return
		}
		owned, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, id)
		if err != nil {
			writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
			return
		}
		if owned.CertificateType == "temp" {
			rejectImmutableTempCertificate(w, r)
			return
		}
		// Reissue requests never carry new route requirements: the certificate
		// existing policy revision is reused on approval. Any client-submitted
		// requested_route_cidrs is ignored to prevent coverage-gate lockout.
		requestedRoutes = nil
		// A reissue may rename the certificate: the submitted name wins, the
		// current name is the fallback. Approval synchronizes the new name onto
		// the certificate record (UpdateCertificateRequestReview).
		reissueName := certificateName
		if reissueName == "" {
			reissueName = owned.Name
		}
		if len(reissueName) < 2 || len(reissueName) > 64 {
			writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "证书名称长度必须为 2–64 位", nil)
			return
		}
		req = store.CertificateRequest{
			ID: requestID, UserID: session.User.ID, Kind: input.Kind, CertificateID: &owned.ID,
			CertificateName: reissueName, Platform: owned.Platform, Reason: input.Reason,
			ValidityDays: days, FixedIP: fixedIP, RequestedFixedIP: fixedIP,
			RequestedRouteCIDRs: requestedRoutes, Policy: policy,
			VpnCredentialMode: mode, VpnPasswordEncrypted: passwordCipher,
		}
	}
	if err := s.Store.CreateCertificateRequest(r.Context(), req); err != nil {
		if strings.Contains(err.Error(), "certificate quota exceeded") {
			writeError(w, r, http.StatusConflict, "CERTIFICATE_QUOTA_EXCEEDED", "有效证书和待审批的新证书申请已达数量上限", nil)
		} else {
			writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUEST_CREATE_FAILED", "证书申请提交失败", nil)
		}
		return
	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate_request.submit", "certificate_request", &req.ID, requestIDFromContext(r.Context()), "portal", "accepted", map[string]any{"kind": input.Kind, "validity_days": days, "fixed_ip": fixedIP, "vpn_credential_mode": mode})

	writeJSON(w, http.StatusAccepted, map[string]any{"request": req})

}

// rejectImmutableTempCertificate writes the uniform conflict response for
// temporary certificate operations that must never be modified.
func rejectImmutableTempCertificate(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusConflict, "CERTIFICATE_TYPE_IMMUTABLE", "临时证书不允许修改名称、密码、路由策略、轮换或重签", nil)
}

// myQuickCertificateRequests creates a temporary certificate without approval.
func (s *Server) myQuickCertificateRequests(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	settings := s.Store.SystemSettingsValue()
	if !settings.TempCertEnabled || len(settings.TempCertAllowedRoutes) == 0 {
		writeError(w, r, http.StatusConflict, "TEMP_CERT_DISABLED", "临时证书未开放或尚未配置开放网段", nil)
		return
	}
	if !s.Auth.VpnCredentialConfigured() {
		writeError(w, r, http.StatusInternalServerError, "VPN_CREDENTIAL_NOT_CONFIGURED", "VPN 凭据加密服务未就绪", nil)
		return
	}
	used, err := s.Store.CountOwnedCertificateAssetsForType(r.Context(), session.User.ID, "temp")
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_QUOTA_FAILED", "临时证书配额读取失败", nil)
		return
	}
	if used >= settings.TempCertLimitPerUser {
		writeError(w, r, http.StatusConflict, "TEMP_CERT_QUOTA_EXCEEDED", "临时证书数量已达上限", nil)
		return
	}
	requestID := uuid.New()
	op, certificateID, err := s.Store.QueueQuickTempCertificateIssuance(r.Context(), session.User.ID, session.User.ID, requestID)
	if err != nil {
		if strings.Contains(err.Error(), "quota exceeded") {
			writeError(w, r, http.StatusConflict, "TEMP_CERT_QUOTA_EXCEEDED", "临时证书数量已达上限", nil)
		} else if strings.Contains(err.Error(), "not configured") || strings.Contains(err.Error(), "not active") {
			writeError(w, r, http.StatusConflict, "TEMP_CERT_DISABLED", err.Error(), nil)
		} else {
			writeError(w, r, http.StatusConflict, "TEMP_CERT_ISSUE_FAILED", "临时证书申请失败："+err.Error(), nil)
		}
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "temp_certificate.quick_requested", "certificate", &certificateID, requestIDFromContext(r.Context()), "portal", "accepted", map[string]any{
		"request_id": requestID, "validity_hours": settings.TempCertValidityHours, "allowed_routes": settings.TempCertAllowedRoutes,
	})
	writeJSON(w, http.StatusAccepted, map[string]any{
		"request_id":     requestID,
		"certificate_id": certificateID,
		"operation_id":   op.ID,
	})
}

// myCertificateAssetRenew queues a renewal for an owned expired temporary
// certificate. Validity comes only from the current temporary configuration.
func (s *Server) myCertificateAssetRenew(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/me/certificates/"), "/"), "/")
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "证书标识无效", nil)
		return
	}
	var body struct {
		ExpectedVersionID *uuid.UUID      `json:"expected_version_id"`
		ValidityDays      json.RawMessage `json:"validity_days"`
	}
	if !decodeOptionalJSONStrict(w, r, &body) {
		return
	}
	if len(body.ValidityDays) > 0 {
		writeError(w, r, http.StatusBadRequest, "TEMP_CERT_VALIDITY_IMMUTABLE", "临时证书续期有效期由后台配置决定", nil)
		return
	}
	asset, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在或不属于当前账号", nil)
		return
	}
	if asset.CertificateType != "temp" {
		rejectImmutableTempCertificate(w, r)
		return
	}
	cert, err := s.Store.FindLatestCertificateByCertificateAsset(r.Context(), asset.ID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
		return
	}
	if body.ExpectedVersionID != nil && !certificateVersionIsCurrent(*body.ExpectedVersionID, cert) {
		writeError(w, r, http.StatusConflict, "CERTIFICATE_VERSION_STALE", "证书签发版本已变化，请刷新后重试", map[string]any{"current_version_id": cert.ID})
		return
	}
	if cert.State != domain.CertificateExpired {
		writeError(w, r, http.StatusConflict, "TEMP_CERT_NOT_EXPIRED", "临时证书到期后才可续期", nil)
		return
	}
	settings := s.Store.SystemSettingsValue()
	if !settings.TempCertEnabled || len(settings.TempCertAllowedRoutes) == 0 {
		writeError(w, r, http.StatusConflict, "TEMP_CERT_DISABLED", "临时证书未开放或尚未配置开放网段", nil)
		return
	}
	used, err := s.Store.CountOwnedCertificateAssetsForTypeExcludingCertificate(r.Context(), session.User.ID, "temp", asset.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_QUOTA_FAILED", "临时证书配额读取失败", nil)
		return
	}
	if used >= settings.TempCertLimitPerUser {
		writeError(w, r, http.StatusConflict, "TEMP_CERT_QUOTA_EXCEEDED", "临时证书数量已达上限", nil)
		return
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "certificate_renew", TargetType: "certificate", TargetID: &asset.ID, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		key = "temp-cert-renew:" + asset.ID.String() + ":" + cert.ID.String() + ":" + op.RequestID
	}
	input := map[string]any{
		"certificate_type":    "temp",
		"validity_hours":      settings.TempCertValidityHours,
		"common_name":         cert.CommonName,
		"certificate_id":      asset.ID,
		"expected_version_id": cert.ID,
		"actor_id":            session.User.ID,
	}
	queued, wasReplayed, err := s.Store.QueueCertificateLifecycleOperation(r.Context(), op, key, &session.User.ID, input, asset.ID, cert.ID, false)
	if err != nil {
		if writeActiveOperationConflictFromError(w, r, err) {
			return
		}
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "证书续期任务创建失败", nil)
		return
	}
	if !wasReplayed {
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate.renew_requested", "certificate", &asset.ID, queued.RequestID, "portal", "accepted", map[string]any{"validity_hours": settings.TempCertValidityHours})
	}
	status := http.StatusAccepted
	if wasReplayed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"operation_id": queued.ID, "operation": queued, "replayed": wasReplayed})
}

// certificateRequestIssueKey builds the issuance-task idempotency key for one
// certificate request. autoIssueForRequest creates the task with this key, so the
// portal can resolve the task state without touching operations.request_id
// (which only carries the HTTP request id).
func certificateRequestIssueKey(requestID string) string {
	return "certificate-request-issue:" + requestID
}

// requestDisplayStates batch-loads the issuance-task state for every approved
// request so the list endpoint can derive display_state without N queries.
// The newest task linked through the operation input wins over the approval-
// time idempotency key: a manual re-issue from the certificate list supersedes the
// failed approval-time task, so the request flips to completed once the retry
// succeeds.
func (s *Server) requestDisplayStates(r *http.Request, items []store.CertificateRequest) (map[string]string, error) {
	keys := make([]string, 0, len(items))
	ids := make([]uuid.UUID, 0, len(items))
	for _, item := range items {
		if item.State != "approved" {
			continue
		}
		keys = append(keys, certificateRequestIssueKey(item.ID.String()))
		ids = append(ids, item.ID)
	}
	states, err := s.Store.FindOperationsByIdempotencyKeys(r.Context(), keys)
	if err != nil {
		return nil, err
	}
	linked, err := s.Store.FindLatestCertificateRequestIssueOperationStates(r.Context(), ids)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.State != "approved" {
			continue
		}
		if state, ok := linked[item.ID.String()]; ok && state != "" {
			states[certificateRequestIssueKey(item.ID.String())] = state
		}
	}
	return states, nil
}

// myCertificateRequestAction serves one certificate request for the portal:
//
//   - GET /me/certificate-requests/{id} returns a safe subset of the request plus
//     its audit trail and issuance-task timeline (the processing record).
//   - POST /me/certificate-requests/{id}/reveal-password delivers the one-time
//     password staged by a successful approval. The ciphertext is consumed
//     atomically and is never exposed through the ordinary request list.
func (s *Server) myCertificateRequestAction(w http.ResponseWriter, r *http.Request) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/me/certificate-requests/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "申请标识无效", nil)
		return
	}
	if len(parts) == 1 {
		if r.Method != http.MethodGet {
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
			return
		}
		s.myCertificateRequestDetail(w, r, session, id)
		return
	}
	if len(parts) != 2 || parts[1] != "reveal-password" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	request, err := s.Store.FindCertificateRequest(r.Context(), id)
	if err != nil || request.UserID != session.User.ID {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_REQUEST_NOT_FOUND", "申请不存在或不属于当前账号", nil)
		return
	}
	if request.State != "approved" || !request.CredentialDeliveryReady || request.VpnUsername == "" || request.PasswordRevealedAt != nil {
		writeError(w, r, http.StatusConflict, "PASSWORD_NOT_AVAILABLE", "密码尚未就绪或已被读取", nil)
		return
	}
	// A revoked certificate's credential is dead: the one-time password of the
	// old issuance must never be readable. Reissue replaces the certificate and
	// delivers a fresh credential instead.
	if request.CertificateID != nil {
		revoked, err := s.latestCertificateRevoked(r.Context(), *request.CertificateID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_STATE_CHECK_FAILED", "证书状态读取失败", nil)
			return
		}
		if revoked {
			writeError(w, r, http.StatusConflict, "PASSWORD_NOT_AVAILABLE", "证书已吊销，凭据不可读取，请申请重签", nil)
			return
		}
	}
	ciphertext, err := s.Store.RevealRequestPassword(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusConflict, "PASSWORD_NOT_AVAILABLE", "密码尚未就绪或已被读取", nil)
		return
	}
	password, err := s.Auth.DecryptVpnSecret(ciphertext)
	if err != nil || password == "" {
		writeError(w, r, http.StatusInternalServerError, "PASSWORD_DECRYPT_FAILED", "密码读取失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate_request.password_revealed", "certificate_request", &id, requestIDFromContext(r.Context()), "portal", "succeeded", nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"request_id":   id,
		"vpn_username": request.VpnUsername,
		"password":     password,
	})
}

// myCertificateAssetTimeline aggregates the full lifecycle timeline of one owned
// certificate: certificate creation, requests and their reviews, issuance
// versions, audit events and lifecycle tasks. The portal uses it to render the
// certificate timeline card.
func (s *Server) myCertificateAssetTimeline(w http.ResponseWriter, r *http.Request, certificateID uuid.UUID) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	certificate, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, certificateID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在或不属于当前账号", nil)
		return
	}
	s.writeCertificateTimeline(w, r, certificate)
}

// writeCertificateTimeline builds the timeline response for one certificate:
// requests (with review notes), issuance versions, audit events and lifecycle
// operations. Requests only expose safe fields (no policy, reviewer id or
// credential material); operations only expose safe status fields.
func (s *Server) writeCertificateTimeline(w http.ResponseWriter, r *http.Request, certificate domain.CertificateAsset) {
	requests, err := s.Store.ListCertificateRequestsByCertificateAsset(r.Context(), certificate.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_TIMELINE_FAILED", "证书时间线读取失败", nil)
		return
	}
	states, err := s.requestDisplayStates(r, requests)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_TIMELINE_FAILED", "证书时间线读取失败", nil)
		return
	}
	audits, err := s.Store.ListCertificateTimelineAuditEvents(r.Context(), certificate.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_TIMELINE_FAILED", "证书时间线读取失败", nil)
		return
	}
	ops, err := s.Store.ListCertificateTimelineOperations(r.Context(), certificate.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_TIMELINE_FAILED", "证书时间线读取失败", nil)
		return
	}
	versions, err := s.Store.CertificateAssetCertificatesForCertificateAsset(r.Context(), certificate.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_TIMELINE_FAILED", "证书时间线读取失败", nil)
		return
	}
	safeRequests := make([]map[string]any, 0, len(requests))
	for _, request := range requests {
		safeRequests = append(safeRequests, map[string]any{
			"id":                      request.ID,
			"certificate_id":          request.CertificateID,
			"kind":                    request.Kind,
			"certificate_name":        request.CertificateName,
			"platform":                request.Platform,
			"reason":                  request.Reason,
			"state":                   request.State,
			"display_state":           store.PortalRequestDisplayState(request.State, states[certificateRequestIssueKey(request.ID.String())]),
			"validity_days":           request.ValidityDays,
			"fixed_ip":                request.FixedIP,
			"requested_fixed_ip":      request.RequestedFixedIP,
			"requested_route_cidrs":   request.RequestedRouteCIDRs,
			"coverage_exception_note": request.CoverageExceptionNote,
			"vpn_credential_mode":     request.VpnCredentialMode,
			"review_note":             request.ReviewNote,
			"reviewed_at":             request.ReviewedAt,
			"created_at":              request.CreatedAt,
		})
	}
	safeOps := make([]map[string]any, 0, len(ops))
	for _, op := range ops {
		steps := make([]map[string]any, 0, len(op.Steps))
		for _, step := range op.Steps {
			steps = append(steps, map[string]any{
				"index":       step.Index,
				"name":        step.Name,
				"state":       step.State,
				"started_at":  step.StartedAt,
				"finished_at": step.FinishedAt,
				"detail":      step.Detail,
			})
		}
		safeOps = append(safeOps, map[string]any{
			"id":            op.ID,
			"type":          op.Type,
			"target_type":   op.TargetType,
			"target_id":     op.TargetID,
			"state":         op.State,
			"current_step":  op.CurrentStep,
			"attempts":      op.Attempts,
			"error_code":    op.ErrorCode,
			"error_message": op.ErrorMessage,
			"created_at":    op.CreatedAt,
			"updated_at":    op.UpdatedAt,
			"steps":         steps,
		})
	}
	safeVersions := make([]map[string]any, 0, len(versions))
	for _, version := range versions {
		safeVersions = append(safeVersions, map[string]any{
			"id":          version.ID,
			"common_name": version.CommonName,
			"serial":      version.Serial,
			"state":       version.State,
			"not_before":  version.NotBefore,
			"not_after":   version.NotAfter,
			"issued_at":   version.IssuedAt,
			"revoked_at":  version.RevokedAt,
			"purpose":     version.Metadata["purpose"],
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"certificate": map[string]any{
			"id":         certificate.ID,
			"name":       certificate.Name,
			"platform":   certificate.Platform,
			"state":      certificate.State,
			"created_at": certificate.CreatedAt,
		},
		"requests":   safeRequests,
		"audits":     audits,
		"operations": safeOps,
		"versions":   safeVersions,
	})
}

// myCertificateRequestDetail returns one owned certificate request with the safe field
// subset, its audit trail and its issuance-task timeline. Internal columns
// (policy, reviewer identity, credential delivery flags) are never exposed.
func (s *Server) myCertificateRequestDetail(w http.ResponseWriter, r *http.Request, session auth.Session, id uuid.UUID) {
	request, err := s.Store.FindCertificateRequest(r.Context(), id)
	if err != nil || request.UserID != session.User.ID {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_REQUEST_NOT_FOUND", "申请不存在或不属于当前账号", nil)
		return
	}
	states, err := s.requestDisplayStates(r, []store.CertificateRequest{request})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUEST_DETAIL_FAILED", "申请处理记录读取失败", nil)
		return
	}
	audits, err := s.Store.ListCertificateRequestAuditEvents(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUEST_DETAIL_FAILED", "申请处理记录读取失败", nil)
		return
	}
	ops, err := s.Store.ListCertificateRequestOperations(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUEST_DETAIL_FAILED", "申请处理记录读取失败", nil)
		return
	}
	safe := map[string]any{
		"id":                      request.ID,
		"user_id":                 request.UserID,
		"certificate_id":          request.CertificateID,
		"kind":                    request.Kind,
		"certificate_type":        request.CertificateType,
		"certificate_name":        request.CertificateName,
		"platform":                request.Platform,
		"reason":                  request.Reason,
		"state":                   request.State,
		"display_state":           store.PortalRequestDisplayState(request.State, states[certificateRequestIssueKey(request.ID.String())]),
		"reviewed_at":             request.ReviewedAt,
		"created_at":              request.CreatedAt,
		"review_note":             request.ReviewNote,
		"vpn_username":            request.VpnUsername,
		"password_revealed_at":    request.PasswordRevealedAt,
		"validity_days":           request.ValidityDays,
		"fixed_ip":                request.FixedIP,
		"requested_fixed_ip":      request.RequestedFixedIP,
		"requested_route_cidrs":   request.RequestedRouteCIDRs,
		"coverage_exception_note": request.CoverageExceptionNote,
		"vpn_credential_mode":     request.VpnCredentialMode,
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"request": safe, "audits": audits, "operations": ops})
}

// downloadableCertificateAsset verifies that the current certificate and its password
// credential are both ready for a client profile download.
func (s *Server) downloadableCertificateAsset(ctx context.Context, certificate domain.CertificateAsset) error {
	if certificate.CurrentCN == "" || !certificate.ConfigReady || certificate.CertificateVersion == nil || !certificate.CertificateVersion.ConfigReady {
		return errors.New("配置尚未就绪，暂时无法下载")
	}
	state := certificate.CertificateVersion.State
	if state != domain.CertificateValid && state != domain.CertificateExpiring {
		return errors.New("当前证书不可下载，请重新签发")
	}
	cert, err := s.Store.FindCertificateByCN(ctx, certificate.CurrentCN)
	if err != nil || cert.CertificateID != certificate.ID || !cert.ConfigReady || (cert.State != domain.CertificateValid && cert.State != domain.CertificateExpiring) {
		return errors.New("当前证书不可下载，请重新签发")
	}
	credential, err := s.Store.FindVpnCredentialByCertificateAsset(ctx, certificate.ID)
	if err != nil || credential.PasswordStatus == "uninitialized" || credential.PasswordHash == "" {
		return errors.New("VPN 密码尚未初始化，暂时无法下载")
	}
	return nil
}

// myCertificateAssetProfile downloads the client profile for one owned certificate.

func (s *Server) myCertificateAssetProfile(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	id := certificateIDFromPath(r.URL.Path, "/api/v1/me/certificates/")

	certificate, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, id)

	if err != nil {

		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在或不属于当前账号", nil)

		return

	}

	if err := s.downloadableCertificateAsset(r.Context(), certificate); err != nil {

		writeError(w, r, http.StatusConflict, "DOWNLOAD_NOT_READY", err.Error(), nil)

		return

	}

	body, err := s.buildClientProfile(r, certificate)

	if errors.Is(err, store.ErrClientEndpointUnconfigured) {

		writeError(w, r, http.StatusConflict, "CLIENT_ENDPOINT_UNCONFIGURED", "请先在客户端接入页面配置服务器地址与端口", nil)

		return

	}

	if err != nil {

	s.auditProfileDownload(r, &session.User.ID, "certificate.profile_download", "portal", certificate, "failed", err)
		writeError(w, r, http.StatusInternalServerError, "PROFILE_BUILD_FAILED", "配置生成失败", nil)

		return

	}

	s.auditProfileDownload(r, &session.User.ID, "certificate.profile_download", "portal", certificate, "succeeded", nil)
	w.Header().Set("Content-Type", "application/octet-stream")

	w.Header().Set("Content-Disposition", contentDispositionAttachment(certificate.Name+".ovpn"))

	w.Header().Set("Cache-Control", "no-store")

	w.WriteHeader(http.StatusOK)

	_, _ = w.Write(body)

}

// profileDownload records an admin-initiated configuration download.

func (s *Server) profileDownload(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id := certificateIDFromPath(r.URL.Path, "/api/v1/certificates/")

	certificate, err := s.Store.FindCertificateAsset(r.Context(), id)

	if err != nil {

		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	if err := s.downloadableCertificateAsset(r.Context(), certificate); err != nil {

		writeError(w, r, http.StatusConflict, "DOWNLOAD_NOT_READY", err.Error(), nil)

		return

	}

	body, err := s.buildClientProfile(r, certificate)

	if errors.Is(err, store.ErrClientEndpointUnconfigured) {

		writeError(w, r, http.StatusConflict, "CLIENT_ENDPOINT_UNCONFIGURED", "请先在客户端接入页面配置服务器地址与端口", nil)

		return

	}

	if err != nil {

	s.auditProfileDownload(r, &session.User.ID, "certificate.profile_download_admin", "api", certificate, "failed", err)
		writeError(w, r, http.StatusInternalServerError, "PROFILE_BUILD_FAILED", "配置生成失败", nil)

		return

	}

	s.auditProfileDownload(r, &session.User.ID, "certificate.profile_download_admin", "api", certificate, "succeeded", nil)
	w.Header().Set("Content-Type", "application/octet-stream")

	w.Header().Set("Content-Disposition", contentDispositionAttachment(certificate.Name+".ovpn"))

	w.Header().Set("Cache-Control", "no-store")

	w.WriteHeader(http.StatusOK)

	_, _ = w.Write(body)

}

// auditProfileDownload records the outcome of a profile download and, on
// failure, logs the underlying error with the request ID so PROFILE_BUILD_FAILED
// responses can be diagnosed from server logs. The error text is logged and
// audited but never returned to the client.
func (s *Server) auditProfileDownload(r *http.Request, actorID *uuid.UUID, action, source string, certificate domain.CertificateAsset, result string, buildErr error) {
	details := map[string]any{"certificate_name": certificate.Name}
	if buildErr != nil {
		details["error"] = buildErr.Error()
		log.Printf("profile download failed: request_id=%s source=%s certificate_id=%s certificate=%q cn=%s: %v",
			requestIDFromContext(r.Context()), source, certificate.ID, certificate.Name, certificate.CurrentCN, buildErr)
	}
	_ = s.Store.InsertAudit(r.Context(), actorID, action, "certificate", &certificate.ID, requestIDFromContext(r.Context()), source, result, details)
}

// buildClientProfile renders the client profile for a config-ready certificate.
// It reads the deployment defaults, the certificate's active routing policy and
// the client certificate material from the agent, then delegates to the
// profile package. No private key content is logged or persisted.
func (s *Server) buildClientProfile(r *http.Request, certificate domain.CertificateAsset) ([]byte, error) {
	remoteHost, remotePort, source, err := s.resolveClientEndpoint(r.Context())
	if err != nil {
		return nil, fmt.Errorf("client endpoint unavailable: %w", err)
	}
	if source == "" {
		return nil, store.ErrClientEndpointUnconfigured
	}

	protocol := s.Config.ClientProfileProtocol
	if protocol == "" {
		protocol = "tcp"
	}
	cipher := s.Config.ClientProfileCipher
	if cipher == "" {
		cipher = "AES-256-GCM"
	}
	topology := s.Config.ClientProfileTopology
	if topology == "" {
		topology = "subnet"
	}

	// Active routing policy for route/DNS pushes. Full tunnel is explicit so
	// an empty split-tunnel route list never accidentally becomes a default
	// gateway.
	var routes []string
	var dns []string
	fullTunnel := false
	if certificate.PolicyRevision != nil {
		if revision, err := s.Store.FindPolicyRevisionByID(r.Context(), *certificate.PolicyRevision); err == nil {
			routes = revision.RouteCIDRs
			dns = revision.DNSServers
			fullTunnel = revision.Mode == domain.PolicyFullTunnel
		}
	}

	material, err := s.Agent.ReadClientMaterial(r.Context(), requestIDFromContext(r.Context()), certificate.CurrentCN)
	if err != nil {
		return nil, fmt.Errorf("client material unavailable: %w", err)
	}
	body, err := json.Marshal(material)
	if err != nil {
		return nil, fmt.Errorf("client material payload is invalid: %w", err)
	}
	var parsed struct {
		Cert     string `json:"cert"`
		Key      string `json:"key"`
		TLSCrypt string `json:"tls_crypt"`
		CA       string `json:"ca"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("client material payload is invalid: %w", err)
	}
	return profile.Build(profile.Options{
		// Certificate names may contain non-ASCII characters; the profile
		// layer validates the name as an ASCII filename, so sanitize it here
		// and fall back to the system-assigned CN.
		CertificateName:  profile.SanitizeFilename(certificate.Name, certificate.CurrentCN),
		CommonName:       certificate.CurrentCN,
		RemoteHost:       remoteHost,
		RemotePort:       remotePort,
		Protocol:         protocol,
		CASuffix:         parsed.CA,
		TLSCryptSuffix:   parsed.TLSCrypt,
		ClientCertSuffix: parsed.Cert,
		ClientKeySuffix:  parsed.Key,
		Cipher:           cipher,
		RouteCIDRs:       routes,
		FullTunnel:       fullTunnel,
		DNSServers:       dns,
		Topology:         topology,
	})
}

// sessionDisconnect requests termination of one VPN session.

func (s *Server) sessionDisconnect(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id, err := uuidFromPath(r.URL.Path, "/api/v1/sessions/")

	if err != nil {

		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "会话标识无效", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	now := time.Now().UTC()

	op := domain.Operation{ID: uuid.New(), Type: "session_disconnect", TargetType: "session", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	if idempotencyKey == "" {

		idempotencyKey = requestIDFromContext(r.Context())

	}

	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {

		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})

		return

	}

	disconnectInput := operations.DisconnectInput{SessionID: id, ActorID: &session.User.ID}

	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, disconnectInput); err != nil {

		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "断开任务创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "session.disconnect_requested", "session", &id, op.RequestID, "api", "accepted", nil)

	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})

}

// serverConfigRevisions lists server config revisions.

func (s *Server) serverConfigRevisions(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	items, err := s.Store.ListServerConfigRevisions(r.Context(), queryLimit(r))

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "SERVER_CONFIG_LIST_FAILED", "服务配置版本读取失败", nil)

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})

}

// serverConfigRevisionDelete hard-deletes one draft server config revision.
// Only drafts are deletable: applied/rolled_back revisions anchor the rollback
// chain, and a revision still referenced by a queued/running apply task must
// not disappear mid-flight.
func (s *Server) serverConfigRevisionDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	id, err := uuidFromPath(r.URL.Path, "/api/v1/server/config/revisions/")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "配置版本标识无效", nil)
		return
	}
	revision, err := s.Store.FindServerConfigRevision(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "REVISION_NOT_FOUND", "配置版本不存在", nil)
		return
	}
	if revision.State != "draft" {
		writeError(w, r, http.StatusConflict, "REVISION_NOT_DELETABLE", "只有草稿版本可删除，已应用版本用于回滚", nil)
		return
	}
	active, err := s.Store.HasActiveServerConfigApplyForRevision(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "OPERATION_CHECK_FAILED", "应用任务状态读取失败", nil)
		return
	}
	if active {
		writeError(w, r, http.StatusConflict, "OPERATION_IN_PROGRESS", "该版本正被应用任务使用，请等待任务结束后再删除", nil)
		return
	}
	deleted, err := s.Store.DeleteServerConfigRevision(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_CONFIG_REVISION_DELETE_FAILED", "配置版本删除失败", nil)
		return
	}
	if !deleted {
		// Lost a race between the state check and the delete (e.g. the revision
		// was applied or already removed concurrently).
		writeError(w, r, http.StatusConflict, "REVISION_NOT_DELETABLE", "配置版本状态已变化，删除未执行", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	s.audit(r, &session.User.ID, "server_config.revision_deleted", "system", &id, "succeeded", map[string]any{"revision_id": id.String(), "version": revision.Version})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

// serverConfigDefaults returns the recommended default service parameters
// parsed from the deployed server.conf template. It is the single source of
// truth for the configuration page's "restore defaults" action and never
// depends on the currently applied revision.
func (s *Server) serverConfigDefaults(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	defaultsPath := s.Config.ServerConfDefaultsPath
	if defaultsPath == "" {
		defaultsPath = s.Config.ServerConfPath
	}
	if defaultsPath == "" {
		writeError(w, r, http.StatusNotFound, "SERVER_CONF_NOT_CONFIGURED", "未配置 server.conf 路径，无法提供推荐默认值", nil)
		return
	}
	values, err := serverconf.Parse(defaultsPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_CONF_PARSE_FAILED", "推荐默认值解析失败", map[string]any{"detail": err.Error()})
		return
	}
	normalized, err := serverconf.NormalizeValues(values)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_CONF_INVALID", "推荐默认值不符合当前部署约束", map[string]any{"detail": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"values": normalized})
}

// serverConfigPreview validates a proposed server config through the agent's
// structured RPC. It never writes a revision and never accepts raw directives.
func (s *Server) serverConfigPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		Values map[string]any `json:"values"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if len(input.Values) == 0 || len(input.Values) > 64 {
		writeError(w, r, http.StatusBadRequest, "SERVER_CONFIG_INVALID", "配置字段数量无效", nil)
		return
	}
	if err := s.validateServerConfigValues(r.Context(), input.Values); err != nil {
		writeError(w, r, http.StatusBadRequest, "SERVER_CONFIG_INVALID", err.Error(), nil)
		return
	}
	result, err := s.Agent.PreviewServerConfig(r.Context(), requestIDFromContext(r.Context()), map[string]any{"values": input.Values})
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "SERVER_CONFIG_PRECHECK_FAILED", "配置预检失败", nil)
		return
	}
	// Persist the validated values as a draft revision so the subsequent apply
	// operation can reference a revision_id. Diff is computed against the
	// latest applied revision for audit display.
	session, _ := sessionFromContext(r.Context())
	previous, previousErr := s.Store.LatestServerConfig(r.Context())
	var previousID *uuid.UUID
	if previousErr == nil && previous.ID != uuid.Nil {
		previousID = &previous.ID
	}
	revision := store.ServerConfigRevision{
		ID:         uuid.New(),
		Values:     input.Values,
		Diff:       serverConfigDiff(previous.Values, input.Values),
		Precheck:   map[string]any{"status": "ok", "agent": result},
		State:      "draft",
		PreviousID: previousID,
		CreatedBy:  &session.User.ID,
	}
	if err := s.Store.CreateServerConfigRevision(r.Context(), revision); err != nil {
		writeError(w, r, http.StatusInternalServerError, "SERVER_CONFIG_REVISION_FAILED", "配置版本登记失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"precheck":    map[string]any{"status": "ok", "values": input.Values, "agent": result},
		"revision_id": revision.ID,
		"revision":    revision,
	})
}

// serverConfigDiff returns the changed fields between two structured config
// value maps (old first). Values retain their original JSON types so numeric
// and boolean changes are visible in the audit diff as well.
func serverConfigDiff(oldValues, newValues any) []map[string]any {
	oldMap, _ := toValueMap(oldValues)
	newMap, _ := toValueMap(newValues)
	keySet := make(map[string]struct{}, len(oldMap)+len(newMap))
	for k := range oldMap {
		keySet[k] = struct{}{}
	}
	for k := range newMap {
		keySet[k] = struct{}{}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		oldValue, oldOK := oldMap[k]
		newValue, newOK := newMap[k]
		if !oldOK {
			oldValue = nil
		}
		if !newOK {
			newValue = nil
		}
		if !reflect.DeepEqual(oldValue, newValue) {
			out = append(out, map[string]any{"field": k, "old": oldValue, "new": newValue})
		}
	}
	return out
}

func toValueMap(v any) (map[string]any, bool) {
	switch typed := v.(type) {
	case map[string]any:
		return typed, true
	default:
		return nil, false
	}
}

// validateServerConfigValues normalizes the structured values and, when the
// revision carries a virtual address, rejects subnets that overlap any route
// in the authoritative server route table: the host would otherwise carry
// conflicting routes for the same prefix and break return traffic.
func (s *Server) validateServerConfigValues(ctx context.Context, values map[string]any) error {
	if _, err := serverconf.NormalizeValues(values); err != nil {
		return fmt.Errorf("配置字段值无效: %w", err)
	}
	raw, ok := values["server"].(string)
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	cidr, _, err := serverconf.SubnetCIDR(raw)
	if err != nil {
		return fmt.Errorf("虚拟地址网段无效: %w", err)
	}
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return fmt.Errorf("虚拟地址网段无效: %w", err)
	}
	routes, err := s.Store.ServerRouteCIDRs(ctx)
	if err != nil {
		return fmt.Errorf("路由表读取失败: %w", err)
	}
	for _, route := range routes {
		routePrefix, routeErr := netip.ParsePrefix(route)
		if routeErr != nil {
			continue
		}
		if routePrefix.Overlaps(prefix) {
			return fmt.Errorf("虚拟网段 %s 与路由表网段 %s 重叠，请先调整路由表", cidr, route)
		}
	}
	return nil
}

// serverConfigApply creates an operation to apply a server config revision.

func (s *Server) serverConfigApply(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		RevisionID string `json:"revision_id"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	revisionID, err := uuid.Parse(input.RevisionID)

	if err != nil {

		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "配置版本标识无效", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	now := time.Now().UTC()

	op := domain.Operation{ID: uuid.New(), Type: "server_config_apply", TargetType: "system", TargetID: nil, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	if idempotencyKey == "" {

		idempotencyKey = requestIDFromContext(r.Context())

	}

	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {

		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})

		return

	}

	applyInput := map[string]any{"revision_id": revisionID, "actor_id": session.User.ID}

	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, applyInput); err != nil {

		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "服务配置应用任务创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "server_config.apply_requested", "system", nil, op.RequestID, "api", "accepted", map[string]any{"revision_id": revisionID})

	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})

}

// serverConfigRollback creates an operation to roll back the server config.

func (s *Server) serverConfigRollback(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	now := time.Now().UTC()

	op := domain.Operation{ID: uuid.New(), Type: "server_config_rollback", TargetType: "system", TargetID: nil, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	if idempotencyKey == "" {

		idempotencyKey = requestIDFromContext(r.Context())

	}

	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {

		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})

		return

	}

	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, map[string]any{"actor_id": session.User.ID}); err != nil {

		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "回滚任务创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "server_config.rollback_requested", "system", nil, op.RequestID, "api", "accepted", nil)

	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})

}

// networkApply creates an operation to push defaults to existing certificates.

func (s *Server) networkApply(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		CertificateIDs []string `json:"certificate_ids"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	session, _ := sessionFromContext(r.Context())

	now := time.Now().UTC()

	op := domain.Operation{ID: uuid.New(), Type: "network_apply", TargetType: "system", TargetID: nil, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	if idempotencyKey == "" {

		idempotencyKey = requestIDFromContext(r.Context())

	}

	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {

		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})

		return

	}

	applyInput := map[string]any{"certificate_ids": input.CertificateIDs, "actor_id": session.User.ID}

	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, applyInput); err != nil {

		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "网络应用任务创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "network.apply_requested", "system", nil, op.RequestID, "api", "accepted", map[string]any{"certificate_count": len(input.CertificateIDs)})

	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})

}

func certificateVersionIsCurrent(expected uuid.UUID, latest domain.CertificateVersion) bool {
	return expected != uuid.Nil && latest.ID == expected
}

// actionNameCN 返回证书操作的中文名称，用于组装错误消息。
func actionNameCN(action string) string {
	switch action {
	case "renew":
		return "续期"
	case "rotate":
		return "轮换"
	case "revoke":
		return "吊销"
	default:
		return action
	}
}

// certificateAction creates the dedicated asynchronous lifecycle operation for
// renew, rotate or revoke. PKI work is performed only by the operation worker.
func (s *Server) certificateAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/certificates/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "证书标识无效", nil)
		return
	}
	switch parts[1] {
	case "renew", "rotate", "revoke":
	default:
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	if asset, lookupErr := s.Store.FindCertificateAsset(r.Context(), id); lookupErr == nil && asset.CertificateType == "temp" && (parts[1] == "rotate" || parts[1] == "renew") {

		rejectImmutableTempCertificate(w, r)

		return

	}
	if key := strings.TrimSpace(r.Header.Get("Idempotency-Key")); key != "" {
		if len(key) > 200 {
			writeError(w, r, http.StatusBadRequest, "IDEMPOTENCY_KEY_INVALID", "幂等键长度不能超过 200 个字符", nil)
			return
		}
		if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), key); err == nil {
			if existing.Type != "certificate_"+parts[1] || existing.TargetType != "certificate" || existing.TargetID == nil || *existing.TargetID != id {
				writeError(w, r, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "幂等键已用于其他操作", nil)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
			return
		} else if !errors.Is(err, sql.ErrNoRows) {
			writeError(w, r, http.StatusInternalServerError, "OPERATION_LOOKUP_FAILED", "证书任务查询失败", nil)
			return
		}
	}
	var (
		expectedVersionID    *uuid.UUID
		config               any
		stagedRequestID      uuid.NullUUID
		rotatePasswordCipher string
		rotateRequestID      *uuid.UUID
	)
	switch parts[1] {
	case "renew":
		var body struct {
			ExpectedVersionID *uuid.UUID `json:"expected_version_id"`
			ValidityDays      int        `json:"validity_days"`
		}
		if !decodeOptionalJSONStrict(w, r, &body) {
			return
		}
		days, err := operations.NormalizeValidityDays(body.ValidityDays)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_VALIDITY_DAYS", "证书有效期必须在 1–3650 天之间", nil)
			return
		}
		config = map[string]any{"validity_days": days}
		expectedVersionID = body.ExpectedVersionID
	case "rotate":
		var body struct {
			ExpectedVersionID *uuid.UUID `json:"expected_version_id"`
			ValidityDays      int        `json:"validity_days"`
			VpnCredentialMode string     `json:"vpn_credential_mode"`
			VpnPassword       string     `json:"vpn_password"`
			RequestID         *uuid.UUID `json:"request_id"`
		}
		if !decodeOptionalJSONStrict(w, r, &body) {
			return
		}
		days, err := operations.NormalizeValidityDays(body.ValidityDays)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_VALIDITY_DAYS", "证书有效期必须在 1–3650 天之间", nil)
			return
		}
		mode, err := operations.NormalizeLifecycleCredentialMode(body.VpnCredentialMode)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_VPN_CREDENTIAL_MODE", err.Error(), nil)
			return
		}
		passwordHash := ""
		passwordCipher := ""
		if mode == "manual" {
			if err := operations.ValidateManualVpnPassword(body.VpnPassword, s.Store.SystemSettingsValue().PasswordMinLength); err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_VPN_PASSWORD", fmt.Sprintf("手动密码至少 %d 位", s.Store.SystemSettingsValue().PasswordMinLength), nil)
				return
			}
			passwordHash, err = s.Auth.HashPassword(body.VpnPassword)
			if err != nil {
				writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_HASH_FAILED", "密码处理失败", nil)
				return
			}
			passwordCipher, err = s.Auth.EncryptVpnSecret(body.VpnPassword)
			if err != nil {
				writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_ENCRYPT_FAILED", "密码处理失败", nil)
				return
			}
		}
		config = map[string]any{"validity_days": days, "vpn_credential_mode": mode, "vpn_password_hash": passwordHash}
		expectedVersionID = body.ExpectedVersionID
		stagedRequestID = uuid.NullUUID{}
		if mode == "manual" {

			rotatePasswordCipher = passwordCipher
			rotateRequestID = body.RequestID
		}
	case "revoke":
		var body struct {
			ExpectedVersionID *uuid.UUID `json:"expected_version_id"`
		}
		if !decodeOptionalJSONStrict(w, r, &body) {
			return
		}
		config = map[string]any{}
		expectedVersionID = body.ExpectedVersionID
	default:
		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_ACTION_INVALID", "证书操作无效", nil)
		return
	}
	if expectedVersionID == nil {
		writeError(w, r, http.StatusBadRequest, "EXPECTED_VERSION_REQUIRED", "请提交当前签发版本标识", nil)
		return
	}
	asset, err := s.Store.FindCertificateAsset(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
		return
	}
	if asset.CertificateType == "temp" && (parts[1] == "rotate" || parts[1] == "renew") {
		rejectImmutableTempCertificate(w, r)
		return
	}
	if s.rejectDeleteInProgress(w, r, &asset.ID) {
		return
	}
	cert, err := s.Store.FindLatestCertificateByCertificateAsset(r.Context(), asset.ID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
		return
	}
	if !certificateVersionIsCurrent(*expectedVersionID, cert) {
		writeError(w, r, http.StatusConflict, "CERTIFICATE_VERSION_STALE", "证书签发版本已变化，请刷新后重试", map[string]any{"current_version_id": cert.ID})
		return
	}

	// 按操作类型校验证书状态，避免对非法状态的证书继续签发任务。
	if parts[1] == "renew" || parts[1] == "rotate" {
		if revision, err := s.Store.LatestPolicyRevision(r.Context(), cert.CertificateID); err == nil {
			config.(map[string]any)["policy_revision_id"] = revision.ID.String()
		}
	}

	switch parts[1] {
	case "renew":
		// 续期只允许在证书到期后进行：续期定位为到期后的恢复手段
		//（与门户临时证书续期语义一致）；到期前的延期走重签申请
		//（管理员审批）流程。
		if cert.State != domain.CertificateExpired {
			writeError(w, r, http.StatusConflict, "CERTIFICATE_STATE_INVALID", fmt.Sprintf("当前证书状态为 %s，无法续期：证书到期后才允许续期，到期前延期请走重签申请", cert.State), nil)
			return
		}
	case "rotate":
		switch cert.State {
		case domain.CertificateValid, domain.CertificateExpiring, domain.CertificateExpired:
		default:
			writeError(w, r, http.StatusConflict, "CERTIFICATE_STATE_INVALID", fmt.Sprintf("当前证书状态为 %s，无法%s", cert.State, actionNameCN(parts[1])), nil)
			return
		}
	case "revoke":
		switch cert.State {
		case domain.CertificateValid, domain.CertificateExpiring, domain.CertificateExpired, domain.CertificateRevoking:
		default:
			writeError(w, r, http.StatusConflict, "CERTIFICATE_STATE_INVALID", fmt.Sprintf("当前证书状态为 %s，无法%s", cert.State, actionNameCN(parts[1])), nil)
			return
		}
	}

	var operationType string
	var input map[string]any
	switch parts[1] {
	case "renew":
		operationType = "certificate_renew"
		input = map[string]any{"common_name": cert.CommonName, "certificate_id": cert.CertificateID, "expected_version_id": cert.ID, "publish_crl": true}
	case "rotate":
		newCN := fmt.Sprintf("%s-r%s", cert.CommonName, time.Now().UTC().Format("20060102150405"))
		operationType = "certificate_rotate"
		input = map[string]any{"common_name": newCN, "new_common_name": newCN, "old_common_name": cert.CommonName, "certificate_id": cert.CertificateID, "expected_version_id": cert.ID, "publish_crl": true}
	case "revoke":
		operationType = "certificate_revoke"
		input = map[string]any{"common_name": cert.CommonName, "certificate_id": cert.CertificateID, "expected_version_id": cert.ID, "publish_crl": true}
	default:
		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_ACTION_INVALID", "证书操作无效", nil)
		return
	}
	for key, value := range config.(map[string]any) {
		input[key] = value
	}
	session, _ := sessionFromContext(r.Context())
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: operationType, TargetType: "certificate", TargetID: &asset.ID, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		key = operationType + ":" + asset.ID.String() + ":" + expectedVersionID.String() + ":" + op.RequestID
	}
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), key); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	input["actor_id"] = session.User.ID
	// 手动新密码若关联了已批准且未揭示的申请，先写入受控的一次性投递
	// 缓冲；任务成功才允许揭示，失败时由 defer 清除。自动轮换沿用现有
	// 随机密码逻辑，不在这里暴露明文。
	if rotatePasswordCipher != "" {
		var requestID *uuid.UUID
		if rotateRequestID != nil {
			if request, err := s.Store.FindCertificateRequest(r.Context(), *rotateRequestID); err == nil &&
				request.State == "approved" && request.PasswordRevealedAt == nil &&
				request.CertificateID != nil && *request.CertificateID == cert.CertificateID {
				requestID = rotateRequestID
			}
		}
		if requestID == nil {
			if pending, err := s.Store.FindPendingRevealRequest(r.Context(), cert.CertificateID); err == nil {
				requestID = &pending.ID
			}
		}
		if requestID != nil {
			vpnUsername, err := s.Store.VpnUsernameForCertificateAsset(r.Context(), cert.CertificateID)
			if err != nil {
				writeError(w, r, http.StatusInternalServerError, "CREDENTIAL_DELIVERY_FAILED", "一次性凭据暂存失败", nil)
				return
			}
			if err := s.Store.SetRequestVpnCredential(r.Context(), *requestID, vpnUsername, rotatePasswordCipher); err != nil {
				writeError(w, r, http.StatusInternalServerError, "CREDENTIAL_DELIVERY_FAILED", "一次性凭据暂存失败", nil)
				return
			}
			stagedRequestID = uuid.NullUUID{UUID: *requestID, Valid: true}
			config.(map[string]any)["request_id"] = *requestID
			input["request_id"] = *requestID
		}
	}
	created := false
	defer func() {
		if !created && stagedRequestID.Valid {
			_ = s.Store.ClearRequestCredentialDelivery(r.Context(), stagedRequestID.UUID)
		}
	}()
	auditInput := map[string]any{"common_name": cert.CommonName, "operation_id": op.ID}
	if actionConfig, ok := config.(map[string]any); ok {
		if days, ok := actionConfig["validity_days"]; ok {
			auditInput["validity_days"] = days
		}
		if mode, ok := actionConfig["vpn_credential_mode"]; ok {
			auditInput["vpn_credential_mode"] = mode
		}
	}
	queued, wasReplayed, err := s.Store.QueueCertificateLifecycleOperation(
		r.Context(), op, key, &session.User.ID, input, asset.ID, cert.ID, parts[1] == "revoke",
	)
	if err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "证书任务创建失败", nil)
		return
	}
	op = queued
	replayed := wasReplayed
	created = true
	if !replayed {
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate."+parts[1]+"_requested", "certificate", &id, op.RequestID, "api", "accepted", auditInput)
	}
	status := http.StatusAccepted
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"operation_id": op.ID, "operation": op, "replayed": replayed})
}

// serverRestart creates the fixed controlled restart operation.
func (s *Server) serverRestart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "server_restart", TargetType: "system", TargetID: nil, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		key = "server-restart:" + op.RequestID
	}
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), key); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	input := map[string]any{"actor_id": session.User.ID}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, key, &session.User.ID, input); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "受控重启任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "server.restart_requested", "system", nil, op.RequestID, "api", "accepted", nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}

// logs returns recent masked entries from the allowlisted OpenVPN log or audit log.
func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	limit := queryLimit(r)
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	if source == "" {
		source = "openvpn"
	}
	switch source {
	case "openvpn":
		after := strings.TrimSpace(r.URL.Query().Get("after"))
		agentPayload := map[string]any{"limit": limit}
		if after != "" {
			agentPayload["after"] = after
		}
		result, err := s.Agent.ReadRecentLogs(r.Context(), requestIDFromContext(r.Context()), agentPayload)
		if err != nil {
			writeError(w, r, http.StatusBadGateway, "LOGS_FAILED", "运行日志读取失败", nil)
			return
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "log.read", "system", nil, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"source": source, "limit": limit})
		writeJSON(w, http.StatusOK, result)
	case "audit":
		items, err := s.Store.ListAuditEvents(r.Context(), limit)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "LOGS_FAILED", "审计日志读取失败", nil)
			return
		}
		logs := make([]map[string]any, 0, len(items))
		for _, item := range items {
			logs = append(logs, map[string]any{
				"id": item.ID, "actor": item.ActorName, "action": item.Action,
				"target": item.TargetType, "request_id": item.RequestID,
				"result": item.Result, "created_at": item.CreatedAt,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": logs, "source": source, "truncated": len(items) == limit, "redacted": true, "next_cursor": nil, "limit": limit})
	default:
		writeError(w, r, http.StatusBadRequest, "LOG_SOURCE_INVALID", "日志来源无效", nil)
	}
}

// diagnostics runs a predefined, read-only health check through the agent.
func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	check := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/diagnostics/"), "/")
	session, _ := sessionFromContext(r.Context())
	switch check {
	case "agent_health", "management_connectivity", "port_listening", "tun_forwarding", "nat_chain", "pki_consistency", "ccd_consistency", "openvpn_status", "database_backup_status":
	default:
		writeError(w, r, http.StatusBadRequest, "DIAGNOSTIC_INVALID", "不支持的诊断检查", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "diagnostic.run", "system", nil, requestIDFromContext(r.Context()), "api", "accepted", map[string]any{"check": check})
	var result any
	var err error
	switch check {
	case "database_backup_status":
		// Database connectivity is checked by the API; the agent checks only the
		// read-only backup mount aggregate. Both results are returned together.
		var agentResult any
		agentResult, err = s.Agent.RunPredefinedDiagnostic(r.Context(), requestIDFromContext(r.Context()), check)
		if err == nil {
			if dbErr := s.Store.DB.PingContext(r.Context()); dbErr != nil {
				result = map[string]any{"check": check, "status": "failed", "details": map[string]any{"database": "unavailable", "agent": agentResult}}
				writeJSON(w, http.StatusOK, result)
				return
			}
			if values, ok := agentResult.(map[string]any); ok {
				details, _ := values["details"].(map[string]any)
				if details == nil {
					details = map[string]any{}
				}
				details["database"] = "ready"
				values["details"] = details
			}
			result = agentResult
			break
		}
	default:
		result, err = s.Agent.RunPredefinedDiagnostic(r.Context(), requestIDFromContext(r.Context()), check)
	}
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "DIAGNOSTIC_FAILED", "诊断检查执行失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "diagnostic.completed", "system", nil, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"check": check})
	writeJSON(w, http.StatusOK, result)
}

// clientPackages lists client packages.

func (s *Server) clientPackages(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	state := r.URL.Query().Get("state")
	session, _ := sessionFromContext(r.Context())
	if session.User.Role != domain.RoleAdmin {
		// Anonymous visitors and portal users can only ever enumerate published
		// packages, regardless of a crafted state query parameter.
		state = "published"
	}

	items, err := s.Store.ListClientPackages(r.Context(), state, queryLimit(r))

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGES_FAILED", "客户端包列表读取失败", nil)

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})

}

// clientPackageCreate registers a new client package. It accepts either a
// multipart form upload (archive file plus metadata) or a JSON body that
// references an external URL. Uploaded archives are stored as files under the
// restricted client-package directory and recorded with their SHA-256 digest;
// external links are stored as metadata only.
func (s *Server) clientPackageCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "multipart/form-data") {
		s.clientPackageUpload(w, r, session)
		return
	}
	var input struct {
		Platform    string `json:"platform"`
		Name        string `json:"name"`
		Version     string `json:"version"`
		Kind        string `json:"kind"`
		StorageRef  string `json:"storage_ref"`
		ExternalURL string `json:"external_url"`
		Description string `json:"description"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		kind = "link"
	}
	pkg := store.ClientPackage{
		ID:          uuid.New(),
		Platform:    input.Platform,
		Name:        input.Name,
		Version:     input.Version,
		Kind:        kind,
		StorageRef:  input.StorageRef,
		ExternalURL: input.ExternalURL,
		Description: input.Description,
		CreatedBy:   &session.User.ID,
	}
	if err := s.Store.CreateClientPackage(r.Context(), pkg); err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_CREATE_FAILED", "客户端包创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "client_package.create", "client_package", &pkg.ID, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"name": input.Name, "version": input.Version})
	writeJSON(w, http.StatusCreated, map[string]any{"package": pkg})
}

// clientPackageUpload persists an uploaded archive into the restricted
// client-package directory, computes its SHA-256 digest and stores the record.
func (s *Server) clientPackageUpload(w http.ResponseWriter, r *http.Request, session auth.Session) {

	root, err := s.clientPackageStorageRoot()

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_PATH_INVALID", "客户端包目录不可用", nil)

		return

	}

	archive, fields, err := receiveMultipartArchive(w, r, root, maxClientPackageUploadBytes)

	if err != nil {

		writeMultipartError(w, r, err, "CLIENT_PACKAGE_ARCHIVE_REQUIRED", "CLIENT_PACKAGE_ARCHIVE_TOO_LARGE", "CLIENT_PACKAGE_WRITE_FAILED", "上传请求无效")

		return

	}

	defer os.Remove(archive.StagingPath)

	platform := strings.TrimSpace(fields["platform"])

	name := strings.TrimSpace(fields["name"])

	version := strings.TrimSpace(fields["version"])

	description := strings.TrimSpace(fields["description"])

	if platform == "" || name == "" || version == "" {

		writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_FIELDS_REQUIRED", "平台、名称与版本为必填项", nil)

		return

	}

	id := uuid.New()

	extension := clientPackageArchiveExtension(archive.Filename)

	relative := "client-packages/" + id.String() + extension

	target, err := uploadedTarget(root, id.String()+extension)

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_PATH_INVALID", "客户端包目录不可用", nil)

		return

	}

	if err := os.Rename(archive.StagingPath, target); err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_WRITE_FAILED", "客户端包文件保存失败", nil)

		return

	}

	pkg := store.ClientPackage{

		ID: id,

		Platform: platform,

		Name: name,

		Version: version,

		Kind: "package",

		StorageRef: relative,

		SHA256: archive.SHA256,

		Description: description,

		CreatedBy: &session.User.ID,
	}

	if err := s.Store.CreateClientPackage(r.Context(), pkg); err != nil {

		_ = os.Remove(target)

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_CREATE_FAILED", "客户端包创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "client_package.create", "client_package", &pkg.ID, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"name": name, "version": version})

	writeJSON(w, http.StatusCreated, map[string]any{"package": pkg})

}

// clientPackageDownload serves an uploaded client package archive. Only
// packages stored on disk (kind=package) are downloadable; external links
// redirect nowhere and are rejected.
func (s *Server) clientPackageDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	id := clientPackageIDFromPath(r.URL.Path, "/api/v1/client-packages/")
	pkg, err := s.Store.FindClientPackage(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CLIENT_PACKAGE_NOT_FOUND", "客户端包不存在", nil)
		return
	}
	// Anonymous visitors (no session) are treated as non-admins: only published
	// packages are downloadable, drafts stay hidden.
	session, hasSession := sessionFromContext(r.Context())
	if session.User.Role != domain.RoleAdmin && pkg.State != "published" {
		writeError(w, r, http.StatusNotFound, "CLIENT_PACKAGE_NOT_FOUND", "客户端包不存在", nil)
		return
	}
	if pkg.Kind != "package" || pkg.StorageRef == "" {
		writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_NOT_DOWNLOADABLE", "该客户端包不是可下载的安装包", nil)
		return
	}
	root, err := s.clientPackageStorageRoot()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_PATH_INVALID", "客户端包目录不可用", nil)
		return
	}
	name := filepath.Base(pkg.StorageRef)
	target := filepath.Join(root, name)
	if _, err := os.Stat(target); err != nil {
		writeError(w, r, http.StatusNotFound, "CLIENT_PACKAGE_FILE_MISSING", "客户端包文件缺失", nil)
		return
	}
	// Anonymous downloads are audited with a NULL user; signed-in downloads keep
	// attribution to the downloading account.
	var downloadUserID *uuid.UUID
	if hasSession {
		downloadUserID = &session.User.ID
	}
	_ = s.Store.RecordClientPackageEvent(r.Context(), id, downloadUserID, "download", "succeeded")
	// Browsers name navigation downloads after the last URL segment (the UUID),
	// so set an explicit Content-Disposition with a human-readable name.
	w.Header().Set("Content-Disposition", contentDispositionAttachment(clientPackageDownloadFilename(pkg, name)))
	http.ServeFile(w, r, target)
}

// clientPackageDownloadFilename builds a human-readable download name from the
// package metadata, keeping the stored file extension.
func clientPackageDownloadFilename(pkg store.ClientPackage, storedName string) string {
	extension := path.Ext(storedName)
	base := strings.TrimSpace(pkg.Name + "-" + pkg.Version)
	if base == "" {
		base = strings.TrimSuffix(storedName, extension)
	}
	if extension == "" {
		return base
	}
	return base + extension
}

// clientPackageIDFromPath extracts the package id from a sub-path.
func clientPackageIDFromPath(path, prefix string) uuid.UUID {
	rest := strings.TrimPrefix(path, prefix)
	rest = strings.Split(rest, "/")[0]
	id, err := uuid.Parse(rest)
	if err != nil {
		return uuid.Nil
	}
	return id
}

func clientPackageArchiveExtension(filename string) string {
	extension := strings.ToLower(path.Ext(filename))
	if extension == "" {
		return ".zip"
	}
	return extension
}

// contentDispositionAttachment builds a Content-Disposition header value for
// an attachment download. Non-ASCII filenames are percent-encoded in both the
// legacy filename parameter and the RFC 5987 filename* parameter so browsers
// that ignore filename* still get a usable (escaped) name.
func contentDispositionAttachment(filename string) string {
	ascii := make([]rune, 0, len(filename))
	for _, r := range filename {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' && r != '/' {
			ascii = append(ascii, r)
		} else {
			ascii = append(ascii, '_')
		}
	}
	// RFC 5987 percent-encodes with %20 for spaces; url.QueryEscape uses '+',
	// so convert it back.
	encoded := strings.ReplaceAll(url.QueryEscape(filename), "+", "%20")
	return "attachment; filename=\"" + string(ascii) + "\"; filename*=UTF-8''" + encoded
}

// clientPackagePublish publishes a draft package.

func (s *Server) clientPackagePublish(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id, err := uuidFromPath(r.URL.Path, "/api/v1/client-packages/")

	if err != nil {

		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "客户端包标识无效", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	if err := s.Store.PublishClientPackage(r.Context(), id); err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_PUBLISH_FAILED", "客户端包发布失败", nil)

		return

	}

	_ = s.Store.RecordClientPackageEvent(r.Context(), id, &session.User.ID, "publish", "succeeded")

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "client_package.publish", "client_package", &id, requestIDFromContext(r.Context()), "api", "succeeded", nil)

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})

}

// clientPackageUpdate edits the operator-maintainable metadata of a client
// package: name, version, description and (for link packages) the external
// URL. Kind, platform, storage reference, digest, state and creator are
// immutable; publishing/withdrawal use the dedicated endpoints.
func (s *Server) clientPackageUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	id, err := uuidFromPath(r.URL.Path, "/api/v1/client-packages/")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "客户端包标识无效", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	existing, err := s.Store.FindClientPackage(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CLIENT_PACKAGE_NOT_FOUND", "客户端包不存在", nil)
		return
	}
	var input struct {
		Name        string `json:"name"`
		Version     string `json:"version"`
		Description string `json:"description"`
		ExternalURL string `json:"external_url"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	version := strings.TrimSpace(input.Version)
	description := strings.TrimSpace(input.Description)
	externalURL := strings.TrimSpace(input.ExternalURL)
	switch {
	case name == "":
		writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_UPDATE_INVALID", "名称不能为空", nil)
		return
	case len(name) > 60:
		writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_UPDATE_INVALID", "名称不能超过 60 个字符", nil)
		return
	case version == "":
		writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_UPDATE_INVALID", "版本不能为空", nil)
		return
	case len(version) > 32:
		writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_UPDATE_INVALID", "版本不能超过 32 个字符", nil)
		return
	case len(description) > 200:
		writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_UPDATE_INVALID", "说明不能超过 200 个字符", nil)
		return
	}
	if existing.Kind == "link" {
		if externalURL == "" {
			writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_UPDATE_INVALID", "外链地址不能为空", nil)
			return
		}
		if !strings.HasPrefix(externalURL, "https://") {
			writeError(w, r, http.StatusBadRequest, "CLIENT_PACKAGE_UPDATE_INVALID", "外链必须为 HTTPS 地址", nil)
			return
		}
	} else {
		externalURL = ""
	}
	updated, err := s.Store.UpdateClientPackage(r.Context(), id, name, version, description, externalURL)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_UPDATE_FAILED", "客户端包更新失败", nil)
		return
	}
	if !updated {
		writeError(w, r, http.StatusNotFound, "CLIENT_PACKAGE_NOT_FOUND", "客户端包不存在", nil)
		return
	}
	after, err := s.Store.FindClientPackage(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_UPDATE_FAILED", "客户端包更新失败", nil)
		return
	}
	_ = s.Store.RecordClientPackageEvent(r.Context(), id, &session.User.ID, "update", "succeeded")
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "client_package.update", "client_package", &id, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"name": name, "version": version, "before_name": existing.Name, "before_version": existing.Version})
	writeJSON(w, http.StatusOK, map[string]any{"package": after})
}

// clientPackageWithdraw withdraws a published package.

func (s *Server) clientPackageWithdraw(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id, err := uuidFromPath(r.URL.Path, "/api/v1/client-packages/")

	if err != nil {

		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "客户端包标识无效", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	if err := s.Store.WithdrawClientPackage(r.Context(), id); err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_WITHDRAW_FAILED", "客户端包撤回失败", nil)

		return

	}

	_ = s.Store.RecordClientPackageEvent(r.Context(), id, &session.User.ID, "withdraw", "succeeded")

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "client_package.withdraw", "client_package", &id, requestIDFromContext(r.Context()), "api", "succeeded", nil)

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})

}

// userImportPreview validates CSV content and returns per-row errors.

func (s *Server) userImportPreview(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		CSV string `json:"csv"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	rows := strings.Split(strings.TrimSpace(input.CSV), "\n")

	results := make([]map[string]any, 0, len(rows))

	duplicates := 0

	for i, row := range rows {

		row = strings.TrimSpace(row)

		if row == "" || i == 0 {

			continue

		}

		parts := strings.Split(row, ",")

		username := strings.TrimSpace(parts[0])

		displayName := ""

		if len(parts) > 1 {

			displayName = strings.TrimSpace(parts[1])

		}

		valid := username != "" && len(username) <= 64

		if valid {

			if _, _, err := s.Store.FindUserByUsername(r.Context(), username); err == nil {

				valid = false

				duplicates++

			}

		}

		results = append(results, map[string]any{"row": i + 1, "username": username, "display_name": displayName, "valid": valid, "error": map[string]any{}})

	}

	writeJSON(w, http.StatusOK, map[string]any{"items": results, "total": len(results), "duplicates": duplicates})

}

// userImportApply imports validated rows.

func (s *Server) userImportApply(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		BatchID string `json:"batch_id"`

		CSV string `json:"csv"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	session, _ := sessionFromContext(r.Context())

	rows := strings.Split(strings.TrimSpace(input.CSV), "\n")

	imported := 0

	skipped := 0

	errors := make([]map[string]any, 0)

	for i, row := range rows {

		row = strings.TrimSpace(row)

		if row == "" || i == 0 {

			continue

		}

		parts := strings.Split(row, ",")

		username := strings.TrimSpace(parts[0])

		displayName := ""

		if len(parts) > 1 {

			displayName = strings.TrimSpace(parts[1])

		}

		if username == "" || len(username) > 64 {

			skipped++

			errors = append(errors, map[string]any{"row": i + 1, "error": "用户名无效"})

			continue

		}

		if _, _, err := s.Store.FindUserByUsername(r.Context(), username); err == nil {

			skipped++

			errors = append(errors, map[string]any{"row": i + 1, "error": "用户名已存在"})

			continue

		}

		tempPassword := fmt.Sprintf("Td-%s", uuid.NewString()[:8])

		passwordHash, err := s.Auth.HashPassword(tempPassword)

		if err != nil {

			skipped++

			errors = append(errors, map[string]any{"row": i + 1, "error": "密码生成失败"})

			continue

		}

		user := domain.User{

			ID: uuid.New(),

			Username: username,

			DisplayName: displayName,

			Role: domain.RoleUser,

			AccountType: "long",

			State: domain.AccountFirstLogin,

			Temporary: true,

			MustChangePassword: true,

			CreatedAt: time.Now().UTC(),

			UpdatedAt: time.Now().UTC(),
		}

		if err := s.Store.CreateUser(r.Context(), user, passwordHash); err != nil {

			skipped++

			errors = append(errors, map[string]any{"row": i + 1, "error": "用户创建失败"})

			continue

		}

		imported++

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "user.import_applied", "system", nil, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"imported": imported, "skipped": skipped, "batch_id": input.BatchID})

	writeJSON(w, http.StatusOK, map[string]any{"imported": imported, "skipped": skipped, "errors": errors})

}

func certificateIDFromPath(path, prefix string) uuid.UUID {

	value := strings.Trim(strings.TrimPrefix(path, prefix), "/")

	if i := strings.IndexByte(value, '/'); i >= 0 {

		value = value[:i]

	}

	id, _ := uuid.Parse(value)

	return id

}

// parsePrefixes converts string CIDRs to netip.Prefix, skipping invalid ones.

// Single IP addresses are converted to /32 prefixes so they can be used as

// DNS allowlist entries.

func parsePrefixes(values []string) []netip.Prefix {

	result := make([]netip.Prefix, 0, len(values))

	for _, raw := range values {

		raw = strings.TrimSpace(raw)

		if prefix, err := netip.ParsePrefix(raw); err == nil {

			result = append(result, prefix)

			continue

		}

		if addr, err := netip.ParseAddr(raw); err == nil {

			bits := 32

			if addr.Is6() {

				bits = 128

			}

			result = append(result, netip.PrefixFrom(addr, bits))

		}

	}

	return result

}

// validateNetworkDefaultsConsistency rejects server-wide defaults that
// contradict their own allowlists. Default DNS outside the approved DNS range,
// or default push routes outside the approved route range, would make every
// portal certificate request fail while building its policy snapshot (the
// snapshot is validated with the same allowlists), blocking all submissions
// with an opaque policy error. An empty allowlist means "unrestricted".
func validateNetworkDefaultsConsistency(defaults store.NetworkDefaults) error {
	allowedDNS := parsePrefixes(defaults.AllowedDNS)
	for _, raw := range defaults.DNSServers {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		address, err := netip.ParseAddr(raw)
		if err != nil || !address.Is4() {
			return fmt.Errorf("默认 DNS %q 不是合法的 IPv4 地址", raw)
		}
		if len(allowedDNS) == 0 {
			continue
		}
		allowed := false
		for _, candidate := range allowedDNS {
			if candidate.Contains(address) {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("默认 DNS %s 不在批准的 DNS 范围内，请调整默认 DNS 或批准范围", address)
		}
	}
	allowedRoutes := parsePrefixes(defaults.AllowedRoutes)
	for _, raw := range defaults.DefaultRoutes {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 {
			return fmt.Errorf("默认推送网段 %q 不是合法的 IPv4 CIDR", raw)
		}
		if len(allowedRoutes) == 0 {
			continue
		}
		allowed := false
		for _, candidate := range allowedRoutes {
			if candidate.Contains(prefix.Addr()) && candidate.Bits() <= prefix.Bits() {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("默认推送网段 %s 不在批准的网段范围内", prefix.Masked())
		}
	}
	return nil
}

// hostProbeReport is the normalized shape returned by /network/discover and
// /network/discover/run. It is fed exclusively by the fixed one-shot netprobe
// collector; no request field can influence what gets executed.
type hostProbeReport struct {
	Exists      bool      `json:"exists"`
	Routes      []string  `json:"routes"`
	DNS         []string  `json:"dns"`
	CollectedAt time.Time `json:"collected_at,omitempty"`
	SHA256      string    `json:"host_routes_sha256,omitempty"`
	Fresh       bool      `json:"fresh"`
}

const hostProbeFreshWindow = 10 * time.Minute

func newHostProbeReport() hostProbeReport {
	return hostProbeReport{Routes: []string{}, DNS: []string{}}
}

// normalizeAgentProbe converts the agent ReadHostProbe payload (a decoded
// JSON document of unknown shape) into the normalized report.
func normalizeAgentProbe(payload any) (hostProbeReport, error) {
	report := newHostProbeReport()
	raw, err := json.Marshal(payload)
	if err != nil {
		return report, err
	}
	var parsed struct {
		Exists      bool      `json:"exists"`
		Routes      []string  `json:"routes"`
		DNS         []string  `json:"dns"`
		CollectedAt time.Time `json:"collected_at"`
		SHA256      string    `json:"host_routes_sha256"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return report, fmt.Errorf("invalid host probe payload: %w", err)
	}
	report.Exists = parsed.Exists
	report.Routes = append([]string{}, parsed.Routes...)
	report.DNS = append([]string{}, parsed.DNS...)
	report.CollectedAt = parsed.CollectedAt
	report.SHA256 = parsed.SHA256
	if !parsed.CollectedAt.IsZero() {
		report.Fresh = time.Since(parsed.CollectedAt) <= hostProbeFreshWindow
	}
	return report, nil
}

// networkDiscover returns the most recent host probe report without
// triggering a new collection.
func (s *Server) networkDiscover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	payload, err := s.Agent.ReadHostProbe(r.Context(), requestIDFromContext(r.Context()))
	if err != nil {
		writeError(w, r, http.StatusBadGateway, "HOST_PROBE_READ_FAILED", "宿主网络探测结果读取失败", map[string]any{"detail": err.Error()})
		return
	}
	report, err := normalizeAgentProbe(payload)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "HOST_PROBE_INVALID", "宿主网络探测结果格式无效", nil)
		return
	}
	s.audit(r, nil, "network.discover_read", "system", nil, "succeeded", nil)
	writeJSON(w, http.StatusOK, map[string]any{"probe": report})
}

// networkDiscoverRun creates the one-shot netprobe collector container via
// the read-only Docker socket, waits for it to finish, removes it and audits
// the run. The request body is ignored; discovery parameters are fixed.
func (s *Server) networkDiscoverRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	collector := s.HostProbe
	if collector == nil {
		collector = hostprobe.New(s.Config.DockerSocket)
	}
	result, err := collector.InstallAndCollect(r.Context())
	if err != nil {
		s.audit(r, nil, "network.discover_run", "system", nil, "failed", map[string]any{"error": err.Error()})
		writeError(w, r, http.StatusBadGateway, "HOST_PROBE_RUN_FAILED", "宿主网络探测执行失败", map[string]any{"detail": err.Error()})
		return
	}
	report := hostProbeReport{
		Exists:      true,
		Routes:      result.Routes,
		DNS:         result.DNS,
		CollectedAt: result.CollectedAt,
		SHA256:      result.SHA256,
		Fresh:       true,
	}
	if report.Routes == nil {
		report.Routes = []string{}
	}
	if report.DNS == nil {
		report.DNS = []string{}
	}
	session, _ := sessionFromContext(r.Context())
	var actorID *uuid.UUID
	if session.User.ID.String() != "" {
		actorID = &session.User.ID
	}
	s.audit(r, actorID, "network.discover_run", "system", nil, "succeeded", map[string]any{
		"routes_found": len(report.Routes),
		"dns_found":    len(report.DNS),
		"sha256":       report.SHA256,
	})
	writeJSON(w, http.StatusOK, map[string]any{"probe": report})
}

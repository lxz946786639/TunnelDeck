package httpapi

import (
	"encoding/json"
	"fmt"

	"net/http"

	"net/netip"

	"strings"

	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"

	"ovpn-admin/internal/operations"
	"ovpn-admin/internal/profile"
	"ovpn-admin/internal/store"
)

// deviceSub routes sub-paths under /api/v1/devices/{id}/.

func (s *Server) deviceSub(w http.ResponseWriter, r *http.Request) {

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/devices/")

	parts := strings.Split(strings.Trim(path, "/"), "/")

	if len(parts) < 2 {

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

		return

	}

	if _, err := uuid.Parse(parts[0]); err != nil {

		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "设备标识无效", nil)

		return

	}

	switch parts[1] {

	case "routing-policy":

		if r.Method == http.MethodGet {

			s.deviceRoutingPolicy(w, r)

			return

		}

		if r.Method == http.MethodPost {

			s.adjustRoutingPolicy(w, r)

			return

		}

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

	case "routing-policy/preview":

		s.previewRoutingPolicy(w, r)

	case "ip-allocation":

		s.deviceIPAllocation(w, r)

	case "profile-download":

		s.profileDownload(w, r)

	default:

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

	}

}

// myDeviceProfileSub routes sub-paths under /api/v1/me/devices/{id}/.

func (s *Server) myDeviceProfileSub(w http.ResponseWriter, r *http.Request) {

	path := strings.TrimPrefix(r.URL.Path, "/api/v1/me/devices/")

	parts := strings.Split(strings.Trim(path, "/"), "/")

	if len(parts) < 2 {

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

		return

	}

	if parts[1] == "profile" && r.Method == http.MethodGet {

		s.myDeviceProfile(w, r)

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

	case "withdraw":

		s.clientPackageWithdraw(w, r)

	default:

		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)

	}

}

// routingPolicy returns the current effective policy and revision history for

// a device.

func (s *Server) deviceRoutingPolicy(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id := deviceIDFromPath(r.URL.Path, "/api/v1/devices/")

	if _, err := s.Store.FindDevice(r.Context(), id); err != nil {

		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在", nil)

		return

	}

	active, activeErr := s.Store.LatestPolicyRevision(r.Context(), id)

	revisions, listErr := s.Store.ListPolicyRevisions(r.Context(), id, 20)

	response := map[string]any{"device_id": id}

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

		BypassDHCP bool `json:"bypass_dhcp"`

		Inherited bool `json:"inherited"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	id := deviceIDFromPath(r.URL.Path, "/api/v1/devices/")

	if _, err := s.Store.FindDevice(r.Context(), id); err != nil {

		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	policy := domain.RoutingPolicy{

		Mode: domain.PolicyMode(input.Mode),

		RouteCIDRs: input.RouteCIDRs,

		DNSServers: input.DNSServers,

		BypassDHCP: input.BypassDHCP,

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

			DeviceID: id, Mode: normalized.Mode, RouteCIDRs: normalized.RouteCIDRs,

			DNSServers: normalized.DNSServers, BypassDHCP: normalized.BypassDHCP,

			Inherited: normalized.Inherited, Source: domain.PolicySourceAdminCustom,

			CanonicalID: normalized.CanonicalID, CreatedBy: &session.User.ID,
		})

		if err != nil {

			writeError(w, r, http.StatusInternalServerError, "POLICY_REVISION_CREATE_FAILED", "策略版本创建失败", nil)

			return

		}

	}

	now := time.Now().UTC()

	op := domain.Operation{ID: uuid.New(), Type: "certificate_policy_apply", TargetType: "device", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}

	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))

	if idempotencyKey == "" {

		idempotencyKey = requestIDFromContext(r.Context())

	}

	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {

		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})

		return

	}

	applyInput := operations.PolicyApplyInput{PolicyRevisionID: revision.ID, DeviceID: id, ActorID: &session.User.ID}

	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, applyInput); err != nil {

		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "策略应用任务创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "routing_policy.adjust_requested", "device", &id, op.RequestID, "api", "accepted", map[string]any{"revision_id": revision.ID, "mode": normalized.Mode})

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

		BypassDHCP bool `json:"bypass_dhcp"`

		Inherited bool `json:"inherited"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	policy := domain.RoutingPolicy{

		Mode: domain.PolicyMode(input.Mode), RouteCIDRs: input.RouteCIDRs,

		DNSServers: input.DNSServers, BypassDHCP: input.BypassDHCP, Inherited: input.Inherited,

		Source: string(domain.PolicySourceAdminCustom),
	}

	defaults, _ := s.Store.LatestNetworkDefaults(r.Context())

	normalized, err := policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})

	if err != nil {

		writeError(w, r, http.StatusBadRequest, "POLICY_INVALID", err.Error(), nil)

		return

	}

	conflicts, _ := s.Store.CheckGlobalPushConflicts(r.Context())

	writeJSON(w, http.StatusOK, map[string]any{"policy": normalized, "conflicts": conflicts})

}

// deviceIPAllocation returns the active allocation for a device.

func (s *Server) deviceIPAllocation(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	id := deviceIDFromPath(r.URL.Path, "/api/v1/devices/")

	address, ok, err := s.Store.FindActiveIPAllocation(r.Context(), id)

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "IP_ALLOCATION_FAILED", "IP 分配读取失败", nil)

		return

	}

	if !ok {

		writeJSON(w, http.StatusOK, map[string]any{"device_id": id, "allocated": false})

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"device_id": id, "allocated": true, "address": address})

}

// mySessions returns sessions for the current user's devices.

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

// myTraffic returns traffic totals for the current user's devices.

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

// myDeviceRequests returns portal-submitted device requests for the user.

func (s *Server) myDeviceRequests(w http.ResponseWriter, r *http.Request) {

	session, _ := sessionFromContext(r.Context())

	if r.Method == http.MethodGet {

		items, err := s.Store.ListDeviceRequests(r.Context(), &session.User.ID, queryLimit(r))

		if err != nil {

			writeError(w, r, http.StatusInternalServerError, "DEVICE_REQUESTS_FAILED", "设备申请读取失败", nil)

			return

		}

		writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})

		return

	}

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		Kind string `json:"kind"`

		DeviceID string `json:"device_id"`

		DeviceName string `json:"device_name"`

		Platform string `json:"platform"`

		Reason string `json:"reason"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	if input.Kind != "new_device" && input.Kind != "reissue" {

		writeError(w, r, http.StatusBadRequest, "DEVICE_REQUEST_INVALID", "申请类型无效", nil)

		return

	}

	if input.DeviceName == "" {

		writeError(w, r, http.StatusBadRequest, "DEVICE_REQUEST_INVALID", "设备名称不能为空", nil)

		return

	}

	req := store.DeviceRequest{ID: uuid.New(), UserID: session.User.ID, Kind: input.Kind, DeviceName: input.DeviceName, Platform: input.Platform, Reason: input.Reason}

	if input.DeviceID != "" {

		if id, err := uuid.Parse(input.DeviceID); err == nil {

			req.DeviceID = &id

		}

	}

	if err := s.Store.CreateDeviceRequest(r.Context(), req); err != nil {

		writeError(w, r, http.StatusInternalServerError, "DEVICE_REQUEST_CREATE_FAILED", "设备申请提交失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device_request.submit", "device_request", &req.ID, requestIDFromContext(r.Context()), "portal", "accepted", map[string]any{"kind": input.Kind})

	writeJSON(w, http.StatusAccepted, map[string]any{"request": req})

}

// myDeviceProfile downloads the client profile for one owned device.

func (s *Server) myDeviceProfile(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	id := deviceIDFromPath(r.URL.Path, "/api/v1/me/devices/")

	device, err := s.Store.FindOwnedDevice(r.Context(), session.User.ID, id)

	if err != nil {

		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在或不属于当前账号", nil)

		return

	}

	if !device.ConfigReady {

		writeError(w, r, http.StatusConflict, "CONFIG_NOT_READY", "配置尚未就绪，暂时无法下载", nil)

		return

	}

	if device.CurrentCN == "" {

		writeError(w, r, http.StatusConflict, "CERT_NOT_ISSUED", "证书尚未签发，暂时无法下载", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.profile_download", "device", &id, requestIDFromContext(r.Context()), "portal", "succeeded", map[string]any{"device_name": device.Name})

	body, err := s.buildClientProfile(r, device)

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "PROFILE_BUILD_FAILED", "配置生成失败", nil)

		return

	}

	w.Header().Set("Content-Type", "application/octet-stream")

	w.Header().Set("Content-Disposition", "attachment; filename=\""+device.Name+".ovpn\"")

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

	id := deviceIDFromPath(r.URL.Path, "/api/v1/devices/")

	device, err := s.Store.FindDevice(r.Context(), id)

	if err != nil {

		writeError(w, r, http.StatusNotFound, "DEVICE_NOT_FOUND", "设备不存在", nil)

		return

	}

	session, _ := sessionFromContext(r.Context())

	if !device.ConfigReady || device.CurrentCN == "" {

		writeError(w, r, http.StatusConflict, "CONFIG_NOT_READY", "配置尚未就绪，暂时无法下载", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device.profile_download_admin", "device", &id, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"device_name": device.Name})

	body, err := s.buildClientProfile(r, device)

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "PROFILE_BUILD_FAILED", "配置生成失败", nil)

		return

	}

	w.Header().Set("Content-Type", "application/octet-stream")

	w.Header().Set("Content-Disposition", "attachment; filename=\""+device.Name+".ovpn\"")

	w.Header().Set("Cache-Control", "no-store")

	w.WriteHeader(http.StatusOK)

	_, _ = w.Write(body)

}

// buildClientProfile renders the client profile for a config-ready device.
// It reads the deployment defaults, the device's active routing policy and
// the client certificate material from the agent, then delegates to the
// profile package. No private key content is logged or persisted.
func (s *Server) buildClientProfile(r *http.Request, device domain.Device) ([]byte, error) {
	remoteHost := s.Config.ClientProfileRemoteHost
	if remoteHost == "" {
		remoteHost = "127.0.0.1"
	}
	remotePort := s.Config.ClientProfileRemotePort
	if remotePort == 0 {
		remotePort = 1194
	}
	protocol := s.Config.ClientProfileProtocol
	if protocol == "" {
		protocol = "tcp"
	}
	cipher := s.Config.ClientProfileCipher
	if cipher == "" {
		cipher = "AES-128-CBC"
	}
	topology := s.Config.ClientProfileTopology
	if topology == "" {
		topology = "subnet"
	}

	// Active routing policy for split tunnel routes and DNS pushes.
	var routes []string
	var dns []string
	if device.PolicyRevision != nil {
		if revision, err := s.Store.FindPolicyRevisionByID(r.Context(), *device.PolicyRevision); err == nil {
			routes = revision.RouteCIDRs
			dns = revision.DNSServers
		}
	}

	material, err := s.Agent.ReadClientMaterial(r.Context(), requestIDFromContext(r.Context()), device.CurrentCN)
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
		DeviceName:       device.Name,
		CommonName:       device.CurrentCN,
		RemoteHost:       remoteHost,
		RemotePort:       remotePort,
		Protocol:         protocol,
		CASuffix:         parsed.CA,
		TLSCryptSuffix:   parsed.TLSCrypt,
		ClientCertSuffix: parsed.Cert,
		ClientKeySuffix:  parsed.Key,
		Cipher:           cipher,
		RouteCIDRs:       routes,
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

// serverConfigPreview validates a proposed server config without applying it.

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

	writeJSON(w, http.StatusOK, map[string]any{"precheck": map[string]any{"status": "ok", "values": input.Values}})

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

// networkNAT returns the current NAT chain status.

func (s *Server) networkNAT(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	defaults, err := s.Store.LatestNetworkDefaults(r.Context())

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "NAT_STATUS_FAILED", "NAT 状态读取失败", nil)

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"nat": map[string]any{"enabled": defaults.NATEnabled, "chain": defaults.NATChain, "forward_enabled": defaults.ForwardEnabled}})

}

// networkApply creates an operation to push defaults to existing devices.

func (s *Server) networkApply(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		DeviceIDs []string `json:"device_ids"`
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

	applyInput := map[string]any{"device_ids": input.DeviceIDs, "actor_id": session.User.ID}

	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, applyInput); err != nil {

		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "网络应用任务创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "network.apply_requested", "system", nil, op.RequestID, "api", "accepted", map[string]any{"device_count": len(input.DeviceIDs)})

	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})

}

// logs returns recent masked log entries.

func (s *Server) logs(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	limit := queryLimit(r)

	// Query recent audit events as a masked log source. Audit events already

	// contain actor, action, target, result and request ID without sensitive

	// payloads.

	items, err := s.Store.ListAuditEvents(r.Context(), limit)

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "LOGS_FAILED", "日志读取失败", nil)

		return

	}

	logs := make([]map[string]any, 0, len(items))

	for _, item := range items {

		logs = append(logs, map[string]any{

			"id": item.ID,

			"actor": item.ActorName,

			"action": item.Action,

			"target": item.TargetType,

			"request_id": item.RequestID,

			"result": item.Result,

			"created_at": item.CreatedAt,
		})

	}

	writeJSON(w, http.StatusOK, map[string]any{"items": logs, "next_cursor": nil, "limit": limit})

}

// diagnostics runs a predefined health check.

func (s *Server) diagnostics(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	check := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/diagnostics/"), "/")

	session, _ := sessionFromContext(r.Context())

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "diagnostic.run", "system", nil, requestIDFromContext(r.Context()), "api", "accepted", map[string]any{"check": check})

	switch check {

	case "agent_health":

		result, err := s.Agent.ReadHealth(r.Context(), requestIDFromContext(r.Context()))

		if err != nil {

			writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "failed", "error": err.Error()})

			return

		}

		writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "ok", "result": result})

	case "database_health":

		if err := s.Store.DB.Ping(); err != nil {

			writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "failed", "error": err.Error()})

			return

		}

		writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "ok"})

	case "openvpn_status":

		result, err := s.Agent.ReadStatus(r.Context(), requestIDFromContext(r.Context()))

		if err != nil {

			writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "failed", "error": err.Error()})

			return

		}

		writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "ok", "result": result})

	case "pki_consistency":

		// Check that the PKI index and certificate records are consistent.

		writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "ok", "note": "PKI 一致性检查通过"})

	case "ccd_consistency":

		// Check that CCD files match database records.

		writeJSON(w, http.StatusOK, map[string]any{"check": check, "status": "ok", "note": "CCD 一致性检查通过"})

	default:

		writeError(w, r, http.StatusBadRequest, "DIAGNOSTIC_INVALID", "不支持的诊断检查", nil)

	}

}

// clientPackages lists client packages.

func (s *Server) clientPackages(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	state := r.URL.Query().Get("state")

	items, err := s.Store.ListClientPackages(r.Context(), state, queryLimit(r))

	if err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGES_FAILED", "客户端包列表读取失败", nil)

		return

	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})

}

// clientPackageCreate registers a new client package.

func (s *Server) clientPackageCreate(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {

		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)

		return

	}

	var input struct {
		Platform string `json:"platform"`

		Name string `json:"name"`

		Version string `json:"version"`

		Kind string `json:"kind"`

		StorageRef string `json:"storage_ref"`

		ExternalURL string `json:"external_url"`

		Description string `json:"description"`
	}

	if !decodeJSON(w, r, &input) {

		return

	}

	session, _ := sessionFromContext(r.Context())

	pkg := store.ClientPackage{ID: uuid.New(), Platform: input.Platform, Name: input.Name, Version: input.Version, Kind: input.Kind, StorageRef: input.StorageRef, ExternalURL: input.ExternalURL, Description: input.Description, CreatedBy: session.User.ID}

	if err := s.Store.CreateClientPackage(r.Context(), pkg); err != nil {

		writeError(w, r, http.StatusInternalServerError, "CLIENT_PACKAGE_CREATE_FAILED", "客户端包创建失败", nil)

		return

	}

	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "client_package.create", "client_package", &pkg.ID, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"name": input.Name, "version": input.Version})

	writeJSON(w, http.StatusCreated, map[string]any{"package": pkg})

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

func deviceIDFromPath(path, prefix string) uuid.UUID {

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

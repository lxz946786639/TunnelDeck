package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/operations"
	"ovpn-admin/internal/store"
)

const maxBackupUploadBytes = 2 << 30

func (s *Server) deviceRequestList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	items, err := s.Store.ListDeviceRequests(r.Context(), nil, queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "DEVICE_REQUEST_LIST_FAILED", "设备申请读取失败", nil)
		return
	}
	states, err := s.requestDisplayStates(r, items)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "DEVICE_REQUEST_LIST_FAILED", "设备申请读取失败", nil)
		return
	}
	for i := range items {
		items[i].DisplayState = store.PortalRequestDisplayState(items[i].State, states[deviceRequestIssueKey(items[i].ID.String())])
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Server) deviceRequestAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/device-requests/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "申请标识无效", nil)
		return
	}
	var state string
	switch parts[1] {
	case "approve":
		state = "approved"
	case "reject":
		state = "rejected"
	default:
		writeError(w, r, http.StatusBadRequest, "DEVICE_REQUEST_ACTION_INVALID", "设备申请操作无效", nil)
		return
	}
	request, err := s.Store.FindDeviceRequest(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "DEVICE_REQUEST_NOT_FOUND", "申请不存在", nil)
		return
	}
	if state == "approved" {
		var body map[string]json.RawMessage
		if !decodeJSON(w, r, &body) {
			return
		}
		for _, field := range []string{"vpn_password", "vpn_credential_mode", "vpn_password_hash", "vpn_password_encrypted", "password"} {
			if _, exists := body[field]; exists {
				writeError(w, r, http.StatusBadRequest, "VPN_PASSWORD_IMMUTABLE", "密码配置不可在审批时修改", nil)
				return
			}
		}
		edited := request
		type reviewConfig struct {
			DeviceName            *string               `json:"device_name"`
			Platform              *string               `json:"platform"`
			Reason                *string               `json:"reason"`
			ValidityDays          *int                  `json:"validity_days"`
			FixedIP               *string               `json:"fixed_ip"`
			Policy                *domain.RoutingPolicy `json:"policy"`
			CoverageExceptionNote *string               `json:"coverage_exception_note"`
		}
		var cfg reviewConfig
		raw, _ := json.Marshal(body)
		if err := json.Unmarshal(raw, &cfg); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "审批配置无效", nil)
			return
		}
		if cfg.DeviceName != nil {
			edited.DeviceName = strings.TrimSpace(*cfg.DeviceName)
		}
		if cfg.Platform != nil {
			normalized, ok := normalizeDevicePlatform(*cfg.Platform)
			if !ok {
				writeError(w, r, http.StatusBadRequest, "DEVICE_REQUEST_INVALID", "平台无效，仅支持 Windows、macOS、Linux、iOS、Android 或其他", nil)
				return
			}
			edited.Platform = normalized
		}
		if cfg.Reason != nil {
			edited.Reason = *cfg.Reason
		}
		if cfg.ValidityDays != nil {
			days, err := operations.NormalizeValidityDays(*cfg.ValidityDays)
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_VALIDITY_DAYS", "证书有效期必须在 1–3650 天之间", nil)
				return
			}
			edited.ValidityDays = days
		}
		if edited.ValidityDays <= 0 {
			edited.ValidityDays = operations.DefaultValidityDays
		}
		if cfg.FixedIP != nil {
			fixedIP := strings.TrimSpace(*cfg.FixedIP)
			if fixedIP != "" {
				if err := s.Store.ValidateFixedIP(r.Context(), request.DeviceID, fixedIP); err != nil {
					writeError(w, r, http.StatusBadRequest, "POLICY_REQUEST_INVALID", "固定 IP 不在地址池内或已被占用", nil)
					return
				}
			}
			edited.FixedIP = fixedIP
		}
		if request.DeviceID != nil {
			if revision, err := s.Store.LatestPolicyRevision(r.Context(), *request.DeviceID); err == nil {
				// The device already has an immutable policy revision. Approval
				// cannot replace it through a free-form policy payload; the
				// routing-policy drawer is the only way to create a new version.
				edited.Policy = domain.RoutingPolicy{
					Mode:       revision.Mode,
					RouteCIDRs: revision.RouteCIDRs,
					DNSServers: revision.DNSServers,
					BypassDHCP: revision.BypassDHCP,
					Inherited:  revision.Inherited,
					Source:     string(revision.Source),
				}
			} else if cfg.Policy != nil {
				policy := *cfg.Policy
				policy.Source = string(domain.PolicySourceDeviceRequest)
				policy.Inherited = false
				defaults, _ := s.Store.LatestNetworkDefaults(r.Context())
				policy, err = policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})
				if err != nil {
					writeError(w, r, http.StatusBadRequest, "INVALID_POLICY", err.Error(), nil)
					return
				}
				edited.Policy = policy
			}
		} else if cfg.Policy != nil {
			policy := *cfg.Policy
			policy.Source = string(domain.PolicySourceDeviceRequest)
			policy.Inherited = false
			defaults, _ := s.Store.LatestNetworkDefaults(r.Context())
			policy, err = policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_POLICY", err.Error(), nil)
				return
			}
			edited.Policy = policy
		}
		if cfg.CoverageExceptionNote != nil {
			edited.CoverageExceptionNote = strings.TrimSpace(*cfg.CoverageExceptionNote)
		}
		coverage := domain.CompareRequestedRoutes(request.RequestedRouteCIDRs, edited.Policy)
		if domain.RouteCoverageRequiresReview(coverage.Status) && strings.TrimSpace(edited.CoverageExceptionNote) == "" {
			writeError(w, r, http.StatusConflict, "POLICY_ROUTE_COVERAGE_REQUIRED", "请调整路由策略覆盖申请网段，或填写例外说明", map[string]any{"coverage": coverage})
			return
		}
		request = edited
	}
	if err := s.Store.UpdateDeviceRequestReview(r.Context(), request, state, session.User.ID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, r, http.StatusConflict, "DEVICE_REQUEST_REVIEW_CONFLICT", "申请不存在或已处理", nil)
			return
		}
		writeError(w, r, http.StatusInternalServerError, "DEVICE_REQUEST_REVIEW_FAILED", "设备申请处理失败", nil)
		return
	}
	auditFields := map[string]any{"state": state}
	if strings.TrimSpace(request.CoverageExceptionNote) != "" {
		auditFields["coverage_exception_note"] = strings.TrimSpace(request.CoverageExceptionNote)
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device_request."+state, "device_request", &id, requestIDFromContext(r.Context()), "api", "succeeded", auditFields)
	if strings.TrimSpace(request.CoverageExceptionNote) != "" {
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device_request.coverage_exception", "device_request", &id, requestIDFromContext(r.Context()), "api", "accepted", map[string]any{
			"coverage_exception_note": request.CoverageExceptionNote,
			"coverage":                domain.CompareRequestedRoutes(request.RequestedRouteCIDRs, request.Policy),
		})
	}
	if state != "approved" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state})
		return
	}
	// UpdateDeviceRequestReview may persist normalized fields (for example the
	// coverage exception note). Use the edited in-memory request as the source
	// for auto-issuance; reloading before the store write is visible can leave
	// an approved request with no issuance task.
	if request.State == "" {
		request.State = state
	}
	// An approved request must always produce a queued issuance. Return a
	// conflict instead of 200 with issue_error so the UI never reports silent
	// success when the operation could not be created.
	operationID, err := s.autoIssueForRequest(r.Context(), w, r, request, &session.User.ID)
	if err != nil {
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device_request.auto_issue_failed", "device_request", &id, requestIDFromContext(r.Context()), "api", "failed", map[string]any{"error": err.Error()})
		if writeActiveOperationConflictFromError(w, r, err) {
			return
		}
		writeError(w, r, http.StatusConflict, "DEVICE_REQUEST_AUTO_ISSUE_FAILED", "申请已通过，但签发任务创建失败："+err.Error(), map[string]any{"state": state})
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "device_request.auto_issue_requested", "device_request", &id, requestIDFromContext(r.Context()), "api", "accepted", map[string]any{"operation_id": operationID})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state, "operation_id": operationID})
}

// autoIssueForRequest resolves or creates the device for an approved device
// request and queues the certificate_issue operation. The password
// configuration is frozen at submission time and is never changed during
// approval. Manual passwords are carried only as a hash or ciphertext in the
// operation input; automatic passwords are generated after all certificate
// steps succeed.
func (s *Server) autoIssueForRequest(ctx context.Context, w http.ResponseWriter, r *http.Request, request store.DeviceRequest, actorID *uuid.UUID) (uuid.UUID, error) {
	deviceID := request.DeviceID
	if err := s.checkDeleteInProgress(r, deviceID); err != nil {
		return uuid.Nil, err
	}
	if deviceID == nil {
		name := strings.TrimSpace(request.DeviceName)
		if len(name) < 2 || len(name) > 64 {
			return uuid.Nil, errors.New("device name must be 2-64 characters")
		}
		platform, ok := normalizeDevicePlatform(request.Platform)
		if !ok {
			return uuid.Nil, fmt.Errorf("device platform is invalid: %s", request.Platform)
		}
		device := domain.Device{
			ID:          uuid.New(),
			UserID:      &request.UserID,
			Name:        name,
			Platform:    platform,
			State:       domain.DevicePending,
			Note:        "设备申请自动创建",
			ConfigReady: false,
		}
		if err := s.Store.CreateDevice(ctx, device); err != nil {
			return uuid.Nil, fmt.Errorf("device creation failed: %w", err)
		}
		deviceID = &device.ID
		if err := s.Store.SetRequestDeviceID(ctx, request.ID, device.ID); err != nil {
			return uuid.Nil, fmt.Errorf("request device link failed: %w", err)
		}
	}
	if !s.Auth.VpnCredentialConfigured() {
		return uuid.Nil, errors.New("VPN credential encryption secret is not configured")
	}
	mode, err := operations.NormalizeIssueCredentialMode(request.VpnCredentialMode)
	if err != nil {
		return uuid.Nil, fmt.Errorf("vpn credential mode is invalid: %w", err)
	}
	days, err := operations.NormalizeValidityDays(request.ValidityDays)
	if err != nil {
		return uuid.Nil, fmt.Errorf("validity days is invalid: %w", err)
	}
	policy := request.Policy
	if policy.Mode == "" {
		policy.Mode = domain.PolicySplitTunnel
	}
	if policy.Source == "" {
		policy.Source = string(domain.PolicySourceDeviceRequest)
	}
	policy.Inherited = false
	var policyRevisionID *uuid.UUID
	if revision, err := s.Store.LatestPolicyRevision(ctx, *deviceID); err == nil {
		policyRevisionID = &revision.ID
		policy = domain.RoutingPolicy{Mode: revision.Mode, RouteCIDRs: revision.RouteCIDRs, DNSServers: revision.DNSServers, BypassDHCP: revision.BypassDHCP, Inherited: revision.Inherited, Source: string(revision.Source)}
	}
	coverage := domain.CompareRequestedRoutes(request.RequestedRouteCIDRs, policy)
	if domain.RouteCoverageRequiresReview(coverage.Status) && strings.TrimSpace(request.CoverageExceptionNote) == "" {
		return uuid.Nil, errors.New("POLICY_ROUTE_COVERAGE_REQUIRED: 请调整路由策略覆盖申请网段，或填写例外说明")
	}
	commonName := "td-dev-" + uuid.NewString()[:8]
	issueInput := operations.IssueInput{
		CommonName:            commonName,
		Purpose:               string(domain.PurposeIssue),
		Policy:                policy,
		ActorID:               actorID,
		Device:                operations.IssueTarget{ID: deviceID},
		RequestID:             &request.ID,
		ValidityDays:          days,
		VpnCredentialMode:     mode,
		FixedIP:               request.FixedIP,
		PolicyRevisionID:      policyRevisionID,
		RequestedRouteCIDRs:   request.RequestedRouteCIDRs,
		CoverageExceptionNote: request.CoverageExceptionNote,
	}
	if mode == "manual" {
		if request.VpnPasswordEncrypted == "" {
			return uuid.Nil, errors.New("manual VPN password ciphertext is missing")
		}
		password, err := s.Auth.DecryptVpnSecret(request.VpnPasswordEncrypted)
		if err != nil || password == "" {
			return uuid.Nil, errors.New("manual VPN password cannot be decrypted")
		}
		if err := operations.ValidateManualVpnPassword(password, s.Store.SystemSettingsValue().PasswordMinLength); err != nil {
			return uuid.Nil, err
		}
		hash, err := s.Auth.HashPassword(password)
		if err != nil {
			return uuid.Nil, fmt.Errorf("VPN password hash failed: %w", err)
		}
		issueInput.VpnPasswordHash = hash
		issueInput.VpnPasswordEncrypted = request.VpnPasswordEncrypted
	}
	idempotencyKey := "device-request-issue:" + request.ID.String()
	if existing, err := s.Store.FindOperationByIdempotencyKey(ctx, idempotencyKey); err == nil {
		return existing.ID, nil
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "certificate_issue", TargetType: "device", TargetID: deviceID, State: "queued", RequestID: requestIDFromContext(ctx), CreatedAt: now, UpdatedAt: now}
	if err := s.Store.CreateOperationWithInput(ctx, op, idempotencyKey, actorID, issueInput); err != nil {
		return uuid.Nil, fmt.Errorf("issue operation creation failed: %w", err)
	}
	return op.ID, nil
}

func (s *Server) backupCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "backup_create", TargetType: "system", TargetID: nil, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		key = "backup-create:" + op.RequestID
	}
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), key); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	input := map[string]any{"actor_id": session.User.ID}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, key, &session.User.ID, input); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "备份任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "backup.create_requested", "backup", nil, op.RequestID, "api", "accepted", nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}

func (s *Server) backupSub(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/backups/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	// Restore-upload is addressed without a concrete backup id: the server
	// generates the archive id itself. Accept the "latest" placeholder so the
	// upload flow does not need a pre-existing record.
	if len(parts) >= 2 && parts[1] == "restore-upload" {
		if r.Method != http.MethodPost {
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
			return
		}
		s.backupRestoreUpload(w, r)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "备份标识无效", nil)
		return
	}
	if len(parts) == 1 {
		if r.Method != http.MethodGet {
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
			return
		}
		record, err := s.Store.FindBackupRecord(r.Context(), id)
		if err != nil {
			writeError(w, r, http.StatusNotFound, "BACKUP_NOT_FOUND", "备份记录不存在", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"record": record})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	switch parts[1] {
	case "verify":
		s.backupVerify(w, r, id)
	case "download":
		s.backupDownload(w, r, id)
	case "restore":
		s.backupRestore(w, r, id)
	case "restore-upload":
		s.backupRestoreUpload(w, r)
	default:
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
	}
}

func (s *Server) backupVerify(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	record, err := s.Store.FindBackupRecord(r.Context(), id)
	if err != nil || record.State != "complete" {
		writeError(w, r, http.StatusNotFound, "BACKUP_NOT_FOUND", "可用备份不存在", nil)
		return
	}
	root, err := backupArchiveRoot(s.Config.BackupPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_PATH_INVALID", "备份目录不可用", nil)
		return
	}
	digest, err := operations.HashBackupArchive(filepath.Join(root, id.String(), operations.BackupArchiveFilename))
	if err != nil || !strings.EqualFold(digest, record.SHA256) {
		_ = s.Store.FailBackupRecord(r.Context(), id)
		writeError(w, r, http.StatusConflict, "BACKUP_CHECKSUM_MISMATCH", "备份归档校验失败", nil)
		return
	}
	if err := s.Store.VerifyBackupRecord(r.Context(), id); err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_VERIFY_FAILED", "备份校验登记失败", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "backup.verified", "backup", &id, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"sha256": digest})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sha256": digest})
}

func (s *Server) backupDownload(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	record, err := s.Store.FindBackupRecord(r.Context(), id)
	if err != nil || record.State != "complete" {
		writeError(w, r, http.StatusNotFound, "BACKUP_NOT_FOUND", "可用备份不存在", nil)
		return
	}
	root, err := backupArchiveRoot(s.Config.BackupPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_PATH_INVALID", "备份目录不可用", nil)
		return
	}
	archive := filepath.Join(root, id.String(), operations.BackupArchiveFilename)
	digest, err := operations.HashBackupArchive(archive)
	if err != nil || !strings.EqualFold(digest, record.SHA256) {
		writeError(w, r, http.StatusConflict, "BACKUP_CHECKSUM_MISMATCH", "备份归档校验失败", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "backup.downloaded", "backup", &id, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"sha256": digest})
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", "attachment; filename=\"tunneldeck-backup-"+id.String()+".tar.gz\"")
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFile(w, r, archive)
}

func (s *Server) backupRestore(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	var input struct {
		Confirm bool `json:"confirm"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !input.Confirm {
		writeError(w, r, http.StatusBadRequest, "BACKUP_CONFIRM_REQUIRED", "恢复需要二次确认", nil)
		return
	}
	record, err := s.Store.FindBackupRecord(r.Context(), id)
	if err != nil || record.State != "complete" {
		writeError(w, r, http.StatusConflict, "BACKUP_NOT_COMPLETE", "备份不存在或尚未完成", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "backup_create", TargetType: "backup", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	key := "backup-restore:" + id.String() + ":" + op.RequestID
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), key); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	inputMap := map[string]any{"backup_id": id.String(), "actor_id": session.User.ID, "confirm": true}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, key, &session.User.ID, inputMap); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "恢复任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "backup.restore_requested", "backup", &id, op.RequestID, "api", "accepted", map[string]any{"sha256": record.SHA256})
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}

func (s *Server) backupRestoreUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeError(w, r, http.StatusBadRequest, "BACKUP_UPLOAD_INVALID", "上传请求无效", nil)
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()
	file, header, err := r.FormFile("archive")
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "BACKUP_ARCHIVE_REQUIRED", "请选择备份归档", nil)
		return
	}
	defer file.Close()
	if header.Size <= 0 || header.Size > maxBackupUploadBytes {
		writeError(w, r, http.StatusRequestEntityTooLarge, "BACKUP_ARCHIVE_TOO_LARGE", "备份归档大小无效", nil)
		return
	}
	root, err := backupArchiveRoot(s.Config.BackupPath)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_PATH_INVALID", "备份目录不可用", nil)
		return
	}
	id := uuid.New()
	dir := filepath.Join(root, id.String())
	if err := os.MkdirAll(dir, 0700); err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_WRITE_FAILED", "备份目录写入失败", nil)
		return
	}
	target := filepath.Join(dir, operations.BackupArchiveFilename)
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, r, http.StatusInternalServerError, "BACKUP_WRITE_FAILED", "备份文件创建失败", nil)
		return
	}
	digest, err := operations.HashBackupReader(io.LimitReader(file, maxBackupUploadBytes+1), out)
	_ = out.Close()
	if err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, r, http.StatusInternalServerError, "BACKUP_WRITE_FAILED", "备份文件保存失败", nil)
		return
	}
	supplied := strings.TrimSpace(r.FormValue("sha256"))
	if supplied == "" || !strings.EqualFold(digest, supplied) {
		_ = os.RemoveAll(dir)
		writeError(w, r, http.StatusBadRequest, "BACKUP_CHECKSUM_MISMATCH", "备份归档摘要不匹配", nil)
		return
	}
	if err := operations.ValidateEncryptedBackupArchive(target); err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, r, http.StatusBadRequest, "BACKUP_ARCHIVE_INVALID", "备份归档校验失败", nil)
		return
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "backup_create", TargetType: "backup", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	recordID, err := s.Store.CreateBackupRecord(r.Context(), map[string]any{"components": []string{"uploaded-archive"}, "source": "upload"}, "backups/"+id.String()+"/"+operations.BackupArchiveFilename, digest, true, &session.User.ID)
	if err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, r, http.StatusInternalServerError, "BACKUP_RECORD_FAILED", "备份记录创建失败", nil)
		return
	}
	if err := s.Store.CompleteBackupRecord(r.Context(), recordID); err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, r, http.StatusInternalServerError, "BACKUP_RECORD_FAILED", "备份记录登记失败", nil)
		return
	}
	if err := s.Store.VerifyBackupRecord(r.Context(), recordID); err != nil {
		_ = os.RemoveAll(dir)
		writeError(w, r, http.StatusInternalServerError, "BACKUP_RECORD_FAILED", "备份校验登记失败", nil)
		return
	}
	key := "backup-upload:" + op.RequestID + ":" + id.String()
	inputMap := map[string]any{"backup_id": id.String(), "actor_id": session.User.ID, "confirm": true, "sha256": digest}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, key, &session.User.ID, inputMap); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "恢复任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "backup.uploaded", "backup", &id, op.RequestID, "api", "succeeded", map[string]any{"sha256": digest, "size": header.Size})
	writeJSON(w, http.StatusAccepted, map[string]any{"backup_id": id, "operation_id": op.ID, "sha256": digest})
}

func backupArchiveRoot(configured string) (string, error) {
	root := filepath.Clean(configured)
	if root == "." || root == string(filepath.Separator) || !strings.HasPrefix(root, "/var/lib/tunneldeck/") {
		return "", errors.New("backup path is outside the restricted directory")
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", errors.New("backup directory is unavailable")
	}
	return root, nil
}

package httpapi

import (
	"bytes"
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

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/operations"
	"tunneldeck-openvpn/internal/store"
)

const maxBackupUploadBytes = 2 << 30

func (s *Server) certificateRequestList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	items, err := s.Store.ListCertificateRequests(r.Context(), nil, queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUEST_LIST_FAILED", "证书申请读取失败", nil)
		return
	}
	reviewable := make([]store.CertificateRequest, 0, len(items))
	for _, item := range items {
		if item.Kind != "quick_temp" {
			reviewable = append(reviewable, item)
		}
	}
	items = reviewable
	states, err := s.requestDisplayStates(r, items)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUEST_LIST_FAILED", "证书申请读取失败", nil)
		return
	}
	for i := range items {
		items[i].DisplayState = store.PortalRequestDisplayState(items[i].State, states[certificateRequestIssueKey(items[i].ID.String())])
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Server) certificateRequestAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/certificate-requests/")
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
		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_ACTION_INVALID", "证书申请操作无效", nil)
		return
	}
	// Read the body once: both the review note and the approval configuration
	// need it, and a second decode from r.Body would see EOF on real requests.
	rawBody, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体格式无效", nil)
		return
	}
	var body map[string]json.RawMessage
	decoder := json.NewDecoder(bytes.NewReader(rawBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体格式无效", map[string]any{"error": err.Error()})
		return
	}
	var reviewBody struct {
		ReviewNote string `json:"review_note"`
	}
	if err := json.Unmarshal(rawBody, &reviewBody); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "请求体格式无效", nil)
		return
	}
	reviewNote := strings.TrimSpace(reviewBody.ReviewNote)
	if state == "rejected" && reviewNote == "" {
		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_REVIEW_NOTE_REQUIRED", "拒绝申请时必须填写审批信息", nil)
		return
	}
	request, err := s.Store.FindCertificateRequest(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_REQUEST_NOT_FOUND", "申请不存在", nil)
		return
	}
	if request.Kind == "quick_temp" || request.CertificateType == "temp" {
		rejectImmutableTempCertificate(w, r)
		return
	}
	request.ReviewNote = reviewNote
	if request.CertificateID != nil {
		certificate, err := s.Store.FindCertificateAsset(r.Context(), *request.CertificateID)
		if err != nil {
			writeError(w, r, http.StatusConflict, "CERTIFICATE_REQUEST_TARGET_DELETED", "申请关联的设备已删除", nil)
			return
		}
		if certificate.CertificateType == "temp" {
			rejectImmutableTempCertificate(w, r)
			return
		}
		if certificate.State == domain.CertificateAssetDisabled {
			// A revoked certificate may still be reissued: the user's reissue
			// request replaces the dead certificate with a fresh one. A previous
			// failed issuance that left the asset disabled is also recoverable.
			// Any other disable reason (administrator disable, account expiry)
			// keeps blocking approval until the certificate is restored.
			revoked, err := s.latestCertificateRevoked(r.Context(), *request.CertificateID)
			if err != nil {
				writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_STATE_CHECK_FAILED", "证书状态读取失败", nil)
				return
			}
			failed := false
			if !revoked {
				statuses, err := s.Store.ListCertificateAssetCertStatuses(r.Context(), []domain.CertificateAsset{certificate})
				if err != nil {
					writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_STATE_CHECK_FAILED", "证书状态读取失败", nil)
					return
				}
				failed = statuses[certificate.ID].CertStatus == store.CertStatusFailed
			}
			if approvalTargetBlocked(certificate.State, revoked, failed) {
				writeError(w, r, http.StatusConflict, "CERTIFICATE_REQUEST_TARGET_DISABLED", "申请关联的设备已停用", nil)
				return
			}
		}
	}
	if state == "approved" {
		for _, field := range []string{"vpn_password", "vpn_credential_mode", "vpn_password_hash", "vpn_password_encrypted", "password"} {
			if _, exists := body[field]; exists {
				writeError(w, r, http.StatusBadRequest, "VPN_PASSWORD_IMMUTABLE", "密码配置不可在审批时修改", nil)
				return
			}
		}
		edited := request
		type reviewConfig struct {
			CertificateName       *string               `json:"certificate_name"`
			Platform              *string               `json:"platform"`
			Reason                *string               `json:"reason"`
			ValidityDays          *int                  `json:"validity_days"`
			FixedIP               *string               `json:"fixed_ip"`
			Policy                *domain.RoutingPolicy `json:"policy"`
			CoverageExceptionNote *string               `json:"coverage_exception_note"`
			ReviewNote            *string               `json:"review_note"`
		}
		var cfg reviewConfig
		if err := json.Unmarshal(rawBody, &cfg); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "审批配置无效", nil)
			return
		}
		if cfg.CertificateName != nil {
			edited.CertificateName = strings.TrimSpace(*cfg.CertificateName)
		}
		if cfg.Platform != nil {
			normalized, ok := normalizeCertificateAssetPlatform(*cfg.Platform)
			if !ok {
				writeError(w, r, http.StatusBadRequest, "CERTIFICATE_REQUEST_INVALID", "平台无效，仅支持 Windows、macOS、Linux、iOS、Android 或其他", nil)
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
				if err := s.Store.ValidateFixedIP(r.Context(), request.CertificateID, fixedIP); err != nil {
					writeError(w, r, http.StatusBadRequest, "POLICY_REQUEST_INVALID", "固定 IP 不在地址池内或已被占用", nil)
					return
				}
			}
			edited.FixedIP = fixedIP
		}
		if request.CertificateID != nil {
			if revision, err := s.Store.LatestPolicyRevision(r.Context(), *request.CertificateID); err == nil {
				// The certificate already has an immutable policy revision. Approval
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
				policy.Source = string(domain.PolicySourceCertificateRequest)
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
			policy.Source = string(domain.PolicySourceCertificateRequest)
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
		if cfg.ReviewNote != nil {
			request.ReviewNote = strings.TrimSpace(*cfg.ReviewNote)
		}
		coverage := domain.CompareRequestedRoutes(request.RequestedRouteCIDRs, edited.Policy)
		if domain.RouteCoverageRequiresReview(coverage.Status) && strings.TrimSpace(edited.CoverageExceptionNote) == "" {
			writeError(w, r, http.StatusConflict, "POLICY_ROUTE_COVERAGE_REQUIRED", "请调整路由策略覆盖申请网段，或填写例外说明", map[string]any{"coverage": coverage})
			return
		}
		request = edited
	}
	if state == "rejected" {
		if err := s.Store.UpdateCertificateRequestReview(r.Context(), request, state, session.User.ID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, r, http.StatusConflict, "CERTIFICATE_REQUEST_REVIEW_CONFLICT", "申请不存在或已处理", nil)
				return
			}
			writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_REQUEST_REVIEW_FAILED", "证书申请处理失败", nil)
			return
		}
		auditFields := map[string]any{"state": state, "review_note": reviewNote}
		if strings.TrimSpace(request.CoverageExceptionNote) != "" {
			auditFields["coverage_exception_note"] = strings.TrimSpace(request.CoverageExceptionNote)
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate_request."+state, "certificate_request", &id, requestIDFromContext(r.Context()), "api", "succeeded", auditFields)
		if strings.TrimSpace(request.CoverageExceptionNote) != "" {
			_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate_request.coverage_exception", "certificate_request", &id, requestIDFromContext(r.Context()), "api", "accepted", map[string]any{
				"coverage_exception_note": request.CoverageExceptionNote,
				"coverage":                domain.CompareRequestedRoutes(request.RequestedRouteCIDRs, request.Policy),
			})
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate_request.rejected", "certificate_request", &id, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"state": state, "review_note": reviewNote})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state})
		return
	}
	// An approved request must always produce a queued issuance. Return a
	// conflict instead of 200 with issue_error so the UI never reports silent
	// success when the operation could not be created.
	operationID, err := s.autoIssueForRequest(r.Context(), w, r, request, &session.User.ID)
	if err != nil {
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate_request.auto_issue_failed", "certificate_request", &id, requestIDFromContext(r.Context()), "api", "failed", map[string]any{"error": err.Error()})
		if writeActiveOperationConflictFromError(w, r, err) {
			return
		}
		writeError(w, r, http.StatusConflict, "CERTIFICATE_REQUEST_AUTO_ISSUE_FAILED", "审批与签发任务创建失败："+err.Error(), map[string]any{"state": "pending"})
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate_request.approved", "certificate_request", &id, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"operation_id": operationID, "review_note": request.ReviewNote})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": "approved", "operation_id": operationID})
}

// autoIssueForRequest resolves or creates the certificate for an approved certificate
// request and queues the certificate_issue operation. The password
// configuration is frozen at submission time and is never changed during
// approval. Manual passwords are carried only as a hash or ciphertext in the
// operation input; automatic passwords are generated after all certificate
// steps succeed.
// approvalTargetBlocked reports whether approving a reissue request must be
// rejected. Failed issuance assets may be disabled in legacy rows, so a failed
// derived status is treated as recoverable just like a revoked certificate.
func approvalTargetBlocked(state domain.CertificateAssetState, revoked, failed bool) bool {
	return state == domain.CertificateAssetDisabled && !revoked && !failed
}

// reusablePolicyRevision reports whether an existing policy revision can be
// frozen into a new issuance task. Failed/rolled-back revisions must be rebuilt
// instead of blocking recovery of a failed certificate.
func reusablePolicyRevision(result string) bool {
	switch result {
	case "", "pending", "applied":
		return true
	default:
		return false
	}
}

func (s *Server) autoIssueForRequest(ctx context.Context, w http.ResponseWriter, r *http.Request, request store.CertificateRequest, actorID *uuid.UUID) (uuid.UUID, error) {
	if request.Kind == "quick_temp" || request.CertificateType == "temp" {
		return uuid.Nil, errors.New("temporary certificate requests bypass approval")
	}
	certificateID := request.CertificateID
	if err := s.checkDeleteInProgress(r, certificateID); err != nil {
		return uuid.Nil, err
	}
	var target operations.IssueTarget
	var newAsset *domain.CertificateAsset
	if certificateID == nil {
		name := strings.TrimSpace(request.CertificateName)
		if len(name) < 2 || len(name) > 64 {
			return uuid.Nil, errors.New("certificate name must be 2-64 characters")
		}
		platform, ok := normalizeCertificateAssetPlatform(request.Platform)
		if !ok {
			return uuid.Nil, fmt.Errorf("certificate platform is invalid: %s", request.Platform)
		}
		id := uuid.New()
		certificateID = &id
		newAsset = &domain.CertificateAsset{ID: id, UserID: &request.UserID, Name: name, Platform: platform, State: domain.CertificateAssetPending}
		target = operations.IssueTarget{ID: certificateID, UserID: &request.UserID, Name: name, Platform: platform}
	} else {
		target = operations.IssueTarget{ID: certificateID}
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
		policy.Source = string(domain.PolicySourceCertificateRequest)
	}
	policy.Inherited = false
	var policyRevisionID *uuid.UUID
	if certificateID != nil {
		if revision, err := s.Store.LatestPolicyRevision(ctx, *certificateID); err == nil && reusablePolicyRevision(revision.Result) {
			policyRevisionID = &revision.ID
			policy = domain.RoutingPolicy{Mode: revision.Mode, RouteCIDRs: revision.RouteCIDRs, DNSServers: revision.DNSServers, BypassDHCP: revision.BypassDHCP, Inherited: revision.Inherited, Source: string(revision.Source)}
		}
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
		CertificateAsset:      target,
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
	idempotencyKey := "certificate-request-issue:" + request.ID.String()
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "certificate_issue", TargetType: "certificate", TargetID: certificateID, State: "queued", RequestID: requestIDFromContext(ctx), CreatedAt: now, UpdatedAt: now}
	queued, err := s.Store.QueueCertificateIssuance(ctx, op, idempotencyKey, actorID, issueInput, newAsset, &request)
	if err != nil {
		return uuid.Nil, fmt.Errorf("review and issue transaction failed: %w", err)
	}
	return queued.ID, nil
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
	root, err := s.backupArchiveRoot()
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
	root, err := s.backupArchiveRoot()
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
	root, err := s.backupArchiveRoot()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_PATH_INVALID", "备份目录不可用", nil)
		return
	}
	id := uuid.New()
	dir, err := uploadedTarget(root, id.String())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_PATH_INVALID", "备份目录不可用", nil)
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_WRITE_FAILED", "备份目录写入失败", nil)
		return
	}
	removeDir := true
	defer func() {
		if removeDir {
			_ = os.RemoveAll(dir)
		}
	}()
	archive, fields, err := receiveMultipartArchive(w, r, dir, maxBackupUploadBytes)
	if err != nil {
		writeMultipartError(w, r, err, "BACKUP_ARCHIVE_REQUIRED", "BACKUP_ARCHIVE_TOO_LARGE", "BACKUP_WRITE_FAILED", "上传请求无效")
		return
	}
	defer os.Remove(archive.StagingPath)
	supplied := strings.TrimSpace(fields["sha256"])
	if supplied == "" || !strings.EqualFold(archive.SHA256, supplied) {
		writeError(w, r, http.StatusBadRequest, "BACKUP_CHECKSUM_MISMATCH", "备份归档摘要不匹配", nil)
		return
	}
	if err := operations.ValidateEncryptedBackupArchive(archive.StagingPath); err != nil {
		writeError(w, r, http.StatusBadRequest, "BACKUP_ARCHIVE_INVALID", "备份归档校验失败", nil)
		return
	}
	target, err := uploadedTarget(dir, operations.BackupArchiveFilename)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_PATH_INVALID", "备份目录不可用", nil)
		return
	}
	if err := os.Rename(archive.StagingPath, target); err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_WRITE_FAILED", "备份文件保存失败", nil)
		return
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "backup_create", TargetType: "backup", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	recordID, err := s.Store.CreateBackupRecord(r.Context(), map[string]any{"components": []string{"uploaded-archive"}, "source": "upload"}, "backups/"+id.String()+"/"+operations.BackupArchiveFilename, archive.SHA256, true, &session.User.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_RECORD_FAILED", "备份记录创建失败", nil)
		return
	}
	removeDir = false
	if err := s.Store.CompleteBackupRecord(r.Context(), recordID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_RECORD_FAILED", "备份记录登记失败", nil)
		return
	}
	if err := s.Store.VerifyBackupRecord(r.Context(), recordID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUP_RECORD_FAILED", "备份校验登记失败", nil)
		return
	}
	key := "backup-upload:" + op.RequestID + ":" + id.String()
	inputMap := map[string]any{"backup_id": id.String(), "actor_id": session.User.ID, "confirm": true, "sha256": archive.SHA256}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, key, &session.User.ID, inputMap); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "恢复任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "backup.uploaded", "backup", &id, op.RequestID, "api", "succeeded", map[string]any{"sha256": archive.SHA256, "size": archive.Size})
	writeJSON(w, http.StatusAccepted, map[string]any{"backup_id": id, "operation_id": op.ID, "sha256": archive.SHA256})
}

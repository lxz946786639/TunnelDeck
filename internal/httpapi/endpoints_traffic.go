package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

func (s *Server) trafficSeries(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	window := strings.TrimSpace(r.URL.Query().Get("window"))
	if window == "" {
		window = "day"
	}
	points, err := s.Store.TrafficSeries(r.Context(), window)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "TRAFFIC_WINDOW_INVALID", "流量统计窗口无效", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"window": window, "items": points, "unit": trafficSeriesUnit(window)})
}

func trafficSeriesUnit(window string) string {
	switch window {
	case "week":
		return "day"
	case "month":
		return "week"
	default:
		return "hour"
	}
}

func (s *Server) trafficRanks(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	window := strings.TrimSpace(r.URL.Query().Get("window"))
	if window == "" {
		window = "day"
	}
	groupBy := store.TrafficRankGroup(strings.TrimSpace(r.URL.Query().Get("group_by")))
	if groupBy == "" {
		groupBy = store.TrafficRankByCertificate
	}
	if groupBy != store.TrafficRankByCertificate && groupBy != store.TrafficRankByUser {
		writeError(w, r, http.StatusBadRequest, "TRAFFIC_GROUP_INVALID", "流量排行类型无效", nil)
		return
	}
	limit := queryLimit(r)
	if limit > 20 {
		limit = 20
	}
	items, err := s.Store.TrafficRanks(r.Context(), window, groupBy, limit)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "TRAFFIC_WINDOW_INVALID", "流量统计窗口无效", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"window": window, "group_by": groupBy, "items": items, "next_cursor": nil})
}

// myCertificateAssetCertificates returns the safe certificate history for one owned
// certificate, newest first. Private keys, fingerprints and PKI paths are never
// returned. The full history (including revoked rows) is what lets the portal
// tell a revoked certificate apart from one that is still issuing.
func (s *Server) myCertificateAssetCertificates(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/me/certificates/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || parts[1] != "certificates" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "证书标识无效", nil)
		return
	}
	if _, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, id); err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在或不属于当前账号", nil)
		return
	}
	certificates, err := s.Store.CertificateAssetCertificatesForCertificateAsset(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_LIST_FAILED", "证书状态读取失败", nil)
		return
	}
	items := make([]map[string]any, 0, len(certificates))
	for _, certificate := range certificates {
		items = append(items, map[string]any{
			"id": certificate.ID, "common_name": certificate.CommonName,
			"state": certificate.State, "serial": certificate.Serial,
			"not_before": certificate.NotBefore, "not_after": certificate.NotAfter,
			"issued_at": certificate.IssuedAt, "revoked_at": certificate.RevokedAt,
			"config_ready": certificate.ConfigReady,
			"metadata":     certificate.Metadata,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

// latestCertificateRevoked reports whether the certificate's newest issuance
// row is revoked. Revoking marks the certificate asset disabled, so the portal
// must consult the version history to tell "revoked" (delete/reissue allowed,
// credential operations closed) apart from an administrator-disabled asset.
func (s *Server) latestCertificateRevoked(ctx context.Context, certificateID uuid.UUID) (bool, error) {
	latest, err := s.Store.FindLatestCertificateByCertificateAsset(ctx, certificateID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return latest.State == domain.CertificateRevoked, nil
}

// ownedCertificateDeletable reports whether a portal owner may queue deletion.
// Pending/rejected requests and failed issuances never produced a usable
// certificate; revoked certificates are already dead and may be removed too.
func ownedCertificateDeletable(certificate domain.CertificateAsset, latestRevoked bool, derivedStatus string) bool {
	if latestRevoked || derivedStatus == store.CertStatusFailed {
		return true
	}
	switch certificate.State {
	case domain.CertificateAssetPending, domain.CertificateAssetRejected:
		return true
	default:
		return false
	}
}

// myCertificateAssetDelete allows a normal user to remove their own pending,
// rejected, revoked or issuance-failed certificate. It uses the same audit and
// asynchronous certificate_delete worker as the administrator delete flow.
func (s *Server) myCertificateAssetDelete(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	certificate, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在或不属于当前账号", nil)
		return
	}
	revoked, err := s.latestCertificateRevoked(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_STATE_CHECK_FAILED", "证书状态读取失败", nil)
		return
	}
	statuses, err := s.Store.ListCertificateAssetCertStatuses(r.Context(), []domain.CertificateAsset{certificate})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_STATE_CHECK_FAILED", "证书状态读取失败", nil)
		return
	}
	if !ownedCertificateDeletable(certificate, revoked, statuses[certificate.ID].CertStatus) {
		writeError(w, r, http.StatusConflict, "CERTIFICATE_DELETE_BLOCKED", "仅待审批、已拒绝、已吊销或签发失败的证书可删除", nil)
		return
	}
	if !s.verifyCertificateAssetDeleteQueueable(w, r, id) {
		return
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "certificate_delete", TargetType: "certificate", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	key := "portal-certificate-delete:" + id.String() + ":" + op.RequestID
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), key); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	if err := s.Store.BeginCertificateAssetDeletion(r.Context(), id); err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_DELETE_PREPARE_FAILED", "证书停用失败", nil)
		return
	}
	input := map[string]any{"certificate_id": id, "actor_id": session.User.ID}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, key, &session.User.ID, input); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "设备删除任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate.delete_requested", "certificate", &id, op.RequestID, "portal", "accepted", map[string]any{"certificate_id": id})
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}

// myCertificateAssetRename changes the display name and optional usage note
// after ownership checks. It does not alter CN, policy, certificate or IP state.
func (s *Server) myCertificateAssetRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/me/certificates/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 || parts[1] != "rename" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "证书标识无效", nil)
		return
	}
	var input struct {
		Name              string `json:"name"`
		DeviceDescription string `json:"device_description"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len([]rune(name)) > 64 {
		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_NAME_INVALID", "证书名称须为 1–64 个字符", nil)
		return
	}
	asset, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, id)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在或不属于当前账号", nil)
		return
	}
	if asset.CertificateType == "temp" {
		rejectImmutableTempCertificate(w, r)
		return
	}
	revoked, err := s.latestCertificateRevoked(r.Context(), id)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_STATE_CHECK_FAILED", "证书状态读取失败", nil)
		return
	}
	if revoked {
		writeError(w, r, http.StatusConflict, "CERTIFICATE_REVOKED", "证书已吊销，名称与凭据只能通过重签更新", nil)
		return
	}
	description := strings.TrimSpace(input.DeviceDescription)
	if len([]rune(description)) > 120 {
		writeError(w, r, http.StatusBadRequest, "CERTIFICATE_DESCRIPTION_INVALID", "设备说明不能超过 120 个字符", nil)
		return
	}
	if err := s.Store.UpdateOwnedCertificateAsset(r.Context(), session.User.ID, id, name, description); err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_RENAME_FAILED", "证书资料更新失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate.update_profile", "certificate", &id, requestIDFromContext(r.Context()), "portal", "succeeded", map[string]any{"name": name, "device_description": description})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func queryLimitPositive(r *http.Request, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))
	if err != nil || value <= 0 {
		value = fallback
	}
	if value > 200 {
		value = 200
	}
	return value
}

func decodeJSONStrict(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "请求 JSON 无效", nil)
		return false
	}
	return true
}

func decodeOptionalJSONStrict(w http.ResponseWriter, r *http.Request, target any) bool {
	if r.Body == nil {
		return true
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		writeError(w, r, http.StatusBadRequest, "INVALID_JSON", "请求 JSON 无效", nil)
		return false
	}
	return true
}

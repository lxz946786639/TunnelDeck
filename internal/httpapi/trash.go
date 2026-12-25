package httpapi

import (
	"database/sql"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
)

func (s *Server) trash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	items, err := s.Store.ListTrash(r.Context(), 200)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "TRASH_LIST_FAILED", "回收站读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Server) trashAction(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/trash/"), "/"), "/")
	if len(parts) < 2 || len(parts) > 3 || (parts[0] != "user" && parts[0] != "certificate") {
		writeError(w, r, http.StatusBadRequest, "INVALID_TRASH_TARGET", "回收站对象无效", nil)
		return
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "对象标识无效", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	if len(parts) == 3 {
		if parts[2] != "restore" || r.Method != http.MethodPost {
			writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
			return
		}
		if err := s.Store.RestoreTrash(r.Context(), parts[0], id); err != nil {
			if err == sql.ErrNoRows {
				writeError(w, r, http.StatusNotFound, "TRASH_ITEM_NOT_FOUND", "回收站对象不存在", nil)
			} else {
				writeError(w, r, http.StatusInternalServerError, "TRASH_RESTORE_FAILED", "恢复失败", nil)
			}
			return
		}
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "trash.restored", parts[0], &id, requestIDFromContext(r.Context()), "api", "succeeded", nil)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if r.Method != http.MethodDelete {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	if err := s.Store.PurgeTrash(r.Context(), parts[0], id); err != nil {
		if err == sql.ErrNoRows {
			writeError(w, r, http.StatusNotFound, "TRASH_ITEM_NOT_FOUND", "回收站对象不存在", nil)
		} else {
			writeError(w, r, http.StatusConflict, "TRASH_PURGE_FAILED", "永久删除失败", nil)
		}
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "trash.purged", parts[0], &id, requestIDFromContext(r.Context()), "api", "succeeded", nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, target domain.User) {
	if target.Role == domain.RoleAdmin {
		writeError(w, r, http.StatusConflict, "ADMIN_PROTECTED", "管理员账号不允许删除", nil)
		return
	}
	if target.Role == domain.RoleAdmin && target.State != domain.AccountDisabled {
		count, err := s.Store.CountActiveAdmins(r.Context())
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "ADMIN_COUNT_FAILED", "管理员数量核验失败", nil)
			return
		}
		if count <= 1 {
			writeError(w, r, http.StatusConflict, "LAST_ADMIN_PROTECTED", "不能删除最后一个管理员", nil)
			return
		}
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	now := time.Now().UTC()
	idempotency := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotency == "" {
		idempotency = "user-delete:" + target.ID.String() + ":" + requestIDFromContext(r.Context())
	}
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotency); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	activeDelete, err := s.Store.HasActiveUserDelete(r.Context(), target.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "USER_DELETE_CHECK_FAILED", "删除任务状态读取失败", nil)
		return
	}
	if activeDelete {
		writeError(w, r, http.StatusConflict, "USER_DELETE_PENDING", "用户删除任务正在执行", nil)
		return
	}
	certificateIDs, err := s.Store.ListUserCertificateIDs(r.Context(), target.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "USER_CERTIFICATE_LIST_FAILED", "用户证书读取失败", nil)
		return
	}
	for _, certificateID := range certificateIDs {
		if !s.verifyCertificateAssetDeleteQueueable(w, r, certificateID) {
			return
		}
	}
	op := domain.Operation{ID: uuid.New(), Type: "user_delete", TargetType: "user", TargetID: &target.ID, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	if err := s.Store.BeginUserDeletion(r.Context(), target.ID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "USER_DELETE_PREPARE_FAILED", "用户账号停用失败", nil)
		return
	}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotency, &session.User.ID, map[string]any{"user_id": target.ID, "actor_id": session.User.ID}); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "用户删除任务创建失败", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "user.delete_requested", "user", &target.ID, op.RequestID, "api", "accepted", map[string]any{"username": target.Username, "certificates": len(certificateIDs)})
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}

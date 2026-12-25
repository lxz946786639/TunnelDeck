package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/store"
)

func validNotificationType(value string) bool {
	switch value {
	case "", "all", store.NotificationTypeCertificateRequest, store.NotificationTypeUserVerification, store.NotificationTypeAlert, store.NotificationTypeOperation:
		return true
	default:
		return false
	}
}

func validNotificationStatus(value string) bool {
	return value == "" || value == "all" || value == store.NotificationStatusActive || value == store.NotificationStatusResolved
}
func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	q := r.URL.Query()
	filter := store.NotificationFilter{
		Type:     q.Get("type"),
		Status:   q.Get("status"),
		Limit:    queryLimit(r),
		Priority: q.Get("priority") == "true" || q.Get("priority") == "1",
	}
	if !validNotificationType(filter.Type) || !validNotificationStatus(filter.Status) {
		writeError(w, r, http.StatusBadRequest, "NOTIFICATION_FILTER_INVALID", "通知筛选条件无效", nil)
		return
	}
	if raw := q.Get("offset"); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil || offset < 0 {
			writeError(w, r, http.StatusBadRequest, "NOTIFICATION_OFFSET_INVALID", "通知分页参数无效", nil)
			return
		}
		filter.Offset = offset
	}
	page, err := s.Store.ListNotifications(r.Context(), session.User.ID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "NOTIFICATIONS_FAILED", "通知读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, page)
}
func (s *Server) notificationsMarkRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	var input struct {
		ID  string `json:"id"`
		All bool   `json:"all"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.All {
		if err := s.Store.MarkAllNotificationsRead(r.Context(), session.User.ID); err != nil {
			writeError(w, r, http.StatusInternalServerError, "NOTIFICATIONS_READ_FAILED", "通知标记失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	id, err := uuid.Parse(strings.TrimSpace(input.ID))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "NOTIFICATION_ID_INVALID", "通知标识无效", nil)
		return
	}
	if err := s.Store.MarkNotificationRead(r.Context(), session.User.ID, id); err != nil {
		if errors.Is(err, store.ErrNotificationNotFound) {
			writeError(w, r, http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "通知不存在或已删除", nil)
			return
		}
		writeError(w, r, http.StatusInternalServerError, "NOTIFICATIONS_READ_FAILED", "通知标记失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
func (s *Server) notificationSub(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	tail := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/notifications/"), "/")
	if tail == "resolved" {
		deleted, err := s.Store.DeleteResolvedNotifications(r.Context(), session.User.ID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "NOTIFICATIONS_DELETE_FAILED", "清理已处理通知失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": deleted})
		return
	}
	id, err := uuid.Parse(tail)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "NOTIFICATION_ID_INVALID", "通知标识无效", nil)
		return
	}
	if err := s.Store.DeleteNotification(r.Context(), session.User.ID, id); err != nil {
		switch {
		case errors.Is(err, store.ErrNotificationNotFound):
			writeError(w, r, http.StatusNotFound, "NOTIFICATION_NOT_FOUND", "通知不存在或已删除", nil)
		case errors.Is(err, store.ErrNotificationActive):
			writeError(w, r, http.StatusConflict, "NOTIFICATION_ACTIVE", "待处理通知暂不能删除", nil)
		default:
			writeError(w, r, http.StatusInternalServerError, "NOTIFICATIONS_DELETE_FAILED", "删除通知失败", nil)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

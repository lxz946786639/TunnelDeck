package httpapi

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"ovpn-admin/internal/store"
)

// notifications lists the admin inbox: pending certificate requests, unhandled
// alerts and operations that need attention, newest first. The read state is
// derived from notification_reads; unread_count counts entries without it.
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
	items, unread, err := s.Store.ListNotifications(r.Context(), session.User.ID, queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "NOTIFICATIONS_FAILED", "通知读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "unread_count": unread})
}

// notificationsMarkRead marks one notification key or, with all=true, every
// currently derived notification as read.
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
		Key string `json:"key"`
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
	key := strings.TrimSpace(input.Key)
	if key == "" {
		writeError(w, r, http.StatusBadRequest, "NOTIFICATION_KEY_REQUIRED", "缺少通知标识", nil)
		return
	}
	prefix, id, ok := strings.Cut(key, ":")
	switch prefix {
	case store.NotificationTypeCertificateRequest, store.NotificationTypeUserVerification, store.NotificationTypeAlert, store.NotificationTypeOperation:
	default:
		writeError(w, r, http.StatusBadRequest, "NOTIFICATION_KEY_INVALID", "通知标识无效", nil)
		return
	}
	if _, err := uuid.Parse(id); err != nil {
		writeError(w, r, http.StatusBadRequest, "NOTIFICATION_KEY_INVALID", "通知标识无效", nil)
		return
	}
	if err := s.Store.MarkNotificationRead(r.Context(), session.User.ID, key); err != nil {
		writeError(w, r, http.StatusInternalServerError, "NOTIFICATIONS_READ_FAILED", "通知标记失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

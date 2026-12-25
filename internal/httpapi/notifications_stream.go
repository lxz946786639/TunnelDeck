package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"tunneldeck-openvpn/internal/store"
)

var (
	notificationUpdateInterval    = 15 * time.Second
	notificationKeepAliveInterval = 10 * time.Second
)

// notificationsStream pushes the admin notification inbox as Server-Sent Events.
// The inbox is derived from live business rows, so this loop re-derives it and
// only emits a frame when the visible payload changes. Polling remains available
// through GET /notifications as a fallback for proxies or disconnected clients.
func (s *Server) notificationsStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	controller := http.NewResponseController(w)
	// A stream outlives ordinary request budgets. Clear both deadlines for the
	// lifetime of this response and let write errors or context cancellation
	// terminate it.
	_ = controller.SetReadDeadline(time.Time{})
	_ = controller.SetWriteDeadline(time.Time{})
	if _, ok := w.(http.Flusher); !ok {
		writeError(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "当前服务不支持实时通知流", nil)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if err := controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	updates := time.NewTicker(notificationUpdateInterval)
	keepAlive := time.NewTicker(notificationKeepAliveInterval)
	defer updates.Stop()
	defer keepAlive.Stop()

	var previous string
	writeFrame := func(frame string) bool {
		if _, err := io.WriteString(w, frame); err != nil {
			return false
		}
		if err := controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		return true
	}
	send := func() bool {
		page, err := s.Store.ListNotifications(ctx, session.User.ID, store.NotificationFilter{Limit: 20, Priority: true})
		if err != nil {
			// A transient database error must not terminate the stream; the
			// client keeps its last state and the next tick retries.
			return true
		}
		payload, err := json.Marshal(map[string]any{"items": page.Items, "unread_count": page.UnreadCount, "total": page.Total, "counts": page.Counts})
		if err != nil {
			return true
		}
		current := string(payload)
		if current == previous {
			return true
		}
		previous = current
		return writeFrame("event: notifications\ndata: " + current + "\n\n")
	}
	if !send() {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-updates.C:
			if _, err := s.Auth.RevalidateRequest(ctx, session.Token); err != nil {
				return
			}
			if !send() {
				return
			}
		case <-keepAlive.C:
			if _, err := s.Auth.RevalidateRequest(ctx, session.Token); err != nil {
				return
			}
			if !writeFrame(": keep-alive\n\n") {
				return
			}
		}
	}
}

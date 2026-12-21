package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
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
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "STREAM_UNSUPPORTED", "当前服务不支持实时通知流", nil)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ticker := time.NewTicker(15 * time.Second)
	keepAlive := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	defer keepAlive.Stop()

	var previous string
	send := func() {
		items, unread, err := s.Store.ListNotifications(ctx, session.User.ID, 100)
		if err != nil {
			// A transient database error must not terminate the stream; the
			// client keeps its last state and the next tick retries.
			return
		}
		payload, err := json.Marshal(map[string]any{"items": items, "unread_count": unread})
		if err != nil {
			return
		}
		current := string(payload)
		if current == previous {
			return
		}
		previous = current
		_, _ = fmt.Fprintf(w, "event: notifications\ndata: %s\n\n", current)
		flusher.Flush()
	}
	send()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			send()
		case <-keepAlive.C:
			_, _ = fmt.Fprint(w, ": keep-alive\n\n")
			flusher.Flush()
		}
	}
}

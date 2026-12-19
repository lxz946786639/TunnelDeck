package httpapi

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/domain"
)

type contextKey string

const (
	requestIDKey contextKey = "request_id"
	sessionKey   contextKey = "session"
)

func requestIDFromContext(ctx context.Context) string {
	if id, ok := ctx.Value(requestIDKey).(string); ok {
		return id
	}
	return ""
}

func sessionFromContext(ctx context.Context) (auth.Session, bool) {
	session, ok := ctx.Value(sessionKey).(auth.Session)
	return session, ok
}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if id == "" || len(id) > 100 {
			id = "req-" + uuid.NewString()
		}
		ctx := context.WithValue(r.Context(), requestIDKey, id)
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) withSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(s.Config.CookieName)
		if err != nil || cookie.Value == "" {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
			return
		}
		session, csrfHash, err := s.Auth.FromRequest(r.Context(), cookie.Value)
		if err != nil {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "会话已失效，请重新登录", nil)
			return
		}
		// Carry the plaintext CSRF token (the stored hash is the value the client
		// must echo back) so GET /me can re-issue it after a page reload.
		session = s.Auth.NewSessionWithCSRF(session.ID, session.User, session.Token, csrfHash)
		ctx := context.WithValue(r.Context(), sessionKey, session)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requireRole(role domain.Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session, ok := sessionFromContext(r.Context())
		if !ok || session.User.Role != role {
			writeError(w, r, http.StatusForbidden, "FORBIDDEN", "没有执行此操作的权限", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) withCSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		cookie, err := r.Cookie(s.Config.CookieName)
		if err != nil {
			writeError(w, r, http.StatusForbidden, "CSRF_REQUIRED", "缺少会话", nil)
			return
		}
		_, csrfHash, err := s.Auth.FromRequest(r.Context(), cookie.Value)
		if err != nil || !auth.CSRFMatches(csrfHash, r.Header.Get(s.Config.CSRFHeader)) {
			writeError(w, r, http.StatusForbidden, "CSRF_REQUIRED", "CSRF 校验失败", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

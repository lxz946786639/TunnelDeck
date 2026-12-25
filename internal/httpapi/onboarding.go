package httpapi

import "net/http"

// myOnboarding serves the portal first-run guide state. GET returns real
// progress signals the guide renders; POST records that the user finished or
// dismissed the guide so it does not interrupt them on every login.
func (s *Server) myOnboarding(w http.ResponseWriter, r *http.Request) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		downloaded, err := s.Store.HasUserDownloadedClientPackage(r.Context(), session.User.ID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "ONBOARDING_READ_FAILED", "引导进度读取失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"client_package_downloaded": downloaded})
	case http.MethodPost:
		if err := s.Store.MarkUserOnboardingCompleted(r.Context(), session.User.ID); err != nil {
			writeError(w, r, http.StatusInternalServerError, "ONBOARDING_UPDATE_FAILED", "引导状态保存失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
	}
}

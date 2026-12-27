package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/hostnat"
	"tunneldeck-openvpn/internal/hostprobe"
	"tunneldeck-openvpn/internal/operations"
	"tunneldeck-openvpn/internal/store"
)

type captchaService interface {
	Create(time.Time) (auth.Captcha, error)
	Verify(id, answer string, now time.Time) bool
}

type Server struct {
	Config  config.Config
	Store   *store.Store
	Auth    *auth.Service
	Captcha captchaService
	Agent   agentclient.Client
	// HostProbe orchestrates the one-shot netprobe collector; nil falls back
	// to a collector built from Config.DockerSocket.
	HostProbe hostprobe.Collector
	// HostNAT orchestrates the one-shot natprobe collector (read-only probe
	// and validated apply); nil falls back to a collector built from
	// Config.DockerSocket.
	HostNAT hostnat.Collector
	// HostIP caches the runtime-discovered host primary IPv4 address used as
	// the default client endpoint; nil (no Docker socket) disables the
	// auto-discovery fallback.
	HostIP *HostIPResolver
}

func NewServer(cfg config.Config, db *store.Store, agent agentclient.Client) *Server {
	s := &Server{Config: cfg, Store: db, Auth: &auth.Service{Store: db, Config: cfg}, Captcha: auth.NewCaptchaStore(), Agent: agent}
	if cfg.DockerSocket != "" {
		s.HostIP = NewHostIPResolver(hostprobe.New(cfg.DockerSocket))
	}
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", s.live)
	mux.HandleFunc("GET /health/ready", s.ready)
	mux.Handle("GET /api/v1/auth/captcha", http.HandlerFunc(s.captcha))
	// Public switch state for the auth pages; the register endpoint re-checks it.
	mux.Handle("GET /api/v1/auth/registration-status", http.HandlerFunc(s.registrationStatus))
	mux.Handle("/api/v1/auth/register", http.HandlerFunc(s.register))
	mux.Handle("/api/v1/auth/login", http.HandlerFunc(s.login))
	// Restricted internal endpoint used by the OpenVPN auth-user-pass-verify script.
	mux.Handle("POST /api/v1/openvpn/auth", http.HandlerFunc(s.openvpnAuth))

	// Public client-package endpoints: anonymous visitors may browse published
	// packages and download installers without logging in. Signed-in callers
	// keep role-based visibility (admins also see drafts) via the optional
	// session; exact patterns win over the /api/v1/ catch-all below.
	mux.Handle("GET /api/v1/client-packages", s.withOptionalSession(http.HandlerFunc(s.clientPackages)))
	mux.Handle("GET /api/v1/client-packages/{id}/download", s.withOptionalSession(http.HandlerFunc(s.clientPackageDownload)))

	protected := http.NewServeMux()
	protected.HandleFunc("POST /api/v1/auth/logout", s.logout)
	protected.HandleFunc("GET /api/v1/me", s.me)
	protected.HandleFunc("POST /api/v1/me/password", s.changePassword)
	protected.HandleFunc("PATCH /api/v1/me/profile", s.updateMyProfile)
	protected.Handle("/api/v1/me/verification", http.HandlerFunc(s.myVerification))
	protected.Handle("/api/v1/me/onboarding", http.HandlerFunc(s.myOnboarding))
	protected.HandleFunc("GET /api/v1/me/certificates", s.myCertificateAssets)
	protected.Handle("GET /api/v1/audit-events", requireRole(domain.RoleAdmin, http.HandlerFunc(s.auditEvents)))
	protected.Handle("GET /api/v1/operations", requireRole(domain.RoleAdmin, http.HandlerFunc(s.operationList)))
	protected.HandleFunc("GET /api/v1/operations/", s.getOperation)
	protected.Handle("POST /api/v1/operations", requireRole(domain.RoleAdmin, http.HandlerFunc(s.createOperation)))
	protected.Handle("/api/v1/users", requireRole(domain.RoleAdmin, http.HandlerFunc(s.users)))
	protected.Handle("/api/v1/user-verifications", requireRole(domain.RoleAdmin, http.HandlerFunc(s.verificationList)))
	protected.Handle("/api/v1/user-verifications/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.verificationAction)))
	protected.Handle("/api/v1/users/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.userAction)))
	protected.Handle("/api/v1/certificates", requireRole(domain.RoleAdmin, http.HandlerFunc(s.certificates)))
	protected.Handle("/api/v1/certificates/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.certificateAssetAction)))
	protected.Handle("/api/v1/trash", requireRole(domain.RoleAdmin, http.HandlerFunc(s.trash)))
	protected.Handle("/api/v1/trash/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.trashAction)))
	protected.Handle("/api/v1/certificates/issuance-preview", requireRole(domain.RoleAdmin, http.HandlerFunc(s.issuancePreview)))
	protected.Handle("/api/v1/certificates/issue", requireRole(domain.RoleAdmin, http.HandlerFunc(s.certificateIssue)))
	protected.Handle("/api/v1/network/defaults", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkDefaults)))
	protected.Handle("/api/v1/system/settings", requireRole(domain.RoleAdmin, http.HandlerFunc(s.systemSettings)))
	protected.Handle("/api/v1/system/temp-certificate-settings", requireRole(domain.RoleAdmin, http.HandlerFunc(s.tempCertificateSettings)))
	protected.Handle("/api/v1/network/pool", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkPool)))
	protected.Handle("GET /api/v1/network/pool/available", requireRole(domain.RoleAdmin, http.HandlerFunc(s.poolAvailable)))
	protected.Handle("/api/v1/network/discover", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkDiscover)))
	protected.Handle("/api/v1/network/discover/run", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkDiscoverRun)))
	protected.Handle("/api/v1/sessions/active", requireRole(domain.RoleAdmin, http.HandlerFunc(s.activeSessions)))
	protected.Handle("/api/v1/sessions", requireRole(domain.RoleAdmin, http.HandlerFunc(s.sessionHistory)))
	protected.Handle("/api/v1/traffic/summary", requireRole(domain.RoleAdmin, http.HandlerFunc(s.trafficSummary)))
	protected.Handle("/api/v1/traffic/series", requireRole(domain.RoleAdmin, http.HandlerFunc(s.trafficSeries)))
	protected.Handle("/api/v1/traffic/ranks", requireRole(domain.RoleAdmin, http.HandlerFunc(s.trafficRanks)))
	protected.Handle("/api/v1/alerts", requireRole(domain.RoleAdmin, http.HandlerFunc(s.alerts)))
	protected.Handle("/api/v1/alerts/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.alertAction)))
	protected.Handle("/api/v1/notifications", requireRole(domain.RoleAdmin, http.HandlerFunc(s.notifications)))
	protected.Handle("/api/v1/notifications/stream", requireRole(domain.RoleAdmin, http.HandlerFunc(s.notificationsStream)))
	protected.Handle("/api/v1/notifications/read", requireRole(domain.RoleAdmin, http.HandlerFunc(s.notificationsMarkRead)))
	protected.Handle("/api/v1/notifications/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.notificationSub)))
	protected.Handle("/api/v1/backups", requireRole(domain.RoleAdmin, http.HandlerFunc(s.backups)))
	protected.Handle("POST /api/v1/backups", requireRole(domain.RoleAdmin, http.HandlerFunc(s.backupCreate)))
	protected.Handle("/api/v1/backups/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.backupSub)))
	protected.Handle("/api/v1/certificate-requests", requireRole(domain.RoleAdmin, http.HandlerFunc(s.certificateRequestList)))
	protected.Handle("/api/v1/certificate-requests/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.certificateRequestAction)))
	protected.Handle("/api/v1/server/restart", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverRestart)))
	protected.Handle("GET /api/v1/server/status", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverStatus)))
	protected.Handle("GET /api/v1/server/routes", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverRoutes)))
	protected.Handle("POST /api/v1/server/routes", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverRouteCreate)))
	protected.Handle("POST /api/v1/server/routes/import", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverRouteImport)))
	protected.Handle("/api/v1/server/routes/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverRouteDelete)))
	protected.Handle("GET /api/v1/server/config/detail", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverConfigDetail)))

	// Phase 9 endpoints
	protected.Handle("GET /api/v1/me/system-settings", http.HandlerFunc(s.mySystemSettings))
	protected.HandleFunc("GET /api/v1/me/sessions", s.mySessions)
	protected.HandleFunc("GET /api/v1/me/traffic", s.myTraffic)
	// 门户可用性卡片数据源：任何已登录会话可读（与 /me/sessions 同模式），
	// 监控未开启时返回 enabled:false 且不查统计。
	protected.HandleFunc("GET /api/v1/me/endpoint-monitor", s.myEndpointMonitor)
	protected.Handle("/api/v1/me/certificate-requests", requireRole(domain.RoleUser, http.HandlerFunc(s.myCertificateRequests)))
	protected.Handle("POST /api/v1/me/quick-certificate-requests", requireRole(domain.RoleUser, http.HandlerFunc(s.myQuickCertificateRequests)))
	protected.Handle("/api/v1/me/certificate-requests/", requireRole(domain.RoleUser, http.HandlerFunc(s.myCertificateRequestAction)))
	protected.Handle("/api/v1/me/certificates", requireRole(domain.RoleUser, http.HandlerFunc(s.myCertificateAssets)))
	protected.Handle("/api/v1/me/certificates/", requireRole(domain.RoleUser, http.HandlerFunc(s.myCertificateAssetPortalSub)))
	protected.Handle("GET /api/v1/me/pool/available", requireRole(domain.RoleUser, http.HandlerFunc(s.poolAvailable)))
	protected.Handle("/api/v1/sessions/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.sessionDisconnect)))
	protected.Handle("/api/v1/server/config/revisions", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverConfigRevisions)))
	protected.Handle("/api/v1/server/config/revisions/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverConfigRevisionDelete)))
	protected.Handle("GET /api/v1/client-endpoint", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientEndpointGet)))
	protected.Handle("PUT /api/v1/client-endpoint", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientEndpointUpdate)))
	protected.Handle("GET /api/v1/client-endpoint/monitor", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientEndpointMonitorGet)))
	protected.Handle("PUT /api/v1/client-endpoint/monitor", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientEndpointMonitorUpdate)))
	protected.Handle("POST /api/v1/client-endpoint/test", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientEndpointTest)))
	protected.Handle("/api/v1/server/config/defaults", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverConfigDefaults)))
	protected.Handle("/api/v1/server/config/preview", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverConfigPreview)))
	protected.Handle("/api/v1/server/config/apply", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverConfigApply)))
	protected.Handle("/api/v1/server/config/rollback", requireRole(domain.RoleAdmin, http.HandlerFunc(s.serverConfigRollback)))
	protected.Handle("/api/v1/network/nat", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkNAT)))
	protected.Handle("POST /api/v1/network/nat/probe", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkNATProbe)))
	protected.Handle("POST /api/v1/network/nat/apply", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkNATApply)))
	protected.Handle("/api/v1/network/apply", requireRole(domain.RoleAdmin, http.HandlerFunc(s.networkApply)))
	protected.Handle("/api/v1/logs", requireRole(domain.RoleAdmin, http.HandlerFunc(s.logs)))
	protected.Handle("/api/v1/diagnostics/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.diagnostics)))
	protected.Handle("/api/v1/client-packages/upload", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientPackageCreate)))
	protected.Handle("/api/v1/client-packages/link", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientPackageCreate)))
	protected.Handle("/api/v1/client-packages/", requireRole(domain.RoleAdmin, http.HandlerFunc(s.clientPackageSub)))
	protected.Handle("/api/v1/users/import/preview", requireRole(domain.RoleAdmin, http.HandlerFunc(s.userImportPreview)))
	protected.Handle("/api/v1/users/import/apply", requireRole(domain.RoleAdmin, http.HandlerFunc(s.userImportApply)))

	mux.Handle("/api/v1/", withRequestID(s.withCSRF(s.withSession(protected))))
	return withRequestID(withRouteTimeouts(s.withStatic(mux)))
}

const (
	defaultRequestReadBudget  = 15 * time.Second
	defaultRequestWriteBudget = 30 * time.Second
	uploadRequestBudget       = 2 * time.Hour
)

// withRouteTimeouts applies bounded deadlines per request instead of using a
// blanket http.Server.WriteTimeout, which would terminate SSE streams.
func withRouteTimeouts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		switch {
		case r.URL.Path == "/api/v1/notifications/stream":
			_ = controller.SetReadDeadline(time.Time{})
			_ = controller.SetWriteDeadline(time.Time{})
		case isLongTransferRequest(r):
			deadline := time.Now().Add(uploadRequestBudget)
			_ = controller.SetReadDeadline(deadline)
			_ = controller.SetWriteDeadline(deadline)
			ctx, cancel := context.WithTimeout(r.Context(), uploadRequestBudget)
			defer cancel()
			r = r.WithContext(ctx)
		default:
			_ = controller.SetReadDeadline(time.Now().Add(defaultRequestReadBudget))
			_ = controller.SetWriteDeadline(time.Now().Add(defaultRequestWriteBudget))
			ctx, cancel := context.WithTimeout(r.Context(), defaultRequestWriteBudget)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

func isLongTransferRequest(r *http.Request) bool {
	if r.Method == http.MethodPost && (r.URL.Path == "/api/v1/backups/restore-upload" || r.URL.Path == "/api/v1/client-packages/upload") {
		return true
	}
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/download") {
		return false
	}
	return strings.HasPrefix(r.URL.Path, "/api/v1/backups/") || strings.HasPrefix(r.URL.Path, "/api/v1/client-packages/")
}

func (s *Server) withStatic(api http.Handler) http.Handler {
	staticDir := filepath.Clean(s.Config.StaticPath)
	if _, err := os.Stat(filepath.Join(staticDir, "index.html")); err != nil {
		return api
	}
	files := http.FileServer(http.Dir(staticDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/health/") {
			api.ServeHTTP(w, r)
			return
		}
		path := filepath.Join(staticDir, filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
		cleanRoot, _ := filepath.Abs(staticDir)
		cleanPath, _ := filepath.Abs(path)
		if cleanPath != cleanRoot && !strings.HasPrefix(cleanPath, cleanRoot+string(filepath.Separator)) {
			api.ServeHTTP(w, r)
			return
		}
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			files.ServeHTTP(w, r)
			return
		}
		index, err := fs.ReadFile(os.DirFS(staticDir), "index.html")
		if err != nil {
			api.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	})
}

func (s *Server) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "live"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DB.PingContext(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

type loginRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	CaptchaID   string `json:"captcha_id"`
	CaptchaText string `json:"captcha_text"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input loginRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	if !s.Captcha.Verify(input.CaptchaID, input.CaptchaText, time.Now().UTC()) {
		writeError(w, r, http.StatusBadRequest, "CAPTCHA_INVALID", "验证码错误或已过期，请刷新后重试", nil)
		return
	}
	session, err := s.Auth.Login(r.Context(), input.Username, input.Password, auth.SourceIP(r.RemoteAddr), r.UserAgent())
	if err != nil {
		status := http.StatusUnauthorized
		if strings.Contains(err.Error(), "locked") {
			status = http.StatusTooManyRequests
		}
		writeError(w, r, status, "LOGIN_FAILED", "用户名或密码错误", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: s.Config.CookieName, Value: session.Token, Path: "/", HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: s.systemSettingsCookieAge()})
	writeJSON(w, http.StatusOK, map[string]any{"user": session.User, "csrf_token": session.CSRFToken})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if session, ok := sessionFromContext(r.Context()); ok {
		_ = s.Store.RevokeSession(r.Context(), session.ID)
	}
	http.SetCookie(w, &http.Cookie{Name: s.Config.CookieName, Value: "", Path: "/", HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	// The browser loses its in-memory CSRF token on every page reload. Re-issue
	// it here (a GET, so CSRF does not apply) so subsequent writes succeed
	// without forcing the user to log in again.
	writeJSON(w, http.StatusOK, map[string]any{"user": session.User, "csrf_token": session.RawCSRFToken()})
}

type passwordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	session, _ := sessionFromContext(r.Context())
	var input passwordRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	_, encoded, err := s.Store.FindUserByUsername(r.Context(), session.User.Username)
	if err != nil || !s.Auth.VerifyPassword(encoded, input.CurrentPassword) {
		writeError(w, r, http.StatusBadRequest, "PASSWORD_INVALID", "当前密码错误", nil)
		return
	}
	hash, err := s.Auth.HashPassword(input.NewPassword)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "PASSWORD_INVALID", err.Error(), nil)
		return
	}
	if err := s.Store.SetPassword(r.Context(), session.User.ID, hash, false); err != nil {
		writeError(w, r, http.StatusInternalServerError, "PASSWORD_UPDATE_FAILED", "密码更新失败", nil)
		return
	}
	// Rotate the session: revoke every existing session for this user, then
	// mint a fresh one for the current request so the client keeps working
	// instead of being logged out mid-flight. The new token/CSRF are returned
	// so the browser can update its cookie and CSRF token atomically.
	_ = s.Store.RevokeUserSessions(r.Context(), session.User.ID)
	rotated, err := s.Auth.RotateSession(r.Context(), session.User.ID, auth.SourceIP(r.RemoteAddr), r.UserAgent())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SESSION_ROTATE_FAILED", "会话刷新失败，请重新登录", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: s.Config.CookieName, Value: rotated.Token, Path: "/", HttpOnly: true, Secure: s.Config.CookieSecure, SameSite: http.SameSiteLaxMode, MaxAge: s.systemSettingsCookieAge()})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "csrf_token": rotated.CSRFToken})
}

// updateMyProfile lets a signed-in user change only their own display name.
// Role, validity and note stay administrator-managed.
func (s *Server) updateMyProfile(w http.ResponseWriter, r *http.Request) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	var input struct {
		DisplayName string `json:"display_name"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	displayName := strings.TrimSpace(input.DisplayName)
	if len(displayName) < 1 || len(displayName) > 64 {
		writeError(w, r, http.StatusBadRequest, "USER_INVALID", "姓名长度必须为 1–64 位", nil)
		return
	}
	if err := s.Store.UpdateUserDisplayName(r.Context(), session.User.ID, displayName); err != nil {
		writeError(w, r, http.StatusInternalServerError, "USER_UPDATE_FAILED", "资料更新失败", nil)
		return
	}
	s.audit(r, &session.User.ID, "user.profile_updated", "user", &session.User.ID, "succeeded", map[string]any{"display_name": displayName})
	updated, err := s.Store.FindUser(r.Context(), session.User.ID)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": updated})
}

func (s *Server) myCertificateAssets(w http.ResponseWriter, r *http.Request) {
	session, _ := sessionFromContext(r.Context())
	certificates, err := s.Store.ListCertificateAssets(r.Context(), &session.User.ID, queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_LIST_FAILED", "证书列表读取失败", nil)
		return
	}
	// The portal needs one authoritative status per certificate: the latest
	// certificate row plus any live certificate operation. Deriving it here
	// keeps the frontend from having to guess "issuing" from stale flags.
	statuses, err := s.Store.ListCertificateAssetCertStatuses(r.Context(), certificates)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_STATUS_FAILED", "证书状态读取失败", nil)
		return
	}
	for index := range certificates {
		if status, ok := statuses[certificates[index].ID]; ok {
			derived := status
			certificates[index].PortalStatus = &derived
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": certificates, "next_cursor": nil})
}

func (s *Server) users(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		items, err := s.Store.ListUsers(r.Context(), queryLimit(r))
		if err != nil {
			writeError(w, r, 500, "USER_LIST_FAILED", "用户列表读取失败", nil)
			return
		}
		writeJSON(w, 200, map[string]any{"items": items, "next_cursor": nil})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, r, 405, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		Username    string      `json:"username"`
		DisplayName string      `json:"display_name"`
		Password    string      `json:"password"`
		Role        domain.Role `json:"role"`
		Temporary   bool        `json:"temporary"`
		ValidUntil  *time.Time  `json:"valid_until"`
		Note        string      `json:"note"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if input.Role == "" {
		input.Role = domain.RoleUser
	}
	if input.DisplayName == "" {
		input.DisplayName = input.Username
	}
	if input.Username == "" || input.Password == "" {
		writeError(w, r, 400, "USER_INVALID", "用户名和初始密码不能为空", nil)
		return
	}
	hash, err := s.Auth.HashPassword(input.Password)
	if err != nil {
		writeError(w, r, 400, "USER_INVALID", err.Error(), nil)
		return
	}
	now := time.Now().UTC()
	state := domain.AccountActive
	if input.Temporary {
		state = domain.AccountFirstLogin
	}
	u := domain.User{ID: uuid.New(), Username: input.Username, DisplayName: input.DisplayName, Source: "manual", Verified: false, RealName: "", Role: input.Role, AccountType: "long", State: state, ValidUntil: input.ValidUntil, Temporary: input.Temporary, Note: input.Note, MustChangePassword: true, CreatedAt: now, UpdatedAt: now}
	if input.Temporary {
		u.AccountType = "temp"
	}
	if err := s.Store.CreateUser(r.Context(), u, hash); err != nil {
		writeError(w, r, 409, "USER_CREATE_FAILED", "用户创建失败，用户名可能已存在", nil)
		return
	}
	if session, ok := sessionFromContext(r.Context()); ok {
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "user.create", "user", &u.ID, requestIDFromContext(r.Context()), "api", "succeeded", map[string]any{"username": u.Username})
	}
	writeJSON(w, 201, map[string]any{"user": u})
}

func (s *Server) userAction(w http.ResponseWriter, r *http.Request) {
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/users/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) == 0 {
		writeError(w, r, 400, "INVALID_ID", "用户标识无效", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, 400, "INVALID_ID", "用户标识无效", nil)
		return
	}
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}
	var renewDays *int
	if action == "renew" {
		if r.Method != http.MethodPost {
			writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
			return
		}
		var input struct {
			Days int `json:"days"`
		}
		if !decodeJSON(w, r, &input) {
			return
		}
		if input.Days < 1 || input.Days > 3650 {
			writeError(w, r, http.StatusBadRequest, "USER_RENEW_DAYS_INVALID", "续期天数必须在 1–3650 天之间", nil)
			return
		}
		renewDays = &input.Days
	}
	target, err := s.Store.FindUser(r.Context(), id)
	if err != nil {
		writeError(w, r, 404, "USER_NOT_FOUND", "用户不存在", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	if len(parts) == 1 && r.Method == http.MethodDelete {
		s.deleteUser(w, r, target)
		return
	}
	if target.DeletePending && action != "restore" {
		writeError(w, r, http.StatusConflict, "USER_DELETE_PENDING", "删除任务尚未完成；请重试删除任务或在回收站恢复", nil)
		return
	}
	if target.DeletePending && action == "restore" {
		active, checkErr := s.Store.HasActiveUserDelete(r.Context(), id)
		if checkErr != nil {
			writeError(w, r, http.StatusInternalServerError, "USER_DELETE_CHECK_FAILED", "删除任务状态读取失败", nil)
			return
		}
		if active {
			writeError(w, r, http.StatusConflict, "USER_DELETE_PENDING", "删除任务仍在执行，完成或失败后再恢复账号", nil)
			return
		}
	}
	switch action {
	case "disable":
		if target.Role == domain.RoleAdmin {
			writeError(w, r, http.StatusConflict, "ADMIN_PROTECTED", "管理员账号不允许停用", nil)
			return
		}
		if err := s.Store.SetUserState(r.Context(), id, domain.AccountDisabled); err != nil {
			writeError(w, r, 500, "USER_UPDATE_FAILED", "账号停用失败", nil)
			return
		}
		_ = s.Store.RevokeUserSessions(r.Context(), id)
		// Certificates and VPN credentials are disabled before the PKI cleanup
		// task starts, so a partial failure never leaves usable downloads behind.
		if err := s.Store.SetCertificateAssetStateForUser(r.Context(), id, domain.CertificateAssetDisabled); err != nil {
			writeError(w, r, 500, "USER_UPDATE_FAILED", "证书停用失败", nil)
			return
		}
		session, ok := sessionFromContext(r.Context())
		if !ok {
			writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
			return
		}
		now := time.Now().UTC()
		idempotency := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if idempotency == "" {
			idempotency = "user-disable:" + id.String() + ":" + requestIDFromContext(r.Context())
		}
		if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotency); err == nil {
			writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
			return
		}
		if active, err := s.Store.HasActiveUserDisable(r.Context(), id); err != nil {
			writeError(w, r, http.StatusInternalServerError, "USER_DISABLE_CHECK_FAILED", "停用任务状态读取失败", nil)
			return
		} else if active {
			writeError(w, r, http.StatusConflict, "USER_DISABLE_PENDING", "停用任务正在执行", nil)
			return
		}
		op := domain.Operation{ID: uuid.New(), Type: "user_disable", TargetType: "user", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
		if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotency, &session.User.ID, map[string]any{"user_id": target.ID, "actor_id": session.User.ID}); err != nil {
			writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "停用任务创建失败", nil)
			return
		}
		s.audit(r, &session.User.ID, "user.disable", "user", &id, "disabled", map[string]any{"username": target.Username, "operation_id": op.ID})
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "state": domain.AccountDisabled, "operation_id": op.ID, "operation": op})
	case "renew":
		if renewDays == nil {
			writeError(w, r, http.StatusBadRequest, "USER_RENEW_DAYS_INVALID", "续期天数必须在 1–3650 天之间", nil)
			return
		}
		now := time.Now().UTC()
		updatedUser, renewErr := s.Store.RenewTemporaryAccount(r.Context(), id, *renewDays, now)
		if renewErr != nil {
			if errors.Is(renewErr, store.ErrTemporaryAccountRenewalNotAllowed) {
				writeError(w, r, http.StatusConflict, "USER_RENEW_NOT_ALLOWED", "仅有效临时账号可以续期", nil)
			} else {
				writeError(w, r, http.StatusInternalServerError, "USER_RENEW_FAILED", "账号续期失败", nil)
			}
			return
		}
		s.audit(r, &session.User.ID, "user.renew", "user", &id, "succeeded", map[string]any{"username": target.Username, "days": *renewDays, "valid_until_before": target.ValidUntil, "valid_until_after": updatedUser.ValidUntil})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": updatedUser})
	case "restore":
		if active, err := s.Store.HasActiveUserDisable(r.Context(), id); err != nil {
			writeError(w, r, http.StatusInternalServerError, "USER_DISABLE_CHECK_FAILED", "停用任务状态读取失败", nil)
			return
		} else if active {
			writeError(w, r, http.StatusConflict, "USER_DISABLE_PENDING", "停用任务仍在执行，完成或失败后再恢复账号", nil)
			return
		}
		if err := s.Store.SetUserState(r.Context(), id, domain.AccountActive); err != nil {
			writeError(w, r, 500, "USER_UPDATE_FAILED", "账号恢复失败", nil)
			return
		}
		// Restored accounts must request a new certificate: every certificate of
		// the user is reset to a disabled, not-ready state with no current CN.
		certificatesReset, err := s.Store.ResetUserCertificatesForReissue(r.Context(), id)
		if err != nil {
			writeError(w, r, 500, "USER_RESTORE_FAILED", "账号恢复失败", nil)
			return
		}
		s.audit(r, &session.User.ID, "user.restore", "user", &id, "succeeded", map[string]any{"username": target.Username, "certificates_reset": certificatesReset})
		writeJSON(w, 202, map[string]any{"ok": true, "state": domain.AccountActive, "certificates_reset": certificatesReset})
	case "password-reset":
		var input struct {
			Password string `json:"password"`
		}
		if !decodeJSON(w, r, &input) {
			return
		}
		if len(input.Password) < s.Store.SystemSettingsValue().PasswordMinLength {
			writeError(w, r, 400, "PASSWORD_INVALID", fmt.Sprintf("密码长度至少 %d 位", s.Store.SystemSettingsValue().PasswordMinLength), nil)
			return
		}
		hash, hashErr := s.Auth.HashPassword(input.Password)
		if hashErr != nil {
			writeError(w, r, 400, "PASSWORD_INVALID", hashErr.Error(), nil)
			return
		}
		if err := s.Store.SetPassword(r.Context(), id, hash, true); err != nil {
			writeError(w, r, 500, "USER_UPDATE_FAILED", "密码重置失败", nil)
			return
		}
		_ = s.Store.RevokeUserSessions(r.Context(), id)
		s.audit(r, &session.User.ID, "user.password_reset", "user", &id, "succeeded", map[string]any{"username": target.Username})
		writeJSON(w, 200, map[string]any{"ok": true})
	default:
		if (action != "" && action != "update") || (r.Method != http.MethodPut && r.Method != http.MethodPatch) {
			writeError(w, r, 404, "NOT_FOUND", "接口不存在", nil)
			return
		}
		var input struct {
			DisplayName string      `json:"display_name"`
			Role        domain.Role `json:"role"`
			ValidUntil  *time.Time  `json:"valid_until"`
			Note        string      `json:"note"`
			RealName    *string     `json:"real_name"`
			Verified    *bool       `json:"verified"`
		}
		if !decodeJSON(w, r, &input) {
			return
		}
		role := input.Role
		if role == "" {
			role = target.Role
		}
		if target.Role == domain.RoleAdmin && role != domain.RoleAdmin {
			admins, countErr := s.Store.CountActiveAdmins(r.Context())
			if countErr == nil && admins <= 1 && target.State != domain.AccountDisabled {
				writeError(w, r, 409, "LAST_ADMIN_PROTECTED", "不能降低最后一个管理员的权限", nil)
				return
			}
		}
		displayName := input.DisplayName
		if displayName == "" {
			displayName = target.DisplayName
		}
		note := input.Note
		if note == "" {
			note = target.Note
		}
		realName, verified := target.RealName, target.Verified
		if input.RealName != nil {
			realName = strings.TrimSpace(*input.RealName)
		}
		if input.Verified != nil {
			verified = *input.Verified
		}
		if len([]rune(realName)) > 64 {
			writeError(w, r, http.StatusBadRequest, "USER_INVALID", "真实姓名不能超过 64 位", nil)
			return
		}
		if err := s.Store.UpdateUserAccount(r.Context(), id, displayName, role, input.ValidUntil, note, realName, verified); err != nil {
			writeError(w, r, 500, "USER_UPDATE_FAILED", "账号更新失败", nil)
			return
		}
		if role != target.Role {
			_ = s.Store.RevokeUserSessions(r.Context(), id)
		}
		updated, _ := s.Store.FindUser(r.Context(), id)
		s.audit(r, &session.User.ID, "user.update", "user", &id, "succeeded", map[string]any{"username": updated.Username, "role": string(role)})
		writeJSON(w, 200, map[string]any{"user": updated})
	}
}

// audit writes an audit event without failing the request when the audit
// insert itself fails.
func (s *Server) audit(r *http.Request, actorID *uuid.UUID, action, targetType string, targetID *uuid.UUID, result string, diff any) {
	_ = s.Store.InsertAudit(r.Context(), actorID, action, targetType, targetID, requestIDFromContext(r.Context()), "api", result, diff)
}

func (s *Server) certificates(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		items, err := s.Store.ListCertificateAssets(r.Context(), nil, queryLimit(r))
		if err != nil {
			writeError(w, r, 500, "CERTIFICATE_LIST_FAILED", "证书列表读取失败", nil)
			return
		}
		// The admin list uses the same authoritative derivation as the portal:
		// a certificate whose latest issuance task failed and has no certificate row
		// shows "failed" instead of the misleading "unissued".
		statuses, err := s.Store.ListCertificateAssetCertStatuses(r.Context(), items)
		if err != nil {
			writeError(w, r, 500, "CERTIFICATE_STATUS_FAILED", "证书状态读取失败", nil)
			return
		}
		for index := range items {
			if status, ok := statuses[items[index].ID]; ok {
				derived := status
				items[index].PortalStatus = &derived
			}
		}
		writeJSON(w, 200, map[string]any{"items": items, "next_cursor": nil})
		return
	}
	writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请通过证书签发流程创建证书", nil)
}

func (s *Server) certificateAssetAction(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/certificates/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, 404, "NOT_FOUND", "接口不存在", nil)
		return
	}
	// Route Phase 9 sub-paths to their handlers.
	if len(parts) >= 2 {
		switch parts[1] {
		case "routing-policy", "ip-allocation", "profile-download", "vpn-credential":
			s.certificateSub(w, r)
			return
		case "renew", "rotate", "revoke":
			s.certificateAction(w, r)
			return
		case "timeline":
			if r.Method != http.MethodGet {
				writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
				return
			}
			id, err := uuid.Parse(parts[0])
			if err != nil {
				writeError(w, r, http.StatusBadRequest, "INVALID_ID", "证书标识无效", nil)
				return
			}
			certificate, err := s.Store.FindCertificateAsset(r.Context(), id)
			if err != nil {
				writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
				return
			}
			s.writeCertificateTimeline(w, r, certificate)
			return
		}
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, 400, "INVALID_ID", "证书标识无效", nil)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		d, err := s.Store.FindCertificateAsset(r.Context(), id)
		if err != nil {
			writeError(w, r, 404, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
			return
		}
		writeJSON(w, 200, map[string]any{"certificate": d})
		return
	}
	if len(parts) == 1 && r.Method == http.MethodDelete {
		s.deleteCertificateAsset(w, r, id)
		return
	}
	if len(parts) == 2 && parts[1] == "policy-revisions" {
		if asset, lookupErr := s.Store.FindCertificateAsset(r.Context(), id); lookupErr == nil && asset.CertificateType == "temp" {
			rejectImmutableTempCertificate(w, r)
			return
		}
		revisions, err := s.Store.ListPolicyRevisions(r.Context(), id, 50)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "POLICY_REVISION_LIST_FAILED", "策略版本列表读取失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": revisions, "next_cursor": nil})
		return
	}
	if len(parts) == 2 && (parts[1] == "disable" || parts[1] == "restore") {
		if parts[1] == "restore" {
			if err := s.checkActiveOperation(r, id); err != nil {
				if writeActiveOperationConflictFromError(w, r, err) {
					return
				}
				writeError(w, r, http.StatusInternalServerError, "CERTIFICATE_OPERATION_CHECK_FAILED", "证书任务状态读取失败", nil)
				return
			}
		}
		state := domain.CertificateAssetDisabled
		if parts[1] == "restore" {
			state = domain.CertificateAssetActive
		}
		if err := s.Store.SetCertificateAssetState(r.Context(), id, state); err != nil {
			writeError(w, r, 404, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
			return
		}
		writeJSON(w, 202, map[string]any{"ok": true, "state": state})
		return
	}
	writeError(w, r, 404, "NOT_FOUND", "接口不存在", nil)
}

// deleteCertificateAsset immediately disables the certificate and queues PKI cleanup.
func (s *Server) deleteCertificateAsset(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if _, err := s.Store.FindCertificateAsset(r.Context(), id); err != nil {
		writeError(w, r, http.StatusNotFound, "CERTIFICATE_NOT_FOUND", "证书不存在", nil)
		return
	}
	if !s.verifyCertificateAssetDeleteQueueable(w, r, id) {
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "certificate_delete", TargetType: "certificate", TargetID: &id, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		key = "certificate-delete:" + id.String() + ":" + op.RequestID
	}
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
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate.delete_requested", "certificate", &id, op.RequestID, "api", "accepted", map[string]any{"certificate_id": id})
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}
func (s *Server) getOperation(w http.ResponseWriter, r *http.Request) {
	id, err := uuidFromPath(r.URL.Path, "/api/v1/operations/")
	if err != nil {
		writeError(w, r, 400, "INVALID_ID", "任务标识无效", nil)
		return
	}
	o, err := s.Store.GetOperation(r.Context(), id)
	if err != nil {
		writeError(w, r, 404, "OPERATION_NOT_FOUND", "任务不存在", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	ownsCertificate := func(certificateID uuid.UUID) bool {
		_, err := s.Store.FindOwnedCertificateAsset(r.Context(), session.User.ID, certificateID)
		return err == nil
	}
	if !canReadOperation(o, session, ownsCertificate) {
		writeError(w, r, 403, "FORBIDDEN", "没有查看此任务的权限", nil)
		return
	}
	writeJSON(w, 200, map[string]any{"operation": o})
}

// canReadOperation lets administrators read any task. Other users may read
// tasks targeting themselves, plus certificate lifecycle tasks for certificates
// they own (for example a portal renewal progress poll).
func canReadOperation(op domain.Operation, session auth.Session, ownsCertificate func(uuid.UUID) bool) bool {
	if session.User.Role == domain.RoleAdmin {
		return true
	}
	if op.TargetID != nil && *op.TargetID == session.User.ID {
		return true
	}
	return op.TargetType == "certificate" && op.TargetID != nil && ownsCertificate != nil && ownsCertificate(*op.TargetID)
}

type createOperationRequest struct {
	Type       string         `json:"type"`
	TargetType string         `json:"target_type"`
	TargetID   *uuid.UUID     `json:"target_id"`
	Input      map[string]any `json:"input"`
}

func (s *Server) createOperation(w http.ResponseWriter, r *http.Request) {
	var input createOperationRequest
	if !decodeJSON(w, r, &input) {
		return
	}
	if err := operations.ValidateType(input.Type); err != nil || input.TargetType == "" || operations.IsSystemOnlyType(input.Type) {
		writeError(w, r, http.StatusBadRequest, "OPERATION_INVALID", "任务类型或目标无效", nil)
		return
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		idempotencyKey = requestIDFromContext(r.Context())
	}
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "operation": existing, "replayed": true})
		return
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: input.Type, TargetType: input.TargetType, TargetID: input.TargetID, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	if err := s.Store.CreateOperationWithInput(r.Context(), op, idempotencyKey, &session.User.ID, input.Input); err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "任务创建失败，可能存在重复提交", nil)
		return
	}
	_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "operation.create", input.TargetType, input.TargetID, op.RequestID, "api", "accepted", map[string]any{"type": input.Type})
	writeJSON(w, http.StatusAccepted, map[string]any{"operation_id": op.ID, "operation": op})
}

func (s *Server) auditEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	items, err := s.Store.ListAuditEvents(r.Context(), queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "AUDIT_LIST_FAILED", "审计记录读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Server) operationList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	items, err := s.Store.ListOperations(r.Context(), queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "OPERATION_LIST_FAILED", "任务列表读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

// issuancePreview validates a certificate issuance request without creating
// any records. It returns the resolved policy, quota status and blockers.
func (s *Server) issuancePreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		UserID            *uuid.UUID           `json:"user_id"`
		CertificateID     *uuid.UUID           `json:"certificate_id"`
		Name              string               `json:"name"`
		Platform          string               `json:"platform"`
		Policy            domain.RoutingPolicy `json:"policy"`
		FixedIP           string               `json:"fixed_ip"`
		ValidityDays      int                  `json:"validity_days"`
		VpnCredentialMode string               `json:"vpn_credential_mode"`
		VpnPassword       string               `json:"vpn_password"`
		PolicyRevisionID  *uuid.UUID           `json:"policy_revision_id"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	blockers := make([]string, 0)
	if !s.Auth.VpnCredentialConfigured() {
		blockers = append(blockers, "VPN 密码加密密钥未配置")
	}
	if input.CertificateID == nil && (len(strings.TrimSpace(input.Name)) < 2 || len(strings.TrimSpace(input.Name)) > 64) {
		blockers = append(blockers, "证书名称长度必须为 2–64 位")
	}
	if input.CertificateID == nil && input.UserID != nil {
		count, err := s.Store.CountOwnedCertificateAssets(r.Context(), *input.UserID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "QUOTA_CHECK_FAILED", "设备额度检查失败", nil)
			return
		}
		limit := s.Store.SystemSettingsValue().CertificateAssetLimitPerUser
		if count >= limit {
			blockers = append(blockers, fmt.Sprintf("该用户已有 %d/%d 张证书，达到上限", count, limit))
		}
	} else if input.CertificateID != nil {
		asset, err := s.Store.FindCertificateAsset(r.Context(), *input.CertificateID)
		if err != nil {
			blockers = append(blockers, "证书不存在")
		} else if asset.CertificateType == "temp" {
			blockers = append(blockers, "临时证书不允许重新签发或轮换")
		} else if input.UserID != nil && (asset.UserID == nil || *asset.UserID != *input.UserID) {
			blockers = append(blockers, "证书不属于所选用户")
		}
	}
	if input.FixedIP != "" {
		if _, err := netip.ParseAddr(input.FixedIP); err != nil {
			blockers = append(blockers, "固定 IP 格式无效")
		}
	}
	if _, err := operations.NormalizeValidityDays(input.ValidityDays); err != nil {
		blockers = append(blockers, "证书有效期必须在 1–3650 天之间")
	}
	mode, modeErr := operations.NormalizeIssueCredentialMode(input.VpnCredentialMode)
	if modeErr != nil {
		blockers = append(blockers, modeErr.Error())
	} else if mode == "manual" {
		if err := operations.ValidateManualVpnPassword(input.VpnPassword, s.Store.SystemSettingsValue().PasswordMinLength); err != nil {
			blockers = append(blockers, fmt.Sprintf("手动密码至少 %d 位", s.Store.SystemSettingsValue().PasswordMinLength))
		}
	}
	policy := input.Policy
	if input.PolicyRevisionID != nil {
		revision, err := s.Store.FindPolicyRevisionByID(r.Context(), *input.PolicyRevisionID)
		if err != nil {
			blockers = append(blockers, "路由策略版本不存在")
		} else if input.CertificateID == nil || revision.CertificateID != *input.CertificateID {
			blockers = append(blockers, "路由策略版本不属于该证书")
		} else if revision.Result == "failed" || revision.Result == "manual_recovery_required" {
			blockers = append(blockers, "路由策略版本需人工恢复，不能用于签发")
		} else {
			// A frozen revision is authoritative; ignore any policy payload
			// supplied alongside it so preview matches the orchestrator.
			policy = domain.RoutingPolicy{Mode: revision.Mode, RouteCIDRs: revision.RouteCIDRs, DNSServers: revision.DNSServers, Inherited: revision.Inherited, Source: string(revision.Source)}
		}
	}
	if policy.Mode == "" {
		policy.Mode = domain.PolicyFullTunnel
	}
	// Mirror the issuance orchestrator (freezePolicy): both validate against
	// the server allowlists (empty = unrestricted, configured = strict), so the
	// preview must use the same prefixes.
	defaults, _ := s.Store.LatestNetworkDefaults(r.Context())
	normalized, err := policy.Normalize(parsePrefixes(defaults.AllowedRoutes), parsePrefixes(defaults.AllowedDNS), netip.Prefix{})
	if err != nil {
		blockers = append(blockers, err.Error())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"blockers": blockers,
		"policy":   normalized,
		"quota":    map[string]any{"limit": s.Store.SystemSettingsValue().CertificateAssetLimitPerUser},
	})
}

// certificateIssue creates a certificate_issue operation with the frozen
// policy and certificate target. The orchestrator executes the full flow.
func (s *Server) certificateIssue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		UserID                *uuid.UUID           `json:"user_id"`
		CertificateID         *uuid.UUID           `json:"certificate_id"`
		Name                  string               `json:"name"`
		Platform              string               `json:"platform"`
		Note                  string               `json:"note"`
		DeviceDescription     string               `json:"device_description"`
		Policy                domain.RoutingPolicy `json:"policy"`
		FixedIP               string               `json:"fixed_ip"`
		Purpose               string               `json:"purpose"`
		RequestID             *uuid.UUID           `json:"request_id"`
		ValidityDays          int                  `json:"validity_days"`
		VpnCredentialMode     string               `json:"vpn_credential_mode"`
		VpnPassword           string               `json:"vpn_password"`
		PolicyRevisionID      *uuid.UUID           `json:"policy_revision_id"`
		RequestedRouteCIDRs   []string             `json:"requested_route_cidrs"`
		CoverageExceptionNote string               `json:"coverage_exception_note"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !s.Auth.VpnCredentialConfigured() {
		writeError(w, r, http.StatusServiceUnavailable, "VPN_CREDENTIAL_SECRET_MISSING", "VPN 密码加密密钥未配置，无法签发证书", nil)
		return
	}
	if input.CertificateID != nil {
		if asset, lookupErr := s.Store.FindCertificateAsset(r.Context(), *input.CertificateID); lookupErr == nil && asset.CertificateType == "temp" {
			rejectImmutableTempCertificate(w, r)
			return
		}
	}
	if s.rejectDeleteInProgress(w, r, input.CertificateID) {
		return
	}
	days, err := operations.NormalizeValidityDays(input.ValidityDays)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_VALIDITY_DAYS", "证书有效期必须在 1–3650 天之间", nil)
		return
	}
	mode, err := operations.NormalizeIssueCredentialMode(input.VpnCredentialMode)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_VPN_CREDENTIAL_MODE", err.Error(), nil)
		return
	}
	// 提交时即校验固定 IP：不在地址池内、已被占用或正被在线会话租用的
	// 地址直接拒绝，不再等异步签发任务执行时才失败。
	fixedIP := strings.TrimSpace(input.FixedIP)
	if fixedIP != "" {
		if err := s.Store.ValidateFixedIP(r.Context(), input.CertificateID, fixedIP); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_FIXED_IP", "固定 IP 不在地址池内，或已被占用/正被在线会话使用", nil)
			return
		}
	}
	passwordHash := ""
	encryptedPassword := ""
	if mode == "manual" {
		if err := operations.ValidateManualVpnPassword(input.VpnPassword, s.Store.SystemSettingsValue().PasswordMinLength); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_VPN_PASSWORD", fmt.Sprintf("手动密码至少 %d 位", s.Store.SystemSettingsValue().PasswordMinLength), nil)
			return
		}
		passwordHash, err = s.Auth.HashPassword(input.VpnPassword)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_HASH_FAILED", "密码处理失败", nil)
			return
		}
		encryptedPassword, err = s.Auth.EncryptVpnSecret(input.VpnPassword)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "VPN_PASSWORD_ENCRYPT_FAILED", "密码处理失败", nil)
			return
		}
	}
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	purpose := input.Purpose
	if purpose == "" {
		purpose = string(domain.PurposeIssue)
	}
	// request_id 仅用于把一次性密码投递到对应的证书申请行；必须是
	// 已通过且未揭示密码的申请，否则忽略（不影响签发本身）。
	var requestID *uuid.UUID
	if input.RequestID != nil {
		if request, err := s.Store.FindCertificateRequest(r.Context(), *input.RequestID); err == nil && request.State == "approved" && request.PasswordRevealedAt == nil && request.VpnUsername == "" {
			requestID = input.RequestID
		}
	}
	// 未显式指定时，若该设备存在已通过且未投递密码的申请，自动关联，
	// 使签发产生的密码能投递到用户的申请界面。
	if requestID == nil && input.CertificateID != nil {
		if pending, err := s.Store.FindPendingRevealRequest(r.Context(), *input.CertificateID); err == nil {
			requestID = &pending.ID
		}
	}
	assetID := input.CertificateID
	var newAsset *domain.CertificateAsset
	if assetID == nil {
		id := uuid.New()
		assetID = &id
		newAsset = &domain.CertificateAsset{ID: id, UserID: input.UserID, Name: input.Name, Platform: input.Platform, Note: input.Note, DeviceDescription: input.DeviceDescription, State: domain.CertificateAssetPending}
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idempotencyKey == "" || len(idempotencyKey) > 200 {
		idempotencyKey = requestIDFromContext(r.Context())
	}
	if existing, err := s.Store.FindOperationByIdempotencyKey(r.Context(), idempotencyKey); err == nil {
		if existing.Type != "certificate_issue" || existing.TargetType != "certificate" || existing.TargetID == nil || (input.CertificateID != nil && *existing.TargetID != *assetID) {
			writeError(w, r, http.StatusConflict, "IDEMPOTENCY_KEY_REUSED", "幂等键已用于其他操作", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"operation_id": existing.ID, "certificate_id": existing.TargetID, "operation": existing, "replayed": true})
		return
	}
	commonName := "td-dev-" + uuid.NewString()[:8]
	target := operations.IssueTarget{New: false, ID: assetID, UserID: input.UserID, Name: input.Name, Platform: input.Platform, Note: input.Note, DeviceDescription: input.DeviceDescription}
	issueInput := operations.IssueInput{
		CommonName:            commonName,
		Purpose:               purpose,
		Policy:                input.Policy,
		PolicyRevisionID:      input.PolicyRevisionID,
		RequestedRouteCIDRs:   input.RequestedRouteCIDRs,
		CoverageExceptionNote: input.CoverageExceptionNote,
		FixedIP:               fixedIP,
		ActorID:               &session.User.ID,
		CertificateAsset:      target,
		RequestID:             requestID,
		ValidityDays:          days,
		VpnCredentialMode:     mode,
		VpnPasswordHash:       passwordHash,
		VpnPasswordEncrypted:  encryptedPassword,
		VpnPasswordSource:     mode,
	}
	now := time.Now().UTC()
	op := domain.Operation{ID: uuid.New(), Type: "certificate_issue", TargetType: "certificate", TargetID: assetID, State: "queued", RequestID: requestIDFromContext(r.Context()), CreatedAt: now, UpdatedAt: now}
	queued, err := s.Store.QueueCertificateIssuance(r.Context(), op, idempotencyKey, &session.User.ID, issueInput, newAsset, nil)
	if err != nil {
		writeError(w, r, http.StatusConflict, "OPERATION_CREATE_FAILED", "签发任务创建失败，可能存在重复提交", nil)
		return
	}
	replayed := queued.ID != op.ID
	if !replayed {
		_ = s.Store.InsertAudit(r.Context(), &session.User.ID, "certificate.issue_requested", "certificate", assetID, queued.RequestID, "api", "accepted", map[string]any{"common_name": commonName, "purpose": purpose, "operation_id": queued.ID, "validity_days": days, "vpn_credential_mode": mode})
	}
	certificateID := queued.TargetID
	if certificateID == nil {
		certificateID = assetID
	}
	status := http.StatusAccepted
	if replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"operation_id": queued.ID, "certificate_id": certificateID, "operation": queued, "replayed": replayed})
}

// networkDefaults returns or saves the global routing and DNS defaults.
func (s *Server) networkDefaults(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		defaults, err := s.Store.LatestNetworkDefaults(r.Context())
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "NETWORK_DEFAULTS_FAILED", "全局默认读取失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"defaults": defaults})
		return
	}
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		Mode           string   `json:"mode"`
		DNSServers     []string `json:"dns_servers"`
		AllowedRoutes  []string `json:"allowed_routes"`
		DefaultRoutes  []string `json:"default_routes"`
		AllowedDNS     []string `json:"allowed_dns"`
		NATEnabled     bool     `json:"nat_enabled"`
		NATChain       string   `json:"nat_chain"`
		ForwardEnabled bool     `json:"forward_enabled"`
		// UpdatedAt is echoed back by the frontend from the GET response. The
		// decoder disallows unknown fields, so accept (and ignore) it to avoid
		// rejecting an otherwise-valid save as INVALID_JSON.
		UpdatedAt *time.Time `json:"updated_at"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	mode := strings.TrimSpace(input.Mode)
	if mode == "" {
		mode = string(domain.PolicyFullTunnel)
	}
	if mode != string(domain.PolicyFullTunnel) && mode != string(domain.PolicySplitTunnel) {
		writeError(w, r, http.StatusBadRequest, "INVALID_ROUTE_MODE", "默认路由模式必须为 full_tunnel 或 split_tunnel", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	// NAT 规则链在保存时就校验（而不是等到“应用到宿主机”才报错）：
	// 空值回退为默认链名，非法字符或与内建/Docker 链名冲突则直接拒绝。
	natChain := strings.TrimSpace(input.NATChain)
	if natChain == "" {
		natChain = store.DefaultNATChain
	}
	if err := hostnat.ValidateChainName(natChain); err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_NAT_CHAIN", "NAT 规则链不合法", map[string]any{"detail": err.Error()})
		return
	}
	defaults := store.NetworkDefaults{
		// RouteCIDRs retired: the authoritative default-route source is the
		// server_routes table (see /api/v1/server/routes).
		Mode: mode, DNSServers: input.DNSServers,
		AllowedRoutes: input.AllowedRoutes, DefaultRoutes: input.DefaultRoutes, AllowedDNS: input.AllowedDNS,
		NATEnabled: input.NATEnabled, NATChain: natChain, ForwardEnabled: input.ForwardEnabled,
	}
	// 保存前校验默认值与批准范围自洽：默认 DNS / 默认推送网段越出批准范围时，
	// 用户提交证书申请的策略快照会校验失败，导致所有申请被阻塞且错误对用户
	// 不可理解。矛盾配置在保存入口直接拒绝，所有环境一致生效，不依赖前端。
	if err := validateNetworkDefaultsConsistency(defaults); err != nil {
		writeError(w, r, http.StatusBadRequest, "NETWORK_DEFAULTS_INVALID", err.Error(), nil)
		return
	}
	if err := s.Store.SaveNetworkDefaults(r.Context(), defaults, &session.User.ID); err != nil {
		writeError(w, r, http.StatusInternalServerError, "NETWORK_DEFAULTS_SAVE_FAILED", "全局默认保存失败", nil)
		return
	}
	s.audit(r, &session.User.ID, "network.defaults_saved", "system", nil, "succeeded", nil)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

// networkPool returns address pool usage statistics.
func (s *Server) networkPool(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	usage, err := s.Store.PoolUsageStats(r.Context())
	if err != nil {
		writeError(w, r, http.StatusNotFound, "POOL_NOT_FOUND", "地址池不存在", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pool": usage})
}

// poolAvailable returns the addresses of the default pool that can currently
// be assigned as a fixed IP, so the fixed-IP forms can offer a pick-list
// instead of free text. Shared by the admin and portal routes.
func (s *Server) poolAvailable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	pool, available, err := s.Store.PoolAvailableIPs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusNotFound, "POOL_NOT_FOUND", "地址池不存在或不可用", nil)
		return
	}
	var next any
	if len(available) > 0 {
		next = available[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"pool": map[string]any{
			"name":           pool.Name,
			"cidr":           pool.CIDR,
			"server_address": strings.TrimSpace(pool.ServerIP),
		},
		"available": available,
		"next":      next,
	})
}

// activeSessions returns current VPN sessions.
func (s *Server) activeSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	sessions, err := s.Store.ActiveVPNSessions(r.Context(), queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SESSIONS_FAILED", "连接列表读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sessions, "next_cursor": nil})
}

// sessionHistory returns recent VPN sessions.
func (s *Server) sessionHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	sessions, err := s.Store.HistoryVPNSessions(r.Context(), queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "SESSIONS_FAILED", "历史连接读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": sessions, "next_cursor": nil})
}

// trafficSummary returns traffic totals for a time window.
func (s *Server) trafficSummary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	window := r.URL.Query().Get("window")
	if window == "" {
		window = "day"
	}
	summary, err := s.Store.TrafficSummaryStats(r.Context(), window)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "TRAFFIC_FAILED", "流量统计读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": summary})
}

// alerts returns recent alerts.
func (s *Server) alerts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	state := r.URL.Query().Get("state")
	items, err := s.Store.ListAlerts(r.Context(), state, queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "ALERTS_FAILED", "告警列表读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

// alertAction acknowledges or resolves an alert.
func (s *Server) alertAction(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/alerts/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "告警标识无效", nil)
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		alert, err := s.Store.GetAlert(r.Context(), id)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "ALERT_READ_FAILED", "告警详情读取失败", nil)
			return
		}
		if alert == nil {
			writeError(w, r, http.StatusNotFound, "ALERT_NOT_FOUND", "告警记录不存在或已被清理", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"alert": alert})
		return
	}
	session, _ := sessionFromContext(r.Context())
	if len(parts) == 2 && parts[1] == "ack" && r.Method == http.MethodPost {
		if err := s.Store.AcknowledgeAlert(r.Context(), id, session.User.ID); err != nil {
			writeError(w, r, http.StatusInternalServerError, "ALERT_ACK_FAILED", "告警确认失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if len(parts) == 2 && parts[1] == "resolve" && r.Method == http.MethodPost {
		var input struct {
			Note string `json:"note"`
		}
		_ = decodeJSON(w, r, &input)
		if err := s.Store.ResolveAlert(r.Context(), id, session.User.ID, input.Note); err != nil {
			writeError(w, r, http.StatusInternalServerError, "ALERT_RESOLVE_FAILED", "告警解决失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
}

// backups returns recent backup records.
func (s *Server) backups(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	items, err := s.Store.ListBackupRecords(r.Context(), queryLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "BACKUPS_FAILED", "备份列表读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func queryLimit(r *http.Request) int {
	value, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if value <= 0 || value > 100 {
		return 50
	}
	return value
}

func uuidFromPath(path, prefix string) (uuid.UUID, error) {
	value := strings.Trim(strings.TrimPrefix(path, prefix), "/")
	if i := strings.IndexByte(value, '/'); i >= 0 {
		value = value[:i]
	}
	return uuid.Parse(value)
}

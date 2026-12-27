package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

var registrationUsernamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{1,31}$`)

// registrationStatus is a public endpoint the login/register pages use to
// decide whether to offer self-service registration. It never leaks other
// policy values; the register endpoint enforces the same switch server-side.
func (s *Server) registrationStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"enabled": s.Store.SystemSettingsValue().RegistrationEnabled})
}

func (s *Server) captcha(w http.ResponseWriter, r *http.Request) {
	item, err := s.Captcha.Create(time.Now().UTC())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "CAPTCHA_CREATE_FAILED", "验证码生成失败，请重试", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	var input struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		CaptchaID   string `json:"captcha_id"`
		CaptchaText string `json:"captcha_text"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !s.Captcha.Verify(input.CaptchaID, input.CaptchaText, time.Now().UTC()) {
		writeError(w, r, http.StatusBadRequest, "CAPTCHA_INVALID", "验证码错误或已过期，请刷新后重试", nil)
		return
	}
	if !s.Store.SystemSettingsValue().RegistrationEnabled {
		writeError(w, r, http.StatusForbidden, "REGISTRATION_DISABLED", "注册功能未开放，请联系系统管理员", nil)
		return
	}
	username := strings.TrimSpace(input.Username)
	if !registrationUsernamePattern.MatchString(username) {
		writeError(w, r, http.StatusBadRequest, "USERNAME_INVALID", "用户名需以字母开头，长度 2–32 位，仅可包含字母、数字、点、下划线和短横线", nil)
		return
	}
	settings := s.Store.SystemSettingsValue()
	if len([]rune(input.Password)) < settings.PasswordMinLength {
		writeError(w, r, http.StatusBadRequest, "PASSWORD_INVALID", "密码长度至少 "+strconv.Itoa(settings.PasswordMinLength)+" 位", nil)
		return
	}
	hash, err := s.Auth.HashPassword(input.Password)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "PASSWORD_INVALID", err.Error(), nil)
		return
	}
	now := time.Now().UTC()
	validUntil := now.Add(time.Duration(settings.TempAccountDefaultDays) * 24 * time.Hour)
	u := domain.User{
		ID: uuid.New(), Username: username, DisplayName: username, Source: "registration",
		Verified: false, RealName: "", Role: domain.RoleUser, AccountType: "temp",
		State: domain.AccountActive, Temporary: true, ValidUntil: &validUntil,
		MustChangePassword: false, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.Store.CreateUser(r.Context(), u, hash); err != nil {
		writeError(w, r, http.StatusConflict, "USER_CREATE_FAILED", "用户名已存在，请更换后重试", nil)
		return
	}
	s.audit(r, &u.ID, "user.register", "user", &u.ID, "succeeded", map[string]any{"username": u.Username, "source": u.Source, "account_type": u.AccountType})
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) myVerification(w http.ResponseWriter, r *http.Request) {
	session, ok := sessionFromContext(r.Context())
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "请先登录", nil)
		return
	}
	switch r.Method {
	case http.MethodGet:
		req, err := s.Store.LatestVerificationRequest(r.Context(), session.User.ID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "VERIFICATION_READ_FAILED", "认证申请读取失败", nil)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"request": req})
	case http.MethodPost:
		var input struct {
			RealName string `json:"real_name"`
		}
		if !decodeJSON(w, r, &input) {
			return
		}
		realName := strings.TrimSpace(input.RealName)
		if n := utf8.RuneCountInString(realName); n < 1 || n > 64 {
			writeError(w, r, http.StatusBadRequest, "REAL_NAME_INVALID", "真实姓名长度必须为 1–64 位", nil)
			return
		}
		req, err := s.Store.CreateVerificationRequest(r.Context(), session.User.ID, realName)
		if err != nil {
			switch {
			case errors.Is(err, store.ErrVerificationPending):
				writeError(w, r, http.StatusConflict, "VERIFICATION_PENDING", "已有待审批的认证申请", nil)
			case errors.Is(err, store.ErrVerificationNotEligible):
				writeError(w, r, http.StatusForbidden, "VERIFICATION_NOT_ALLOWED", "仅未认证的注册临时用户可发起认证", nil)
			default:
				writeError(w, r, http.StatusInternalServerError, "VERIFICATION_SUBMIT_FAILED", "认证申请提交失败", nil)
			}
			return
		}
		s.audit(r, &session.User.ID, "user.verification_submit", "user", &session.User.ID, "succeeded", map[string]any{"request_id": req.ID})
		writeJSON(w, http.StatusCreated, map[string]any{"request": req})
	default:
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
	}
}

func (s *Server) verificationList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	query := r.URL.Query()
	state := strings.TrimSpace(query.Get("state"))
	if state != "" && state != "pending" && state != "approved" && state != "rejected" {
		writeError(w, r, http.StatusBadRequest, "STATE_INVALID", "申请状态无效", nil)
		return
	}
	username := strings.TrimSpace(query.Get("username"))
	realName := strings.TrimSpace(query.Get("real_name"))
	if utf8.RuneCountInString(username) > 64 || utf8.RuneCountInString(realName) > 64 {
		writeError(w, r, http.StatusBadRequest, "FILTER_INVALID", "过滤条件长度不能超过 64 位", nil)
		return
	}
	items, err := s.Store.ListVerificationRequests(r.Context(), store.VerificationFilter{
		State: state, Username: username, RealName: realName, Limit: queryLimit(r),
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "VERIFICATION_LIST_FAILED", "认证申请列表读取失败", nil)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nil})
}

func (s *Server) verificationAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "请求方法不支持", nil)
		return
	}
	session, _ := sessionFromContext(r.Context())
	path := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v1/user-verifications/"), "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	id, err := uuid.Parse(parts[0])
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "INVALID_ID", "申请标识无效", nil)
		return
	}
	approve := false
	switch parts[1] {
	case "approve":
		approve = true
	case "reject":
	default:
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "接口不存在", nil)
		return
	}
	var input struct {
		ReviewNote string `json:"review_note"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	reviewNote := strings.TrimSpace(input.ReviewNote)
	if !approve && reviewNote == "" {
		writeError(w, r, http.StatusBadRequest, "VERIFICATION_REVIEW_NOTE_REQUIRED", "拒绝认证申请时必须填写审批意见", nil)
		return
	}
	if utf8.RuneCountInString(reviewNote) > store.MaxVerificationReviewNoteLength {
		writeError(w, r, http.StatusBadRequest, "VERIFICATION_REVIEW_NOTE_TOO_LONG", "审批意见不能超过 500 个字符", nil)
		return
	}
	updated, err := s.Store.ReviewVerificationRequest(r.Context(), id, session.User.ID, approve, reviewNote)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrVerificationNotPending):
			writeError(w, r, http.StatusConflict, "VERIFICATION_NOT_PENDING", "该申请已处理，请刷新后重试", nil)
		case errors.Is(err, store.ErrVerificationNotEligible):
			writeError(w, r, http.StatusConflict, "VERIFICATION_NOT_ELIGIBLE", "用户当前状态不满足认证通过条件", nil)
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, r, http.StatusNotFound, "VERIFICATION_NOT_FOUND", "认证申请不存在", nil)
		default:
			writeError(w, r, http.StatusInternalServerError, "VERIFICATION_REVIEW_FAILED", "认证申请审批失败", nil)
		}
		return
	}
	action := "user.verification_reject"
	if approve {
		action = "user.verification_approve"
	}
	s.audit(r, &session.User.ID, action, "user_verification", &id, "succeeded", map[string]any{"user_id": updated.ID, "username": updated.Username, "real_name": updated.RealName, "verified": updated.Verified, "review_note": reviewNote})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": updated, "state": map[bool]string{true: "approved", false: "rejected"}[approve], "review_note": reviewNote})
}

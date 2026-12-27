package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
)

type acceptingCaptcha struct{}

func (acceptingCaptcha) Create(time.Time) (auth.Captcha, error) {
	return auth.Captcha{ID: "test-captcha", Image: "data:image/png;base64,AA=="}, nil
}

func (acceptingCaptcha) Verify(id, answer string, _ time.Time) bool {
	return id == "test-captcha" && answer == "12345"
}

func callHandlerForUser(s *Server, handler http.HandlerFunc, user domain.User, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(withRequestContext(auth.Session{ID: uuid.New(), User: user, Token: "test-token", CSRFToken: "test-csrf"}))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func TestCaptchaEndpointAndAuthValidationWithoutDB(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/captcha", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("captcha status=%d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	var captcha struct {
		ID    string `json:"captcha_id"`
		Image string `json:"image"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &captcha); err != nil {
		t.Fatalf("decode captcha: %v", err)
	}
	if captcha.ID == "" || !strings.HasPrefix(captcha.Image, "data:image/png;base64,") {
		t.Fatalf("invalid captcha payload: %+v", captcha)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("captcha Cache-Control=%q, want no-store", rec.Header().Get("Cache-Control"))
	}

	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		path    string
		body    string
	}{
		{name: "login missing captcha", handler: s.login, path: "/api/v1/auth/login", body: `{"username":"alice","password":"secret"}`},
		{name: "login wrong captcha", handler: s.login, path: "/api/v1/auth/login", body: `{"username":"alice","password":"secret","captcha_id":"missing","captcha_text":"00000"}`},
		{name: "register missing captcha", handler: s.register, path: "/api/v1/auth/register", body: `{"username":"alice","password":"secret"}`},
		{name: "register wrong captcha", handler: s.register, path: "/api/v1/auth/register", body: `{"username":"alice","password":"secret","captcha_id":"missing","captcha_text":"00000"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := callHandler(t, s, tc.handler, http.MethodPost, tc.path, tc.body)
			if res.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, want 400 (body=%s)", res.Code, res.Body.String())
			}
			env := decodeError(t, res)
			if env.Code != "CAPTCHA_INVALID" {
				t.Fatalf("code=%q, want CAPTCHA_INVALID", env.Code)
			}
		})
	}
}

func TestRegistrationUsernameValidationWithoutCaptchaReuse(t *testing.T) {
	s := newTestServer(t)
	// A missing captcha must fail before any data access or username validation.
	rec := callHandler(t, s, s.register, http.MethodPost, "/api/v1/auth/register", `{"username":"1bad","password":"secret"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", rec.Code)
	}
}

// Registration is closed by default: the public status endpoint reports
// disabled and the register endpoint refuses even with a valid captcha.
func TestRegistrationDisabledByDefault(t *testing.T) {
	s := newTestServer(t)
	s.Captcha = acceptingCaptcha{}

	statusRec := callHandler(t, s, s.registrationStatus, http.MethodGet, "/api/v1/auth/registration-status", "")
	if statusRec.Code != http.StatusOK {
		t.Fatalf("status endpoint=%d, want 200 (body=%s)", statusRec.Code, statusRec.Body.String())
	}
	var status struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(statusRec.Body.Bytes(), &status); err != nil || status.Enabled {
		t.Fatalf("registration status=%s err=%v, want enabled=false", statusRec.Body.String(), err)
	}

	rec := callHandler(t, s, s.register, http.MethodPost, "/api/v1/auth/register",
		`{"username":"alice","password":"secret123","captcha_id":"test-captcha","captcha_text":"12345"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("register status=%d, want 403 (body=%s)", rec.Code, rec.Body.String())
	}
	if env := decodeError(t, rec); env.Code != "REGISTRATION_DISABLED" {
		t.Fatalf("register code=%q, want REGISTRATION_DISABLED", env.Code)
	}
}

func TestUpdateMyProfileRejectsVerificationFieldsWithoutDB(t *testing.T) {
	s := newTestServer(t)
	for _, body := range []string{`{"real_name":"张三"}`, `{"verified":true}`, `{"source":"registration"}`} {
		rec := callHandler(t, s, s.updateMyProfile, http.MethodPatch, "/api/v1/me/profile", body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body=%s status=%d, want 400 (response=%s)", body, rec.Code, rec.Body.String())
		}
		errBody := decodeError(t, rec)
		if errBody.Code != "INVALID_JSON" {
			t.Fatalf("body=%s code=%q, want INVALID_JSON", body, errBody.Code)
		}
	}
}

func TestVerificationActionRejectsNonAdminRoleWithoutDB(t *testing.T) {
	s := newTestServer(t)
	handler := s.Handler()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/user-verifications", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous verification list status=%d, want 401", rec.Code)
	}
	// The admin-only route is wrapped by requireRole; direct role behavior is
	// covered by middleware tests. This assertion proves the route is protected
	// rather than registered as a public endpoint.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/user-verifications/"+uuid.NewString()+"/approve", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous verification approve status=%d, want 401", rec.Code)
	}
}

func TestRegistrationLoginAndVerificationLifecycleWithDB(t *testing.T) {
	s, st := userManagementServer(t)
	s.Captcha = acceptingCaptcha{}
	// Registration is closed by default; this lifecycle test needs the
	// admin-facing switch enabled, and must restore the default afterwards.
	if _, err := st.DB.ExecContext(context.Background(), "UPDATE system_settings SET registration_enabled = true WHERE id = true"); err != nil {
		t.Fatalf("enable registration: %v", err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "UPDATE system_settings SET registration_enabled = false WHERE id = true")
		_ = st.PrimeSystemSettings(context.Background())
	})
	if err := st.PrimeSystemSettings(context.Background()); err != nil {
		t.Fatalf("prime settings: %v", err)
	}
	adminID := insertUser(t, st, "审批管理员", domain.RoleAdmin, domain.AccountActive)
	admin := domain.User{ID: adminID, Username: "reviewer", Role: domain.RoleAdmin}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM audit_events WHERE actor_id=$1", adminID)
	})
	username := "reg-" + uuid.NewString()[:8]
	registerRec := callHandler(t, s, s.register, http.MethodPost, "/api/v1/auth/register",
		`{"username":"`+username+`","password":"secret123","captcha_id":"test-captcha","captcha_text":"12345"}`)
	if registerRec.Code != http.StatusCreated {
		t.Fatalf("register status=%d, want 201 (body=%s)", registerRec.Code, registerRec.Body.String())
	}
	var registeredResp struct {
		User domain.User `json:"user"`
	}
	if err := json.Unmarshal(registerRec.Body.Bytes(), &registeredResp); err != nil {
		t.Fatalf("decode register response: %v", err)
	}
	user := registeredResp.User
	userID := user.ID
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM audit_events WHERE actor_id=$1", userID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM auth_sessions WHERE user_id=$1", userID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM user_verification_requests WHERE user_id=$1", userID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id=$1", userID)
	})
	if user.ID == uuid.Nil || user.Source != "registration" || user.Verified || user.RealName != "" || user.Role != domain.RoleUser || user.AccountType != "temp" || !user.Temporary || user.MustChangePassword || user.ValidUntil == nil {
		t.Fatalf("registered user defaults mismatch: %+v", user)
	}

	loginRec := callHandler(t, s, s.login, http.MethodPost, "/api/v1/auth/login",
		`{"username":"`+username+`","password":"secret123","captcha_id":"test-captcha","captcha_text":"12345"}`)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login status=%d, want 200 (body=%s)", loginRec.Code, loginRec.Body.String())
	}
	var loginResp struct {
		User domain.User `json:"user"`
	}
	if err := json.Unmarshal(loginRec.Body.Bytes(), &loginResp); err != nil || loginResp.User.Source != "registration" {
		t.Fatalf("login user=%+v err=%v", loginResp.User, err)
	}

	beforeRenew := registeredResp.User.ValidUntil
	renewRec := callHandlerForUser(s, s.userAction, admin, http.MethodPost, "/api/v1/users/"+userID.String()+"/renew", `{"days":4}`)
	if renewRec.Code != http.StatusOK {
		t.Fatalf("renew status=%d, want 200 (body=%s)", renewRec.Code, renewRec.Body.String())
	}
	var renewResp struct {
		OK   bool        `json:"ok"`
		User domain.User `json:"user"`
	}
	if err := json.Unmarshal(renewRec.Body.Bytes(), &renewResp); err != nil {
		t.Fatalf("decode renew: %v", err)
	}
	if delta := func() time.Duration {
		if renewResp.User.ValidUntil == nil || beforeRenew == nil {
			return -1
		}
		return renewResp.User.ValidUntil.Sub(*beforeRenew)
	}(); !renewResp.OK || delta < 4*24*time.Hour-time.Millisecond || delta > 4*24*time.Hour+time.Millisecond {
		t.Fatalf("renewed valid_until=%v before=%v resp=%+v", renewResp.User.ValidUntil, beforeRenew, renewResp)
	}

	submitRec := callHandlerAsUser(t, s, s.myVerification, userID, http.MethodPost, "/api/v1/me/verification", `{"real_name":"张三"}`)
	if submitRec.Code != http.StatusCreated {
		t.Fatalf("submit verification status=%d, want 201 (body=%s)", submitRec.Code, submitRec.Body.String())
	}
	var submitResp struct {
		Request domain.UserVerificationRequest `json:"request"`
	}
	if err := json.Unmarshal(submitRec.Body.Bytes(), &submitResp); err != nil || submitResp.Request.State != "pending" || submitResp.Request.RealName != "张三" {
		t.Fatalf("submit request=%+v err=%v", submitResp.Request, err)
	}
	filterPath := "/api/v1/user-verifications?state=pending&username=" + url.QueryEscape(strings.ToUpper(username[:6])) + "&real_name=" + url.QueryEscape("张")
	filterRec := callHandler(t, s, s.verificationList, http.MethodGet, filterPath, "")
	if filterRec.Code != http.StatusOK {
		t.Fatalf("filtered verification status=%d body=%s", filterRec.Code, filterRec.Body.String())
	}
	var filterResp struct {
		Items []domain.UserVerificationRequest `json:"items"`
	}
	if err := json.Unmarshal(filterRec.Body.Bytes(), &filterResp); err != nil || len(filterResp.Items) != 1 || filterResp.Items[0].ID != submitResp.Request.ID {
		t.Fatalf("filtered verification response=%+v err=%v", filterResp, err)
	}
	item := filterResp.Items[0]
	if item.DisplayName != username || item.Source != "registration" || item.Role != domain.RoleUser || item.AccountType != "temp" || item.AccountState != domain.AccountActive || item.ValidUntil == nil || item.ReviewNote != "" {
		t.Fatalf("verification list account summary mismatch: %+v", item)
	}
	duplicateRec := callHandlerAsUser(t, s, s.myVerification, userID, http.MethodPost, "/api/v1/me/verification", `{"real_name":"张三"}`)
	if duplicateRec.Code != http.StatusConflict || decodeError(t, duplicateRec).Code != "VERIFICATION_PENDING" {
		t.Fatalf("duplicate submit status=%d body=%s", duplicateRec.Code, duplicateRec.Body.String())
	}

	approvePath := "/api/v1/user-verifications/" + submitResp.Request.ID.String() + "/approve"
	approveRec := callHandlerForUser(s, s.verificationAction, admin, http.MethodPost, approvePath, `{"review_note":" 身份信息核对一致 "}`)
	if approveRec.Code != http.StatusOK {
		t.Fatalf("approve status=%d, want 200 (body=%s)", approveRec.Code, approveRec.Body.String())
	}
	var approveResp struct {
		OK   bool        `json:"ok"`
		User domain.User `json:"user"`
	}
	if err := json.Unmarshal(approveRec.Body.Bytes(), &approveResp); err != nil {
		t.Fatalf("decode approve: %v", err)
	}
	if !approveResp.OK || !approveResp.User.Verified || approveResp.User.RealName != "张三" || approveResp.User.AccountType != "long" || approveResp.User.Temporary || approveResp.User.ValidUntil != nil {
		t.Fatalf("approved user mismatch: %+v", approveResp.User)
	}
	var approveNoteResp struct {
		ReviewNote string `json:"review_note"`
	}
	if err := json.Unmarshal(approveRec.Body.Bytes(), &approveNoteResp); err != nil || approveNoteResp.ReviewNote != "身份信息核对一致" {
		t.Fatalf("approve review note=%q err=%v", approveNoteResp.ReviewNote, err)
	}
	var auditNote string
	if err := st.DB.QueryRowContext(context.Background(), `SELECT diff->>'review_note' FROM audit_events WHERE action='user.verification_approve' AND target_id=$1 ORDER BY created_at DESC LIMIT 1`, submitResp.Request.ID).Scan(&auditNote); err != nil || auditNote != "身份信息核对一致" {
		t.Fatalf("approve audit note=%q err=%v", auditNote, err)
	}
	myRec := callHandlerAsUser(t, s, s.myVerification, userID, http.MethodGet, "/api/v1/me/verification", "")
	if myRec.Code != http.StatusOK {
		t.Fatalf("portal verification status=%d body=%s", myRec.Code, myRec.Body.String())
	}
	var portalResp struct {
		Request domain.UserVerificationRequest `json:"request"`
	}
	if err := json.Unmarshal(myRec.Body.Bytes(), &portalResp); err != nil || portalResp.Request.State != "approved" || portalResp.Request.ReviewNote != "身份信息核对一致" || portalResp.Request.AccountState != domain.AccountActive || portalResp.Request.Role != domain.RoleUser {
		t.Fatalf("portal verification response=%+v err=%v", portalResp.Request, err)
	}
	replayRec := callHandlerForUser(s, s.verificationAction, admin, http.MethodPost, approvePath, `{"review_note":"身份信息核对一致"}`)
	if replayRec.Code != http.StatusConflict || decodeError(t, replayRec).Code != "VERIFICATION_NOT_PENDING" {
		t.Fatalf("replay approve status=%d body=%s", replayRec.Code, replayRec.Body.String())
	}
	reapplyRec := callHandlerAsUser(t, s, s.myVerification, userID, http.MethodPost, "/api/v1/me/verification", `{"real_name":"李四"}`)
	if reapplyRec.Code != http.StatusForbidden || decodeError(t, reapplyRec).Code != "VERIFICATION_NOT_ALLOWED" {
		t.Fatalf("verified user reapply status=%d body=%s", reapplyRec.Code, reapplyRec.Body.String())
	}

	editRec := callHandlerForUser(s, s.userAction, admin, http.MethodPut, "/api/v1/users/"+userID.String(), `{"real_name":"王五","verified":false}`)
	if editRec.Code != http.StatusOK {
		t.Fatalf("admin edit status=%d, want 200 (body=%s)", editRec.Code, editRec.Body.String())
	}
	var editResp struct {
		User domain.User `json:"user"`
	}
	if err := json.Unmarshal(editRec.Body.Bytes(), &editResp); err != nil || editResp.User.RealName != "王五" || editResp.User.Verified {
		t.Fatalf("admin edited user=%+v err=%v", editResp.User, err)
	}
}

package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

func TestNotificationsStreamStopsAfterSessionRevocation(t *testing.T) {
	dsn := os.Getenv("TUNNELDECK_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TUNNELDECK_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	defer st.Close()
	if err := st.Migrate(ctx, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	if err := st.PrimeSystemSettings(ctx); err != nil {
		t.Fatal(err)
	}
	user := domain.User{
		ID: uuid.New(), Username: "stream-" + uuid.NewString()[:8], DisplayName: "stream",
		Role: domain.RoleAdmin, AccountType: "long", State: domain.AccountActive,
	}
	if err := st.CreateUser(ctx, user, "unused-hash"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM auth_sessions WHERE user_id=$1", user.ID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id=$1", user.ID)
	})
	now := time.Now().UTC()
	sessionID, token := uuid.New(), "stream-token-"+uuid.NewString()
	if err := st.CreateSession(ctx, sessionID, user.ID, token, config.DeriveCSRFToken("csrf", token), now, now.Add(time.Hour), now.Add(2*time.Hour), "127.0.0.1", "test"); err != nil {
		t.Fatal(err)
	}
	oldUpdate, oldKeepAlive := notificationUpdateInterval, notificationKeepAliveInterval
	notificationUpdateInterval, notificationKeepAliveInterval = 20*time.Millisecond, 20*time.Millisecond
	defer func() {
		notificationUpdateInterval, notificationKeepAliveInterval = oldUpdate, oldKeepAlive
	}()

	server := &Server{Store: st, Auth: &auth.Service{Store: st, Config: config.Config{CSRFSecret: "csrf"}}}
	reqCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/notifications/stream", nil)
	req = req.WithContext(context.WithValue(context.WithValue(reqCtx, sessionKey, auth.Session{ID: sessionID, User: user, Token: token}), requestIDKey, "req-stream-session"))
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		server.notificationsStream(rec, req)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("stream exited before revocation")
	case <-time.After(60 * time.Millisecond):
	}
	if err := st.RevokeSession(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("revoked session did not close the SSE stream")
	}
}

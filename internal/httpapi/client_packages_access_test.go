package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
)

func requestWithSession(r *http.Request, user domain.User) *http.Request {
	session := auth.Session{ID: uuid.New(), User: user, Token: "test"}
	ctx := context.WithValue(r.Context(), sessionKey, session)
	ctx = context.WithValue(ctx, requestIDKey, "req-package-test")
	return r.WithContext(ctx)
}

func TestPortalClientPackagesOnlyExposePublishedDownloads(t *testing.T) {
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
	admin := domain.User{ID: uuid.New(), Username: "pkg-admin-" + uuid.NewString()[:8], Role: domain.RoleAdmin, AccountType: "long", State: domain.AccountActive}
	user := domain.User{ID: uuid.New(), Username: "pkg-user-" + uuid.NewString()[:8], Role: domain.RoleUser, AccountType: "long", State: domain.AccountActive}
	for _, account := range []domain.User{admin, user} {
		if err := st.CreateUser(ctx, account, "x"); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	publishedID, draftID := uuid.New(), uuid.New()
	for _, item := range []struct {
		id   uuid.UUID
		name string
	}{{publishedID, "published.bin"}, {draftID, "draft.bin"}} {
		if err := os.WriteFile(filepath.Join(root, item.name), []byte(item.name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	published := store.ClientPackage{ID: publishedID, Platform: "Windows", Name: "稳定版", Version: "1.0", Kind: "package", StorageRef: "client-packages/published.bin", CreatedBy: &admin.ID}
	draft := store.ClientPackage{ID: draftID, Platform: "Windows", Name: "草稿", Version: "2.0", Kind: "package", StorageRef: "client-packages/draft.bin", CreatedBy: &admin.ID}
	for _, pkg := range []store.ClientPackage{published, draft} {
		if err := st.CreateClientPackage(ctx, pkg); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PublishClientPackage(ctx, publishedID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_package_events WHERE package_id IN ($1,$2)", publishedID, draftID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_packages WHERE id IN ($1,$2)", publishedID, draftID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id IN ($1,$2)", admin.ID, user.ID)
	})
	server := NewServer(config.Config{ClientPackagePath: root}, st, agentclient.Client{})

	// Even when a portal user asks for drafts, the handler forces published.
	listReq := requestWithSession(httptest.NewRequest(http.MethodGet, "/api/v1/client-packages?state=draft", nil), user)
	listRec := httptest.NewRecorder()
	server.clientPackages(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("portal list status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed struct {
		Items []store.ClientPackage `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	// Other tests may seed concurrent published packages into the shared DB,
	// so scope the assertion to this test's own rows.
	var ownPublished int
	for _, item := range listed.Items {
		if item.ID == publishedID {
			ownPublished++
		}
		if item.ID == draftID {
			t.Fatalf("portal package list exposes draft %+v", item)
		}
	}
	if ownPublished != 1 {
		t.Fatalf("portal package list: published rows = %d, want 1", ownPublished)
	}

	draftReq := requestWithSession(httptest.NewRequest(http.MethodGet, "/api/v1/client-packages/"+draftID.String()+"/download", nil), user)
	draftRec := httptest.NewRecorder()
	server.clientPackageDownload(draftRec, draftReq)
	if draftRec.Code != http.StatusNotFound {
		t.Fatalf("portal draft download status = %d, want 404", draftRec.Code)
	}

	publishedReq := requestWithSession(httptest.NewRequest(http.MethodGet, "/api/v1/client-packages/"+publishedID.String()+"/download", nil), user)
	publishedRec := httptest.NewRecorder()
	server.clientPackageDownload(publishedRec, publishedReq)
	if publishedRec.Code != http.StatusOK || publishedRec.Body.String() != "published.bin" {
		t.Fatalf("portal published download = %d %q", publishedRec.Code, publishedRec.Body.String())
	}

	adminReq := requestWithSession(httptest.NewRequest(http.MethodGet, "/api/v1/client-packages?state=draft", nil), admin)
	adminRec := httptest.NewRecorder()
	server.clientPackages(adminRec, adminReq)
	var adminListed struct {
		Items []store.ClientPackage `json:"items"`
	}
	if err := json.Unmarshal(adminRec.Body.Bytes(), &adminListed); err != nil {
		t.Fatal(err)
	}
	var ownDraft int
	for _, item := range adminListed.Items {
		if item.ID == draftID {
			ownDraft++
		}
	}
	if ownDraft != 1 {
		t.Fatalf("admin draft list: draft rows = %d, want 1", ownDraft)
	}
}

// TestAnonymousClientPackagesPublicAccess verifies the public client-package
// endpoints: anonymous visitors may list only published packages (even with a
// crafted state=draft) and download published installers while drafts stay
// hidden, downloads are audited with a NULL user, and protected routes still
// require a session.
func TestAnonymousClientPackagesPublicAccess(t *testing.T) {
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
	root := t.TempDir()
	publishedID, draftID := uuid.New(), uuid.New()
	for _, item := range []struct {
		id   uuid.UUID
		name string
	}{{publishedID, "pub-anon.bin"}, {draftID, "draft-anon.bin"}} {
		if err := os.WriteFile(filepath.Join(root, item.name), []byte(item.name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	published := store.ClientPackage{ID: publishedID, Platform: "Windows", Name: "匿名稳定版", Version: "1.0", Kind: "package", StorageRef: "client-packages/pub-anon.bin"}
	draft := store.ClientPackage{ID: draftID, Platform: "Windows", Name: "匿名草稿", Version: "2.0", Kind: "package", StorageRef: "client-packages/draft-anon.bin"}
	for _, pkg := range []store.ClientPackage{published, draft} {
		if err := st.CreateClientPackage(ctx, pkg); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PublishClientPackage(ctx, publishedID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_package_events WHERE package_id IN ($1,$2)", publishedID, draftID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_packages WHERE id IN ($1,$2)", publishedID, draftID)
	})
	server := NewServer(config.Config{ClientPackagePath: root}, st, agentclient.Client{})

	// Anonymous list: even a crafted state=draft must only expose published.
	listRec := httptest.NewRecorder()
	server.clientPackages(listRec, httptest.NewRequest(http.MethodGet, "/api/v1/client-packages?state=draft", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("anonymous list status = %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed struct {
		Items []store.ClientPackage `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	var ownPublished int
	for _, item := range listed.Items {
		if item.ID == publishedID {
			ownPublished++
		}
		if item.ID == draftID {
			t.Fatalf("anonymous list exposes draft %+v", item)
		}
	}
	if ownPublished != 1 {
		t.Fatalf("anonymous list: published rows = %d, want 1", ownPublished)
	}

	// Anonymous downloads: published succeeds, draft stays hidden.
	draftRec := httptest.NewRecorder()
	server.clientPackageDownload(draftRec, httptest.NewRequest(http.MethodGet, "/api/v1/client-packages/"+draftID.String()+"/download", nil))
	if draftRec.Code != http.StatusNotFound {
		t.Fatalf("anonymous draft download status = %d, want 404", draftRec.Code)
	}
	pubRec := httptest.NewRecorder()
	server.clientPackageDownload(pubRec, httptest.NewRequest(http.MethodGet, "/api/v1/client-packages/"+publishedID.String()+"/download", nil))
	if pubRec.Code != http.StatusOK || pubRec.Body.String() != "pub-anon.bin" {
		t.Fatalf("anonymous published download = %d %q", pubRec.Code, pubRec.Body.String())
	}

	// Anonymous downloads are audited with a NULL user.
	var nullUserEvents int
	if err := st.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_package_events WHERE package_id = $1 AND user_id IS NULL", publishedID).Scan(&nullUserEvents); err != nil {
		t.Fatal(err)
	}
	if nullUserEvents < 1 {
		t.Fatalf("anonymous download events with NULL user = %d, want >= 1", nullUserEvents)
	}

	// Routing level: public routes answer without a cookie, protected ones do not.
	handler := server.Handler()
	routeRec := httptest.NewRecorder()
	handler.ServeHTTP(routeRec, httptest.NewRequest(http.MethodGet, "/api/v1/client-packages", nil))
	if routeRec.Code != http.StatusOK {
		t.Fatalf("public routed list status = %d, want 200: %s", routeRec.Code, routeRec.Body.String())
	}
	meRec := httptest.NewRecorder()
	handler.ServeHTTP(meRec, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	if meRec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous /me status = %d, want 401", meRec.Code)
	}
}

// TestClientPackageDownloadFilename verifies the human-readable download name
// derived from package metadata and the Content-Disposition header set on the
// download response (browsers otherwise name navigation downloads after the UUID).
func TestClientPackageDownloadFilename(t *testing.T) {
	pkg := store.ClientPackage{Name: "OpenVPN Connect", Version: "2026-12-17"}
	if got := clientPackageDownloadFilename(pkg, "abc.msI"); got != "OpenVPN Connect-2026-12-17.msI" {
		t.Fatalf("filename = %q", got)
	}
	if got := clientPackageDownloadFilename(pkg, "abc"); got != "OpenVPN Connect-2026-12-17" {
		t.Fatalf("filename without extension = %q", got)
	}

	header := contentDispositionAttachment("OpenVPN Connect-2026-12-17.msi")
	if !strings.Contains(header, `filename="OpenVPN Connect-2026-12-17.msi"`) {
		t.Fatalf("header missing legacy filename: %s", header)
	}
	if !strings.Contains(header, "filename*=UTF-8''") {
		t.Fatalf("header missing RFC 5987 filename*: %s", header)
	}

	utf8 := contentDispositionAttachment("客户端安装包.msi")
	if !strings.Contains(utf8, "filename*=UTF-8''") {
		t.Fatalf("utf8 header missing filename*: %s", utf8)
	}
	if strings.Contains(utf8, `filename="客户端`) {
		t.Fatalf("legacy filename must be ascii-sanitized: %s", utf8)
	}
}

// TestClientPackageUpdateHandler verifies the operator metadata edit endpoint:
// valid updates persist name/version/description, link packages keep their
// external URL editable, and invalid input is rejected with 400.
func TestClientPackageUpdateHandler(t *testing.T) {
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
	admin := domain.User{ID: uuid.New(), Username: "upd-admin-" + uuid.NewString()[:8], Role: domain.RoleAdmin, AccountType: "long", State: domain.AccountActive}
	if err := st.CreateUser(ctx, admin, "x"); err != nil {
		t.Fatal(err)
	}
	pkgID := uuid.New()
	pkg := store.ClientPackage{ID: pkgID, Platform: "Windows", Name: "OpenVPN Connect", Version: "3.9.1.5153", Kind: "package", StorageRef: "client-packages/" + pkgID.String() + ".msi", SHA256: "abc123", Description: "seeded", CreatedBy: &admin.ID}
	if err := st.CreateClientPackage(ctx, pkg); err != nil {
		t.Fatal(err)
	}
	linkID := uuid.New()
	link := store.ClientPackage{ID: linkID, Platform: "Android", Name: "OpenVPN Connect", Version: "Google Play", Kind: "link", ExternalURL: "https://play.google.com/store/apps/details?id=net.openvpn.openvpn", CreatedBy: &admin.ID}
	if err := st.CreateClientPackage(ctx, link); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_package_events WHERE package_id IN ($1,$2)", pkgID, linkID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM client_packages WHERE id IN ($1,$2)", pkgID, linkID)
		_, _ = st.DB.ExecContext(context.Background(), "DELETE FROM users WHERE id = $1", admin.ID)
	})
	server := NewServer(config.Config{ClientPackagePath: t.TempDir()}, st, agentclient.Client{})

	updateReq := func(target uuid.UUID, body string) *http.Response {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/client-packages/"+target.String()+"/update", strings.NewReader(body))
		r = requestWithSession(r, admin)
		rec := httptest.NewRecorder()
		server.clientPackageUpdate(rec, r)
		return rec.Result()
	}

	resp := updateReq(pkgID, `{"name":"OpenVPN Connect","version":"3.9.2.6318","description":"updated"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update status = %d", resp.StatusCode)
	}
	var payload struct {
		Package store.ClientPackage `json:"package"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload.Package.Version != "3.9.2.6318" || payload.Package.Description != "updated" {
		t.Fatalf("payload mismatch: %+v", payload.Package)
	}
	got, err := st.FindClientPackage(ctx, pkgID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "3.9.2.6318" || got.Description != "updated" || got.SHA256 != "abc123" {
		t.Fatalf("db mismatch: %+v", got)
	}

	resp = updateReq(pkgID, `{"name":"OpenVPN Connect","version":""}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty version status = %d", resp.StatusCode)
	}
	resp = updateReq(pkgID, `{"name":"OpenVPN Connect","version":"vvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvvv"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("long version status = %d", resp.StatusCode)
	}
	resp = updateReq(linkID, `{"name":"OpenVPN Connect","version":"Google Play","external_url":"http://insecure.example"}`)
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("insecure link status = %d", resp.StatusCode)
	}
	resp = updateReq(linkID, `{"name":"OpenVPN Connect","version":"Google Play","external_url":"https://play.google.com/store/apps/details?id=net.openvpn.openvpn"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("link update status = %d", resp.StatusCode)
	}
	resp = updateReq(uuid.New(), `{"name":"x","version":"1"}`)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing package status = %d", resp.StatusCode)
	}
}

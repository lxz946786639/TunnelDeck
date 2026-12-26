package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// TestServerStatusRejectsNonGET guards the method check on the service status
// endpoint before any agent call.
func TestServerStatusRejectsNonGET(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverStatus, http.MethodPost, "/api/v1/server/status", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestServerStatusAgentFailureReportsOffline verifies the endpoint degrades to
// SERVER_STATUS_FAILED when the agent RPC cannot be reached; a reachable agent
// returning online=false is the agent's job (covered by agent tests).
func TestServerStatusAgentFailureReportsOffline(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverStatus, http.MethodGet, "/api/v1/server/status", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "SERVER_STATUS_FAILED" {
		t.Fatalf("expected SERVER_STATUS_FAILED, got %s", decodeError(t, rec).Code)
	}
}

// TestNormalizeServiceStatus covers payload flattening: unknown payloads
// degrade to online=false, numbers arrive as float64 through JSON.
func TestNormalizeServiceStatus(t *testing.T) {
	status := normalizeServiceStatus(nil)
	if status["online"] != false {
		t.Fatalf("expected online=false for nil payload")
	}
	status = normalizeServiceStatus(map[string]any{
		"online":          true,
		"version":         "OpenVPN 2.6.14",
		"sessions":        float64(3),
		"pid":             float64(255453),
		"uptime":          "22小时43分钟",
		"device":          "tun1",
		"virtual_address": "10.8.0.0/255.255.255.0",
	})
	if status["online"] != true {
		t.Fatalf("expected online=true")
	}
	if status["pid"] != 255453 {
		t.Fatalf("expected pid 255453, got %#v", status["pid"])
	}
	if status["sessions"] != 3 {
		t.Fatalf("expected sessions 3, got %#v", status["sessions"])
	}
	if status["uptime"] != "22小时43分钟" || status["device"] != "tun1" {
		t.Fatalf("unexpected status: %#v", status)
	}
}

// TestServerConfigDetailReturnsNumberedLines verifies the detail endpoint
// reads the mounted server.conf verbatim and returns line-split content.
func TestServerConfigDetailReturnsNumberedLines(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "server.conf")
	content := "# comment\r\nport 1194\r\nproto tcp\r\n"
	if err := os.WriteFile(confPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write conf: %v", err)
	}
	s := newTestServer(t)
	s.Config.ServerConfPath = confPath
	rec := callHandler(t, s, s.serverConfigDetail, http.MethodGet, "/api/v1/server/config/detail", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Lines []string `json:"lines"`
		Total int      `json:"total"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Total != 3 || len(body.Lines) != 3 {
		t.Fatalf("expected 3 lines, got total=%d lines=%d", body.Total, len(body.Lines))
	}
	if body.Lines[1] != "port 1194" {
		t.Fatalf("unexpected line: %q", body.Lines[1])
	}
}

// TestServerConfigDetailRejectsNonGET guards the method check.
func TestServerConfigDetailRejectsNonGET(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverConfigDetail, http.MethodPost, "/api/v1/server/config/detail", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestServerConfigDetailMissingPath guards the unconfigured-server case.
func TestServerConfigDetailMissingPath(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverConfigDetail, http.MethodGet, "/api/v1/server/config/detail", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

// TestServerRoutesRejectWrongMethods guards the per-endpoint method checks.
func TestServerRoutesRejectWrongMethods(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverRoutes, http.MethodPost, "/api/v1/server/routes", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("list POST: expected 405, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.serverRouteCreate, http.MethodGet, "/api/v1/server/routes", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("create GET: expected 405, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.serverRouteImport, http.MethodGet, "/api/v1/server/routes/import", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("import GET: expected 405, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.serverRouteDelete, http.MethodPost, "/api/v1/server/routes/whatever", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("delete POST: expected 405, got %d", rec.Code)
	}
}

// TestServerRouteCreateRejectsInvalidInput covers decode failures before the
// store is touched.
func TestServerRouteCreateRejectsInvalidInput(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverRouteCreate, http.MethodPost, "/api/v1/server/routes", `{"cidr":`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_JSON" {
		t.Fatalf("expected INVALID_JSON, got %s", code)
	}
}

// TestServerRouteDeleteRejectsInvalidID covers id parsing before the store is
// touched.
func TestServerRouteDeleteRejectsInvalidID(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverRouteDelete, http.MethodDelete, "/api/v1/server/routes/not-a-uuid", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_ID" {
		t.Fatalf("expected INVALID_ID, got %s", code)
	}
}

// TestServerConfigRevisionDeleteValidation covers method/id validation before
// the store is touched. Deeper states (404 / not-deletable / in-progress) need
// a live database and are covered by the store-level test.
func TestServerConfigRevisionDeleteValidation(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.serverConfigRevisionDelete, http.MethodPost, "/api/v1/server/config/revisions/whatever", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("delete POST: expected 405, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.serverConfigRevisionDelete, http.MethodDelete, "/api/v1/server/config/revisions/not-a-uuid", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "INVALID_ID" {
		t.Fatalf("expected INVALID_ID, got %s", code)
	}
}

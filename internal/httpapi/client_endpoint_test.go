package httpapi

import (
	"net/http"
	"testing"
)

// TestClientEndpointRejectsInvalidPayload covers handler-level validation that
// runs before any database access (newTestServer uses an unparsable DSN).
func TestClientEndpointRejectsInvalidPayload(t *testing.T) {
	s := newTestServer(t)
	cases := []struct {
		name, body, code string
	}{
		{"bad json", `{"remote_host":`, "INVALID_JSON"},
		{"unknown field", `{"remote_host":"1.2.3.4","remote_port":1194,"x":1}`, "INVALID_JSON"},
		{"empty host", `{"remote_host":"","remote_port":1194}`, "INVALID_CLIENT_ENDPOINT"},
		{"host with space", `{"remote_host":"1.2.3.4 5","remote_port":1194}`, "INVALID_CLIENT_ENDPOINT"},
		{"host injection", `{"remote_host":"1.2.3.4;rm","remote_port":1194}`, "INVALID_CLIENT_ENDPOINT"},
		{"port zero", `{"remote_host":"1.2.3.4","remote_port":0}`, "INVALID_CLIENT_ENDPOINT"},
		{"port too high", `{"remote_host":"1.2.3.4","remote_port":70000}`, "INVALID_CLIENT_ENDPOINT"},
		{"port negative", `{"remote_host":"1.2.3.4","remote_port":-1}`, "INVALID_CLIENT_ENDPOINT"},
	}
	for _, tc := range cases {
		rec := callHandler(t, s, s.clientEndpointUpdate, http.MethodPut, "/api/v1/client-endpoint", tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
		if got := decodeError(t, rec).Code; got != tc.code {
			t.Fatalf("%s: expected %s, got %s", tc.name, tc.code, got)
		}
	}
}

// TestClientEndpointMethodGuard ensures non-PUT/GET methods are rejected.
func TestClientEndpointMethodGuard(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.clientEndpointUpdate, http.MethodGet, "/api/v1/client-endpoint", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
	rec = callHandler(t, s, s.clientEndpointGet, http.MethodPut, "/api/v1/client-endpoint", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}

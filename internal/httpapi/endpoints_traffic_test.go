package httpapi

import (
	"net/http"
	"testing"
)

func TestTrafficRanksRejectsInvalidGroup(t *testing.T) {
	s := newTestServer(t)
	rec := callHandler(t, s, s.trafficRanks, http.MethodGet, "/api/v1/traffic/ranks?group_by=connection", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid group, got %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeError(t, rec).Code; code != "TRAFFIC_GROUP_INVALID" {
		t.Fatalf("expected TRAFFIC_GROUP_INVALID, got %s", code)
	}
}

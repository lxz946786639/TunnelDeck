package httpapi

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func TestRenewUserRejectsInvalidDaysWithoutDB(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New().String()
	for _, body := range []string{`{"days":0}`, `{"days":-1}`, `{"days":3651}`} {
		rec := callHandler(t, s, s.userAction, http.MethodPost, "/api/v1/users/"+id+"/renew", body)
		if rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != "USER_RENEW_DAYS_INVALID" {
			t.Fatalf("body=%s status=%d response=%s", body, rec.Code, rec.Body.String())
		}
	}
}

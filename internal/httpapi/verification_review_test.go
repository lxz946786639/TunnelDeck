package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestVerificationReviewNoteValidationWithoutDB(t *testing.T) {
	s := newTestServer(t)
	id := uuid.NewString()
	cases := []struct {
		name   string
		action string
		body   string
		code   string
	}{
		{name: "reject missing note", action: "reject", body: `{}`, code: "VERIFICATION_REVIEW_NOTE_REQUIRED"},
		{name: "reject whitespace note", action: "reject", body: `{"review_note":"   "}`, code: "VERIFICATION_REVIEW_NOTE_REQUIRED"},
		{name: "reject too long", action: "reject", body: `{"review_note":"` + strings.Repeat("审", 501) + `"}`, code: "VERIFICATION_REVIEW_NOTE_TOO_LONG"},
		{name: "approve too long", action: "approve", body: `{"review_note":"` + strings.Repeat("a", 501) + `"}`, code: "VERIFICATION_REVIEW_NOTE_TOO_LONG"},
		{name: "unknown field", action: "approve", body: `{"review_note":"ok","extra":true}`, code: "INVALID_JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := callHandler(t, s, s.verificationAction, http.MethodPost, "/api/v1/user-verifications/"+id+"/"+tc.action, tc.body)
			if rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != tc.code {
				t.Fatalf("status=%d body=%s, want 400 %s", rec.Code, rec.Body.String(), tc.code)
			}
		})
	}
	// Approval note is optional: {} passes validation and reaches the store layer.
	rec := callHandler(t, s, s.verificationAction, http.MethodPost, "/api/v1/user-verifications/"+id+"/approve", `{}`)
	if rec.Code != http.StatusInternalServerError || decodeError(t, rec).Code != "VERIFICATION_REVIEW_FAILED" {
		t.Fatalf("optional approve status=%d body=%s, want store failure", rec.Code, rec.Body.String())
	}
}

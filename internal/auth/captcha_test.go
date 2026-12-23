package auth

import (
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
	"time"
)

func TestCaptchaLifecycle(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	store := NewCaptchaStore()
	item, err := store.Create(now)
	if err != nil {
		t.Fatalf("create captcha: %v", err)
	}
	if item.ID == "" || !strings.HasPrefix(item.Image, "data:image/png;base64,") {
		t.Fatalf("unexpected captcha response: id=%q image-prefix=%q", item.ID, item.Image[:min(len(item.Image), 32)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(item.Image, "data:image/png;base64,"))
	if err != nil {
		t.Fatalf("decode captcha png: %v", err)
	}
	decoded, err := png.Decode(strings.NewReader(string(raw)))
	if err != nil || decoded.Bounds().Dx() != 148 || decoded.Bounds().Dy() != 48 {
		t.Fatalf("invalid captcha png: err=%v bounds=%v", err, decoded.Bounds())
	}
	store.mu.Lock()
	answer := store.entries[item.ID].answer
	store.mu.Unlock()
	if store.Verify(item.ID, answer, now) != true {
		t.Fatal("expected correct captcha answer to verify")
	}
	if store.Verify(item.ID, answer, now) {
		t.Fatal("captcha must be single-use")
	}

	item, _ = store.Create(now)
	store.mu.Lock()
	answer = store.entries[item.ID].answer
	store.mu.Unlock()
	if store.Verify(item.ID, "wrong", now) {
		t.Fatal("wrong captcha answer must be rejected")
	}
	if store.Verify(item.ID, answer, now) {
		t.Fatal("wrong attempt must consume the captcha so the answer cannot be retried")
	}

	item, _ = store.Create(now)
	store.mu.Lock()
	answer = store.entries[item.ID].answer
	store.mu.Unlock()
	if store.Verify(item.ID, answer, now.Add(captchaTTL+time.Second)) {
		t.Fatal("expired captcha must be rejected")
	}
}

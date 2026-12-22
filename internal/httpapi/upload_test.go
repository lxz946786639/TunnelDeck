package httpapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func multipartRequest(t *testing.T, fileSize int) (*http.Request, *httptest.ResponseRecorder) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("sha256", "abc"); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("archive", "../../unsafe-name.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte("x"), fileSize)); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("platform", "Linux"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req, httptest.NewRecorder()
}

func TestReceiveMultipartArchiveStreamsToStagingAndReadsTrailingFields(t *testing.T) {
	root := t.TempDir()
	req, rec := multipartRequest(t, 4096)
	archive, fields, err := receiveMultipartArchive(rec, req, root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(archive.StagingPath)
	if archive.Size != 4096 || archive.Filename != "unsafe-name.bin" {
		t.Fatalf("unexpected archive metadata: %+v", archive)
	}
	if fields["platform"] != "Linux" || fields["sha256"] != "abc" {
		t.Fatalf("trailing fields were not parsed: %#v", fields)
	}
	info, err := os.Stat(archive.StagingPath)
	if err != nil || info.Size() != 4096 || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatalf("staging file = %+v, %v", info, err)
	}
	sum := sha256.Sum256(bytes.Repeat([]byte("x"), 4096))
	if archive.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("digest mismatch: %s", archive.SHA256)
	}
}

func TestReceiveMultipartArchiveRejectsOversizeBeforePersisting(t *testing.T) {
	root := t.TempDir()
	req, rec := multipartRequest(t, 32)
	_, _, err := receiveMultipartArchive(rec, req, root, 8)
	if !errors.Is(err, errArchiveTooLarge) {
		t.Fatalf("expected errArchiveTooLarge, got %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("oversize upload left staging files: %v", entries)
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	readDeadline  time.Time
	writeDeadline time.Time
}

func (d *deadlineRecorder) SetReadDeadline(value time.Time) error {
	d.readDeadline = value
	return nil
}

func (d *deadlineRecorder) SetWriteDeadline(value time.Time) error {
	d.writeDeadline = value
	return nil
}

func TestRouteTimeoutsClearSSEAndExtendUploads(t *testing.T) {
	start := time.Now()
	cases := []struct {
		method, path string
		wantReadZero bool
		minWrite     time.Duration
	}{
		{http.MethodGet, "/api/v1/notifications/stream", true, 0},
		{http.MethodPost, "/api/v1/backups/restore-upload", false, 90 * time.Minute},
		{http.MethodGet, "/api/v1/backups/b-1/download", false, 90 * time.Minute},
		{http.MethodGet, "/api/v1/client-packages/p-1/download", false, 90 * time.Minute},
		{http.MethodGet, "/api/v1/me", false, 20 * time.Second},
	}
	for _, tc := range cases {
		rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		handler := withRouteTimeouts(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "ok")
		}))
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if tc.wantReadZero {
			if !rec.readDeadline.IsZero() || !rec.writeDeadline.IsZero() {
				t.Fatalf("%s deadlines were not cleared: %v %v", tc.path, rec.readDeadline, rec.writeDeadline)
			}
			continue
		}
		if rec.readDeadline.Before(start.Add(time.Second)) {
			t.Fatalf("%s read deadline was not set", tc.path)
		}
		if rec.writeDeadline.Sub(start) < tc.minWrite {
			t.Fatalf("%s write budget = %v, want >= %v", tc.path, rec.writeDeadline.Sub(start), tc.minWrite)
		}
	}
}

func TestUploadedTargetStaysBelowRoot(t *testing.T) {
	root := t.TempDir()
	target, err := uploadedTarget(root, "package.zip")
	if err != nil || filepath.Dir(target) != root {
		t.Fatalf("target = %q, %v", target, err)
	}
	if _, err := uploadedTarget(root, "../escape"); err == nil {
		t.Fatal("traversal target must be rejected")
	}
}

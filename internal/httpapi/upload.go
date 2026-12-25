package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"tunneldeck-openvpn/internal/pathsafe"
)

const (
	multipartOverheadBytes = 1 << 20
	multipartFieldLimit    = 64 << 10
)

var (
	errUploadInvalid      = errors.New("invalid multipart upload")
	errArchiveRequired    = errors.New("archive part is required")
	errArchiveTooLarge    = errors.New("archive exceeds configured limit")
	errArchiveEmpty       = errors.New("archive is empty")
	errUploadFieldTooLong = errors.New("multipart field is too long")
)

type uploadedArchive struct {
	StagingPath string
	Filename    string
	SHA256      string
	Size        int64
}

// receiveMultipartArchive limits the request before multipart parsing and
// streams the archive directly to a private staging file. It never asks the
// standard library to spool a multi-gigabyte upload into a temporary directory.
func receiveMultipartArchive(w http.ResponseWriter, r *http.Request, stagingDir string, maxBytes int64) (uploadedArchive, map[string]string, error) {
	fields := map[string]string{}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes+multipartOverheadBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		return uploadedArchive{}, nil, fmt.Errorf("%w: %v", errUploadInvalid, err)
	}
	var archive uploadedArchive
	var staged string
	cleanup := func() {
		if staged != "" {
			_ = os.Remove(staged)
		}
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanup()
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return uploadedArchive{}, nil, errArchiveTooLarge
			}
			return uploadedArchive{}, nil, fmt.Errorf("%w", errUploadInvalid)
		}
		if part.FormName() == "archive" && part.FileName() != "" {
			if staged != "" {
				_ = part.Close()
				cleanup()
				return uploadedArchive{}, nil, fmt.Errorf("%w: multiple archive parts", errUploadInvalid)
			}
			file, err := os.CreateTemp(stagingDir, ".upload-*")
			if err != nil {
				_ = part.Close()
				return uploadedArchive{}, nil, err
			}
			if err := file.Chmod(0600); err != nil {
				_ = file.Close()
				_ = os.Remove(file.Name())
				_ = part.Close()
				return uploadedArchive{}, nil, err
			}
			staged = file.Name()
			digest := sha256.New()
			size, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(part, maxBytes+1))
			closeErr := file.Close()
			if copyErr != nil || closeErr != nil {
				_ = part.Close()
				cleanup()
				var maxErr *http.MaxBytesError
				if errors.As(copyErr, &maxErr) {
					return uploadedArchive{}, nil, errArchiveTooLarge
				}
				return uploadedArchive{}, nil, fmt.Errorf("%w", errUploadInvalid)
			}
			if size > maxBytes {
				cleanup()
				return uploadedArchive{}, nil, errArchiveTooLarge
			}
			if closePartErr := part.Close(); closePartErr != nil {
				cleanup()
				var maxErr *http.MaxBytesError
				if errors.As(closePartErr, &maxErr) {
					return uploadedArchive{}, nil, errArchiveTooLarge
				}
				return uploadedArchive{}, nil, fmt.Errorf("%w", errUploadInvalid)
			}
			if size == 0 {
				cleanup()
				return uploadedArchive{}, nil, errArchiveEmpty
			}
			archive = uploadedArchive{
				StagingPath: staged,
				Filename:    filepath.Base(part.FileName()),
				SHA256:      hex.EncodeToString(digest.Sum(nil)),
				Size:        size,
			}
			continue
		}
		name := part.FormName()
		if name == "" {
			_ = part.Close()
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(part, multipartFieldLimit+1))
		if readErr != nil {
			cleanup()
			return uploadedArchive{}, nil, fmt.Errorf("%w: field read failed", errUploadInvalid)
		}
		if len(body) > multipartFieldLimit {
			cleanup()
			return uploadedArchive{}, nil, errUploadFieldTooLong
		}
		if err := part.Close(); err != nil {
			cleanup()
			return uploadedArchive{}, nil, fmt.Errorf("%w: field close failed", errUploadInvalid)
		}
		fields[name] = string(body)
	}
	if archive.StagingPath == "" {
		return uploadedArchive{}, nil, errArchiveRequired
	}
	return archive, fields, nil
}

func writeMultipartError(w http.ResponseWriter, r *http.Request, err error, requiredCode, tooLargeCode, writeCode, invalidMessage string) {
	switch {
	case errors.Is(err, errArchiveTooLarge), errors.Is(err, errArchiveEmpty):
		writeError(w, r, http.StatusRequestEntityTooLarge, tooLargeCode, "上传文件大小无效", nil)
	case errors.Is(err, errArchiveRequired):
		writeError(w, r, http.StatusBadRequest, requiredCode, "请选择要上传的文件", nil)
	case errors.Is(err, errUploadInvalid), errors.Is(err, errUploadFieldTooLong):
		writeError(w, r, http.StatusBadRequest, "UPLOAD_INVALID", invalidMessage, nil)
	default:
		writeError(w, r, http.StatusInternalServerError, writeCode, "上传文件写入失败", nil)
	}
}

func (s *Server) backupArchiveRoot() (string, error) {
	return pathsafe.ExistingDir(s.Config.BackupPath)
}

func (s *Server) clientPackageStorageRoot() (string, error) {
	return pathsafe.EnsureDir(s.Config.ClientPackagePath)
}

func uploadedTarget(root, name string) (string, error) {
	return pathsafe.Join(root, name)
}

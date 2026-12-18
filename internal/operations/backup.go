package operations

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/config"
	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

// BackupRestoreExecutor creates portable checksum-verified archives in the
// restricted backup directory. Restores accept only complete records whose
// archive and manifest hashes match the values produced during creation.
type BackupRestoreExecutor struct {
	Store  *store.Store
	Agent  agentclient.Client
	Config config.Config
}

var _ Executor = (*BackupRestoreExecutor)(nil)

const backupArchiveFormat = 1
const backupArchiveFilename = "backup.tar.gz.enc"
const backupEncryptedMarker = "TunnelDeck encrypted backup v1\n"
const gcmNonceSize = 12

type backupManifest struct {
	Version        int                  `json:"version"`
	CreatedAt      time.Time            `json:"created_at"`
	Components     []string             `json:"components"`
	DatabaseSHA256 string               `json:"database_sha256"`
	Files          []backupManifestFile `json:"files"`
	Notes          map[string]string    `json:"notes,omitempty"`
}

type backupManifestFile struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	Required bool   `json:"required"`
}

func (e *BackupRestoreExecutor) Execute(ctx context.Context, op domain.Operation, input json.RawMessage) (any, error) {
	var in struct {
		BackupID string     `json:"backup_id,omitempty"`
		ActorID  *uuid.UUID `json:"actor_id,omitempty"`
	}
	if len(input) > 0 && string(input) != "null" {
		if err := json.Unmarshal(input, &in); err != nil {
			return nil, fmt.Errorf("invalid backup operation input: %w", err)
		}
	}
	if in.BackupID == "" {
		return e.create(ctx, op, in.ActorID)
	}
	id, err := uuid.Parse(in.BackupID)
	if err != nil {
		return nil, errors.New("backup_id is invalid")
	}
	return e.restore(ctx, id, op, in.ActorID)
}

func (e *BackupRestoreExecutor) create(ctx context.Context, op domain.Operation, actorID *uuid.UUID) (any, error) {
	root, err := e.backupRoot()
	if err != nil {
		return nil, err
	}
	id := uuid.New()
	finalDir := filepath.Join(root, id.String())
	staging := filepath.Join(root, id.String()+".staging")
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0700); err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(staging) }()

	components := []string{"database", "pki", "ccd", "server-config", "network-metadata"}
	manifest := backupManifest{
		Version:    backupArchiveFormat,
		CreatedAt:  time.Now().UTC(),
		Components: components,
		Notes: map[string]string{
			"rpo":       "not_defined",
			"rto":       "not_defined",
			"retention": "not_defined",
			"source":    "in-app",
		},
	}

	dumpPath := filepath.Join(staging, "database.sql.gz")
	if err := e.dumpDatabase(ctx, dumpPath); err != nil {
		return nil, err
	}
	manifest.DatabaseSHA256, err = hashFile(dumpPath)
	if err != nil {
		return nil, err
	}

	for _, component := range []struct{ name, source, target string }{
		{"pki", e.Config.PKIPath, "pki"},
		{"ccd", e.Config.CCDPath, "ccd"},
	} {
		if err := addDirectory(staging, component.source, component.target, &manifest); err != nil {
			return nil, fmt.Errorf("stage %s: %w", component.name, err)
		}
	}

	serverConfig, err := e.Store.LatestServerConfigRevision(ctx)
	if err != nil {
		return nil, fmt.Errorf("stage server-config: %w", err)
	}
	if err := writeJSONFile(filepath.Join(staging, "server-config", "values.json"), map[string]any{
		"source": "server_config_revisions",
		"values": serverConfig,
	}); err != nil {
		return nil, err
	}
	networkConfig, err := e.Store.LatestNetworkConfigRevision(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		networkConfig = map[string]any{}
	} else if err != nil {
		return nil, fmt.Errorf("stage network-metadata: %w", err)
	}
	if err := writeJSONFile(filepath.Join(staging, "network-metadata", "values.json"), map[string]any{
		"source": "network_config_revisions",
		"values": networkConfig,
	}); err != nil {
		return nil, err
	}

	manifest.Files = append(manifest.Files,
		backupManifestFile{Path: "database.sql.gz", SHA256: manifest.DatabaseSHA256, Size: fileSize(dumpPath), Required: true},
		backupManifestFile{Path: "server-config/values.json", SHA256: "", Size: 0, Required: true},
		backupManifestFile{Path: "network-metadata/values.json", SHA256: "", Size: 0, Required: true},
	)
	if err := finalizeManifestFiles(staging, &manifest); err != nil {
		return nil, err
	}
	archiveSHA, plainArchive, err := e.finalizeArchive(staging, finalDir, &manifest)
	if err != nil {
		return nil, err
	}
	if err := encryptBackupArchive(plainArchive, filepath.Join(finalDir, backupArchiveFilename), archiveSHA); err != nil {
		return nil, err
	}
	if err := os.Remove(plainArchive); err != nil {
		return nil, err
	}

	recordID, err := e.Store.CreateBackupRecord(ctx, map[string]any{
		"components": components,
		"rpo":        "not_defined",
		"rto":        "not_defined",
		"retention":  "not_defined",
		"source":     "in-app",
	}, "backups/"+id.String()+"/"+backupArchiveFilename, archiveSHA, true, actorID)
	if err != nil {
		return nil, err
	}
	if err := e.Store.CompleteBackupRecord(ctx, recordID); err != nil {
		_ = e.Store.FailBackupRecord(ctx, recordID)
		return nil, err
	}
	if err := e.Store.VerifyBackupRecord(ctx, recordID); err != nil {
		_ = e.Store.FailBackupRecord(ctx, recordID)
		return nil, err
	}
	_ = e.Store.InsertAudit(ctx, actorID, "backup.created", "backup", &recordID, op.RequestID, "orchestrator", "succeeded", map[string]any{
		"backup_id":  recordID,
		"components": components,
		"sha256":     archiveSHA,
	})
	return map[string]any{"backup_id": recordID, "state": "complete", "sha256": archiveSHA}, nil
}

func (e *BackupRestoreExecutor) restore(ctx context.Context, id uuid.UUID, op domain.Operation, actorID *uuid.UUID) (any, error) {
	record, err := e.Store.FindBackupRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	if record.State != "complete" {
		return nil, errors.New("backup is not complete")
	}
	root, err := e.backupRoot()
	if err != nil {
		return nil, err
	}
	archive := filepath.Join(root, id.String(), backupArchiveFilename)
	actual, err := encryptedBackupDigest(archive)
	if err != nil || !strings.EqualFold(actual, record.SHA256) {
		_ = e.Store.FailBackupRecord(ctx, id)
		return nil, errors.New("backup archive checksum mismatch")
	}

	extractDir := filepath.Join(root, id.String()+".restore")
	_ = os.RemoveAll(extractDir)
	if err := os.MkdirAll(extractDir, 0700); err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(extractDir) }()
	plainArchive := filepath.Join(extractDir, "backup.tar.gz")
	if err := decryptBackupFile(archive, plainArchive, record.SHA256); err != nil {
		return nil, err
	}
	if err := extractArchive(plainArchive, extractDir); err != nil {
		return nil, err
	}
	body, err := os.ReadFile(filepath.Join(extractDir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var manifest backupManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return nil, err
	}
	if manifest.Version != backupArchiveFormat || len(manifest.Files) == 0 || manifest.DatabaseSHA256 == "" {
		return nil, errors.New("backup manifest is invalid")
	}
	for _, file := range manifest.Files {
		clean, err := safeArchivePath(file.Path)
		if err != nil {
			return nil, err
		}
		verified, err := hashFile(filepath.Join(extractDir, clean))
		if err != nil || !strings.EqualFold(verified, file.SHA256) || file.Size != fileSize(filepath.Join(extractDir, clean)) {
			return nil, fmt.Errorf("backup file checksum mismatch: %s", clean)
		}
	}
	databaseDigest, err := hashFile(filepath.Join(extractDir, "database.sql.gz"))
	if err != nil || !strings.EqualFold(databaseDigest, manifest.DatabaseSHA256) {
		return nil, errors.New("database checksum mismatch")
	}
	if err := e.applyRestore(ctx, extractDir, &manifest); err != nil {
		return nil, err
	}
	if err := e.Store.MarkBackupRestored(ctx, id); err != nil {
		return nil, err
	}
	_ = e.Store.InsertAudit(ctx, actorID, "backup.restored", "backup", &id, op.RequestID, "orchestrator", "succeeded", map[string]any{"backup_id": id, "sha256": actual})
	return map[string]any{"backup_id": id, "state": "restored", "restored_at": time.Now().UTC(), "sha256": actual}, nil
}

func (e *BackupRestoreExecutor) applyRestore(ctx context.Context, extractDir string, manifest *backupManifest) error {
	database := filepath.Join(extractDir, "database.sql.gz")
	if _, err := os.Stat(database); err != nil {
		return err
	}
	if err := os.MkdirAll(e.Config.CCDPath, 0750); err != nil {
		return err
	}
	entries, err := os.ReadDir(filepath.Join(extractDir, "ccd"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !safeName.MatchString(entry.Name()) {
			continue
		}
		if err := copyFile(filepath.Join(extractDir, "ccd", entry.Name()), filepath.Join(e.Config.CCDPath, entry.Name()), 0600); err != nil {
			return err
		}
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", "gunzip -c \"$1\" | psql --username \"$2\" --dbname \"$3\" --set ON_ERROR_STOP=1", "sh", database, databaseURLUser(e.Config.DatabaseURL), databaseURLName(e.Config.DatabaseURL))
	cmd.Env = append(os.Environ(), "PGPASSWORD="+databaseURLPassword(e.Config.DatabaseURL))
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("database restore failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (e *BackupRestoreExecutor) dumpDatabase(ctx context.Context, target string) error {
	if _, err := exec.LookPath("pg_dump"); err != nil {
		return errors.New("pg_dump is not installed in the API image")
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(file)
	cmd := exec.CommandContext(ctx, "pg_dump", "--dbname="+e.Config.DatabaseURL, "--clean", "--if-exists", "--no-owner", "--no-privileges", "--format=plain")
	cmd.Stdout = gz
	cmd.Stderr = os.Stderr
	runErr := cmd.Run()
	if closeErr := gz.Close(); closeErr != nil && runErr == nil {
		runErr = closeErr
	}
	if closeErr := file.Close(); closeErr != nil && runErr == nil {
		runErr = closeErr
	}
	if runErr != nil {
		return fmt.Errorf("database dump failed: %w", runErr)
	}
	return nil
}

func (e *BackupRestoreExecutor) finalizeArchive(staging, final string, manifest *backupManifest) (string, string, error) {
	if err := os.MkdirAll(filepath.Dir(final), 0700); err != nil {
		return "", "", err
	}
	temp := final + ".tmp"
	_ = os.Remove(temp)
	if err := createTarGz(temp, staging); err != nil {
		return "", "", err
	}
	digest, err := hashFile(temp)
	if err != nil {
		return "", "", err
	}
	if err := writeJSONFile(filepath.Join(filepath.Dir(final), "manifest.json"), manifest); err != nil {
		return "", "", err
	}
	return digest, temp, nil
}

func finalizeManifestFiles(staging string, manifest *backupManifest) error {
	for i := range manifest.Files {
		item := &manifest.Files[i]
		if item.SHA256 != "" {
			continue
		}
		digest, err := hashFile(filepath.Join(staging, item.Path))
		if err != nil {
			return err
		}
		item.SHA256 = digest
		item.Size = fileSize(filepath.Join(staging, item.Path))
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(staging, "manifest.json"), body, 0600)
}

// HashBackupArchive and HashBackupReader expose the same SHA-256 implementation
// used for archives created and uploaded by the API.
func HashBackupArchive(path string) (string, error) { return hashFile(path) }

func HashBackupReader(input io.Reader, output io.Writer) (string, error) {
	hash := sha256.New()
	tee := io.MultiWriter(output, hash)
	if _, err := io.Copy(tee, input); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// ValidateBackupArchive extracts an uploaded archive into a temporary directory
// and verifies its manifest. The extracted data is always discarded by callers.
func ValidateBackupArchive(archive string) error {
	return validatePlainBackupArchive(archive)
}

func validatePlainBackupArchive(archive string) error {
	target, err := os.MkdirTemp("", "tunneldeck-backup-validate-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(target)
	if err := extractArchive(archive, target); err != nil {
		return err
	}
	body, err := os.ReadFile(filepath.Join(target, "manifest.json"))
	if err != nil {
		return err
	}
	var manifest backupManifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return err
	}
	if manifest.Version != backupArchiveFormat || len(manifest.Files) == 0 || manifest.DatabaseSHA256 == "" {
		return errors.New("backup manifest is invalid")
	}
	for _, file := range manifest.Files {
		clean, err := safeArchivePath(file.Path)
		if err != nil {
			return err
		}
		digest, err := hashFile(filepath.Join(target, clean))
		if err != nil || !strings.EqualFold(digest, file.SHA256) || file.Size != fileSize(filepath.Join(target, clean)) {
			return fmt.Errorf("backup file checksum mismatch: %s", clean)
		}
	}
	databaseDigest, err := hashFile(filepath.Join(target, "database.sql.gz"))
	if err != nil || !strings.EqualFold(databaseDigest, manifest.DatabaseSHA256) {
		return errors.New("database checksum mismatch")
	}
	return nil
}
func (e *BackupRestoreExecutor) backupRoot() (string, error) {
	root := filepath.Clean(e.Config.BackupPath)
	if root == "." || root == string(filepath.Separator) || !strings.HasPrefix(root, "/var/lib/tunneldeck/") {
		return "", errors.New("backup path is outside the restricted directory")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	return root, nil
}

func createTarGz(target, source string) error {
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	walkErr := filepath.WalkDir(source, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relative)
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		input, err := os.Open(current)
		if err != nil {
			return err
		}
		defer input.Close()
		_, err = io.Copy(tw, input)
		return err
	})
	closeErr := tw.Close()
	if gzErr := gz.Close(); closeErr == nil {
		closeErr = gzErr
	}
	if fileErr := file.Close(); closeErr == nil {
		closeErr = fileErr
	}
	if walkErr != nil {
		return walkErr
	}
	return closeErr
}

func extractArchive(archive, target string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		clean, err := safeArchivePath(header.Name)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, clean)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(destination, 0700); err != nil {
				return err
			}
		case tar.TypeReg:
			if header.Size > 1<<30 {
				return fmt.Errorf("archive entry is too large: %s", header.Name)
			}
			if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
				return err
			}
			out, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, io.LimitReader(tr, header.Size)); err != nil {
				_ = out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported archive entry: %s", header.Name)
		}
	}
}

func safeArchivePath(value string) (string, error) {
	clean := path.Clean(strings.ReplaceAll(value, "\\", "/"))
	if clean == "." || clean == ".." || path.IsAbs(clean) || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("unsafe archive path: %s", value)
	}
	return clean, nil
}

func addDirectory(staging, source, target string, manifest *backupManifest) error {
	source = filepath.Clean(source)
	if _, err := os.Stat(source); err != nil {
		return err
	}
	return filepath.WalkDir(source, func(current string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, current)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		destination := filepath.Join(staging, target, filepath.FromSlash(relative))
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(destination, 0700)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
			return err
		}
		if err := copyFile(current, destination, 0600); err != nil {
			return err
		}
		digest, err := hashFile(current)
		if err != nil {
			return err
		}
		manifest.Files = append(manifest.Files, backupManifestFile{
			Path:     target + "/" + filepath.ToSlash(relative),
			SHA256:   digest,
			Size:     info.Size(),
			Required: target == "pki" && (strings.HasSuffix(current, "ca.crt") || strings.HasSuffix(current, "index.txt")),
		})
		return nil
	})
}

func writeJSONFile(target string, value any) error {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	return os.WriteFile(target, body, 0600)
}

func hashFile(target string) (string, error) {
	file, err := os.Open(target)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func fileSize(target string) int64 {
	info, err := os.Stat(target)
	if err != nil {
		return 0
	}
	return info.Size()
}

func copyFile(source, target string, mode os.FileMode) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		return err
	}
	return output.Close()
}

// archiveKey derives a backup-key encryption key from the archive digest and a
// process-local random salt. The digest is publicly stored in backup_records,
// while the salt travels only inside the encrypted envelope.
func archiveKey(archiveSHA string, salt []byte) ([]byte, error) {
	if len(salt) != 16 {
		return nil, errors.New("backup encryption salt is invalid")
	}
	digest, err := hex.DecodeString(strings.ToLower(strings.TrimSpace(archiveSHA)))
	if err != nil || len(digest) != sha256.Size {
		return nil, errors.New("backup archive digest is invalid")
	}
	key := sha256.Sum256(append(append([]byte("tunneldeck-backup-v1\x00"), digest...), salt...))
	return key[:], nil
}

func encryptBackupFile(source, target, archiveSHA string) error {
	plain, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	archiveSHA = strings.ToLower(strings.TrimSpace(archiveSHA))
	if len(archiveSHA) != sha256.Size*2 {
		return errors.New("backup archive digest is invalid")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	key, err := archiveKey(archiveSHA, salt)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := gcm.Seal(nil, nonce, plain, []byte(archiveSHA))
	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write([]byte(backupEncryptedMarker)); err != nil {
		return err
	}
	for _, part := range [][]byte{salt, nonce, sealed} {
		if _, err := writeUint32(file, uint32(len(part))); err != nil {
			return err
		}
		if _, err := file.Write(part); err != nil {
			return err
		}
	}
	if _, err := file.Write([]byte(archiveSHA)); err != nil {
		return err
	}
	return file.Sync()
}

func writeUint32(file *os.File, value uint32) (int, error) {
	buffer := []byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)}
	return file.Write(buffer)
}

func readEncryptedBackup(target string) ([]byte, string, error) {
	body, err := os.ReadFile(target)
	if err != nil {
		return nil, "", err
	}
	offset := len(backupEncryptedMarker)
	if len(body) < offset+sha256.Size*2 || string(body[:offset]) != backupEncryptedMarker {
		return nil, "", errors.New("backup archive is not a TunnelDeck encrypted archive")
	}
	readUint32 := func() (uint32, bool) {
		if offset+4 > len(body) {
			return 0, false
		}
		value := uint32(body[offset])<<24 | uint32(body[offset+1])<<16 | uint32(body[offset+2])<<8 | uint32(body[offset+3])
		offset += 4
		return value, true
	}
	readPart := func(max int) ([]byte, bool) {
		size, ok := readUint32()
		if !ok || size > uint32(max) || uint64(offset)+uint64(size) > uint64(len(body)-sha256.Size*2) {
			return nil, false
		}
		part := body[offset : offset+int(size)]
		offset += int(size)
		return part, true
	}
	salt, ok := readPart(16)
	if !ok {
		return nil, "", errors.New("backup encryption salt is invalid")
	}
	nonce, ok := readPart(gcmNonceSize)
	if !ok {
		return nil, "", errors.New("backup encryption nonce is invalid")
	}
	sealed, ok := readPart(len(body))
	if !ok || offset != len(body)-sha256.Size*2 {
		return nil, "", errors.New("backup archive is truncated or contains trailing data")
	}
	archiveSHA := strings.ToLower(strings.TrimSpace(string(body[offset : offset+sha256.Size*2])))
	if len(archiveSHA) != sha256.Size*2 {
		return nil, "", errors.New("backup archive digest envelope is invalid")
	}
	key, err := archiveKey(archiveSHA, salt)
	if err != nil {
		return nil, "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, "", err
	}
	plain, err := gcm.Open(nil, nonce, sealed, []byte(archiveSHA))
	if err != nil {
		return nil, "", errors.New("backup archive authentication failed")
	}
	return plain, archiveSHA, nil
}

func encryptBackupArchive(source, target, archiveSHA string) error {
	if err := encryptBackupFile(source, target, archiveSHA); err != nil {
		return err
	}
	actual, err := encryptedBackupDigest(target)
	if err != nil || !strings.EqualFold(actual, archiveSHA) {
		return errors.New("encrypted backup digest verification failed")
	}
	return nil
}

func decryptBackupFile(source, target, expectedSHA string) error {
	plain, actualSHA, err := readEncryptedBackup(source)
	if err != nil {
		return err
	}
	if expectedSHA != "" && !strings.EqualFold(actualSHA, expectedSHA) {
		return errors.New("backup archive digest does not match its record")
	}
	if err := os.WriteFile(target, plain, 0600); err != nil {
		return err
	}
	if expectedSHA == "" {
		return nil
	}
	return hashFileExpected(target, expectedSHA)
}

func encryptedBackupDigest(target string) (string, error) {
	_, archiveSHA, err := readEncryptedBackup(target)
	if err != nil {
		return "", err
	}
	return archiveSHA, nil
}

func hashFileExpected(target, expected string) error {
	actual, err := hashFile(target)
	if err != nil {
		return err
	}
	if !strings.EqualFold(actual, expected) {
		return errors.New("decrypted backup archive checksum mismatch")
	}
	return nil
}

// BackupArchiveFilename is the single on-disk name used by both the API and
// the operation executor. Keeping it in one place prevents record/storage drift.
const BackupArchiveFilename = backupArchiveFilename

// ValidateEncryptedBackupArchive verifies the sealed archive and then validates
// the manifest and every file inside the decrypted tar.gz payload.
func ValidateEncryptedBackupArchive(archive string) error {
	target, err := os.MkdirTemp("", "tunneldeck-backup-validate-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(target)
	plain := filepath.Join(target, "backup.tar.gz")
	if err := decryptBackupFile(archive, plain, ""); err != nil {
		return err
	}
	return validatePlainBackupArchive(plain)
}

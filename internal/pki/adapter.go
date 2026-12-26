package pki

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var commonNamePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")

var easyRSARenewConflictPattern = regexp.MustCompile(`(?i)cannot renew this certificate,\s*a conflicting file exists`)

type Adapter struct {
	Binary string
	PKIDir string
}

type Result struct {
	CommonName   string    `json:"common_name"`
	Serial       string    `json:"serial,omitempty"`
	Fingerprint  string    `json:"fingerprint,omitempty"`
	OutputDigest string    `json:"output_digest,omitempty"`
	NotBefore    time.Time `json:"not_before,omitempty"`
	NotAfter     time.Time `json:"not_after,omitempty"`
	CompletedAt  time.Time `json:"completed_at"`
}

func (a Adapter) Issue(ctx context.Context, cn string, days int) (Result, error) {
	return a.IssueUntil(ctx, cn, days, time.Time{})
}

func (a Adapter) Renew(ctx context.Context, cn string, days int) (Result, error) {
	return a.RenewUntil(ctx, cn, days, time.Time{})
}

func (a Adapter) Rotate(ctx context.Context, oldCN, newCN string, days int) (Result, error) {
	return a.RotateUntil(ctx, oldCN, newCN, days, time.Time{})
}

func (a Adapter) IssueUntil(ctx context.Context, cn string, days int, notAfter time.Time) (Result, error) {
	return a.issueWithNotAfter(ctx, cn, days, notAfter)
}

func (a Adapter) RenewUntil(ctx context.Context, cn string, days int, notAfter time.Time) (Result, error) {
	return a.renewWithNotAfter(ctx, cn, days, notAfter)
}

func (a Adapter) RotateUntil(ctx context.Context, oldCN, newCN string, days int, notAfter time.Time) (Result, error) {
	return a.rotateWithNotAfter(ctx, oldCN, newCN, days, notAfter)
}

// EnsurePKI creates the server PKI on a fresh named volume. Existing PKI data
// is never silently re-created: a partial tree is a deployment error that must
// be repaired or replaced by the operator.
func (a Adapter) EnsurePKI(ctx context.Context) error {
	if !filepath.IsAbs(a.PKIDir) || !filepath.IsAbs(a.Binary) {
		return errors.New("PKI paths must be absolute")
	}
	// Staging directory for first-time initialization (see below). Clear any
	// leftover from a previous crashed attempt so every start begins clean.
	staging := filepath.Join(filepath.Dir(a.PKIDir), ".pki-init-staging")
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("clear PKI staging directory: %w", err)
	}
	// 0711: the OpenVPN container drops privileges to nobody and must be able
	// to traverse the PKI tree to stat/read public files at runtime (notably
	// crl.pem, which OpenVPN re-stats before every TLS handshake to
	// hot-reload revocations), while still being unable to list contents.
	if err := os.MkdirAll(a.PKIDir, 0o711); err != nil {
		return fmt.Errorf("create PKI directory: %w", err)
	}
	missing := make([]string, 0)
	for _, name := range []string{
		"ca.crt",
		"private/ca.key",
		"issued/server.crt",
		"private/server.key",
		"dh.pem",
		"crl.pem",
	} {
		if _, err := os.Stat(filepath.Join(a.PKIDir, name)); errors.Is(err, os.ErrNotExist) {
			missing = append(missing, name)
		} else if err != nil {
			return fmt.Errorf("inspect PKI file %s: %w", name, err)
		}
	}
	if len(missing) == 0 {
		return a.FixPKIPermissions()
	}

	entries, err := os.ReadDir(a.PKIDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect PKI directory: %w", err)
	}
	for _, entry := range entries {
		if entry.Name() != "tmp" {
			return fmt.Errorf("PKI is incomplete; missing %s (remove or repair %s before starting)", strings.Join(missing, ", "), a.PKIDir)
		}
	}

	steps := [][]string{
		{"--batch", "init-pki"},
		{"--batch", "build-ca", "nopass"},
		{"--batch", "build-server-full", "server", "nopass"},
		{"--batch", "gen-dh"},
		{"--batch", "gen-crl"},
	}
	// Easy-RSA's init-pki unconditionally rm -rf's an existing EASYRSA_PKI
	// directory (auto-confirmed in batch mode). PKIDir is a Docker volume
	// mount point and the kernel refuses to remove mount points (EBUSY), so
	// initializing directly on the volume can never succeed. Run the five
	// steps in a staging directory on the container's own filesystem (a
	// sibling of PKIDir, not a mount point), then move the finished tree
	// into the volume.
	for _, step := range steps {
		if _, err := a.runInPKIDir(ctx, staging, step...); err != nil {
			os.RemoveAll(staging)
			return fmt.Errorf("initialize PKI with %s: %w", strings.Join(step, " "), err)
		}
	}
	if err := movePKIContents(staging, a.PKIDir); err != nil {
		return fmt.Errorf("move initialized PKI into %s: %w", a.PKIDir, err)
	}
	if err := os.RemoveAll(staging); err != nil {
		return fmt.Errorf("remove PKI staging directory: %w", err)
	}
	return a.FixPKIPermissions()
}

// easyrsaExpiryArgs produces global Easy-RSA validity arguments.
// Easy-RSA 3.x only applies --days to build/renew subcommands through the
// EASYRSA_ALIAS_DAYS -> EASYRSA_CERT_EXPIRE mapping, which defaults to 365 days
// when --days is absent. For exact expiry (hour-based temporary certificates),
// --enddate is passed directly to OpenSSL and overrides any day count.
func easyrsaExpiryArgs(days int, notAfter time.Time) []string {
	if !notAfter.IsZero() {
		return []string{"--enddate=" + notAfter.UTC().Format("060102150405Z")}
	}
	if days > 0 {
		return []string{"--days=" + strconv.Itoa(days)}
	}
	return nil
}

func (a Adapter) issueWithNotAfter(ctx context.Context, cn string, days int, notAfter time.Time) (Result, error) {
	args := append(easyrsaExpiryArgs(days, notAfter), "build-client-full", cn, "nopass")
	return a.runCert(ctx, args, cn, notAfter)
}

func (a Adapter) renewWithNotAfter(ctx context.Context, cn string, days int, notAfter time.Time) (Result, error) {
	conflictPath := filepath.Join(a.PKIDir, "renewed", "issued", cn+".crt")
	if _, err := os.Stat(conflictPath); err == nil {
		if err := a.clearRenewedCertificate(ctx, cn); err != nil {
			return Result{}, fmt.Errorf("clear previously renewed certificate: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return Result{}, fmt.Errorf("inspect renewed certificate: %w", err)
	}
	args := append(easyrsaExpiryArgs(days, notAfter), "renew", cn)
	result, err := a.runCert(ctx, args, cn, notAfter)
	if err == nil || !easyRSARenewConflictPattern.MatchString(err.Error()) {
		return result, err
	}
	if clearErr := a.clearRenewedCertificate(ctx, cn); clearErr != nil {
		return result, fmt.Errorf("%w; clear renewed certificate: %v", err, clearErr)
	}
	return a.runCert(ctx, args, cn, notAfter)
}

func (a Adapter) rotateWithNotAfter(ctx context.Context, oldCN, newCN string, days int, notAfter time.Time) (Result, error) {
	if oldCN == newCN {
		return Result{}, errors.New("old and new common names must differ")
	}
	state, found, err := certificateStateInIndex(a.PKIDir, newCN)
	if err != nil {
		return Result{}, err
	}
	var result Result
	switch {
	case found && state == "V":
		// The old certificate may already have been revoked by an earlier
		// attempt. Reuse the pending replacement so retry can finish safely.
		result = Result{CommonName: newCN, CompletedAt: time.Now().UTC()}
		result.Serial, result.Fingerprint, err = readCertSerialFingerprint(a.PKIDir, newCN)
		if err != nil {
			return Result{}, fmt.Errorf("read existing replacement certificate identity: %w", err)
		}
		if result.Serial == "" {
			return Result{}, errors.New("existing replacement certificate serial is missing")
		}
		result.NotBefore, result.NotAfter, err = readCertValidity(a.PKIDir, newCN)
		if err != nil {
			return Result{}, fmt.Errorf("read existing replacement certificate: %w", err)
		}
		if !notAfter.IsZero() && result.NotAfter.Before(notAfter.Add(-24*time.Hour)) {
			return Result{}, fmt.Errorf("existing replacement expires at %s, before requested %s", result.NotAfter.Format(time.RFC3339), notAfter.Format(time.RFC3339))
		}
	case found:
		return Result{}, fmt.Errorf("replacement certificate %s already exists in state %s", newCN, state)
	default:
		args := append(easyrsaExpiryArgs(days, notAfter), "build-client-full", newCN, "nopass")
		result, err = a.runCert(ctx, args, newCN, notAfter)
		if err != nil {
			return result, err
		}
	}
	// Create/verify the replacement first. If revoking the old CN fails, a
	// retry can reuse this exact replacement instead of encountering a name
	// collision after the old credential has already been revoked.
	if _, err := a.Revoke(ctx, oldCN); err != nil {
		return result, fmt.Errorf("revoke old certificate failed: %w", err)
	}
	return result, nil
}

func (a Adapter) runCert(ctx context.Context, args []string, cn string, notAfter time.Time) (Result, error) {
	result, err := a.run(ctx, args...)
	if err != nil {
		return result, err
	}
	notBefore, actualNotAfter, readErr := readCertValidity(a.PKIDir, cn)
	if readErr != nil {
		if !notAfter.IsZero() {
			return result, fmt.Errorf("read certificate validity failed: %w", readErr)
		}
		return result, nil
	}
	result.NotBefore, result.NotAfter = notBefore, actualNotAfter
	if !notAfter.IsZero() && actualNotAfter.Before(notAfter.Add(-time.Minute)) {
		return result, fmt.Errorf("certificate expiry %s is earlier than requested %s", actualNotAfter.Format(time.RFC3339), notAfter.Format(time.RFC3339))
	}
	return result, nil
}

// RevokeAll revokes every Easy-RSA record that still carries the common name:
// the current issued certificate and any archived copies created by renewals.
// Normal revoke keeps its existing behavior; temporary-certificate migration
// uses this method so a legacy CN cannot remain usable through an older cert.
func (a Adapter) RevokeAll(ctx context.Context, cn string) (Result, error) {
	if !commonNamePattern.MatchString(cn) {
		return Result{}, errors.New("invalid common name")
	}
	result := Result{CommonName: cn, CompletedAt: time.Now().UTC()}
	revokedAny := false
	for _, step := range []struct {
		command string
		path    string
	}{
		{"revoke", filepath.Join(a.PKIDir, "issued", cn+".crt")},
		{"revoke-renewed", filepath.Join(a.PKIDir, "renewed", "issued", cn+".crt")},
		{"revoke-expired", filepath.Join(a.PKIDir, "expired", "issued", cn+".crt")},
	} {
		if _, err := os.Stat(step.path); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return result, fmt.Errorf("inspect PKI certificate for %s: %w", cn, err)
		}
		revoked, err := a.run(ctx, step.command, cn)
		if err != nil {
			return result, fmt.Errorf("revoke %s with %s: %w", cn, step.command, err)
		}
		result = revoked
		revokedAny = true
	}
	if !revokedAny {
		result.CompletedAt = time.Now().UTC()
	}
	return result, nil
}

func (a Adapter) Revoke(ctx context.Context, cn string) (Result, error) {
	if !commonNamePattern.MatchString(cn) {
		return Result{}, errors.New("invalid common name")
	}
	revoked, err := certificateRevokedInIndex(a.PKIDir, cn)
	if err != nil {
		return Result{}, err
	}
	if revoked {
		return Result{CommonName: cn, CompletedAt: time.Now().UTC()}, nil
	}
	return a.run(ctx, "revoke", cn)
}

func certificateRevokedInIndex(pkiDir, cn string) (bool, error) {
	state, found, err := certificateStateInIndex(pkiDir, cn)
	if err != nil {
		return false, err
	}
	return found && state != "V", nil
}

func certificateStateInIndex(pkiDir, cn string) (string, bool, error) {
	index, err := os.Open(filepath.Join(pkiDir, "index.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer index.Close()
	scanner := bufio.NewScanner(index)
	var state string
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "	")
		if len(fields) < 6 {
			continue
		}
		for _, part := range strings.Split(fields[5], "/") {
			if strings.HasPrefix(part, "CN=") && strings.TrimPrefix(part, "CN=") == cn {
				state = fields[0]
				break
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return "", false, err
	}
	return state, state != "", nil
}

// Easy-RSA 3.x refuses to renew the same CN again while an archived copy from
// a previous renewal exists in renewed/issued/<CN>.crt. Revoking that archive
// record clears the collision and keeps CRL consistent across repeat renewals.
func (a Adapter) clearRenewedCertificate(ctx context.Context, cn string) error {
	if !commonNamePattern.MatchString(cn) {
		return errors.New("invalid common name")
	}
	if _, err := a.run(ctx, "revoke-renewed", cn); err != nil {
		return err
	}
	if err := a.GenerateCRL(ctx); err != nil {
		return fmt.Errorf("regenerate CRL: %w", err)
	}
	return nil
}

func (a Adapter) GenerateCRL(ctx context.Context) error {
	_, err := a.run(ctx, "gen-crl")
	return err
}

// parseOpenSSLCertDate accepts RFC3339, the ISO-8601 variant emitted by some
// OpenSSL 3.x builds ("2026-12-24 14:50:41Z"), and the legacy OpenSSL format
// ("Dec 24 14:50:41 2026 GMT").
func parseOpenSSLCertDate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02 15:04:05Z07:00",
		"Jan 2 15:04:05 2006 MST",
	} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported openssl certificate date %q", raw)
}

func readCertValidity(pkiDir, cn string) (time.Time, time.Time, error) {
	certPath := filepath.Join(pkiDir, "issued", cn+".crt")
	if _, err := os.Stat(certPath); err != nil {
		return time.Time{}, time.Time{}, err
	}
	out, err := exec.Command("openssl", "x509", "-in", certPath, "-noout", "-startdate", "-enddate").Output()
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	var notBefore, notAfter time.Time
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "notBefore="):
			notBefore, err = parseOpenSSLCertDate(strings.TrimPrefix(line, "notBefore="))
		case strings.HasPrefix(line, "notAfter="):
			notAfter, err = parseOpenSSLCertDate(strings.TrimPrefix(line, "notAfter="))
		}
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("parse certificate validity: %w", err)
		}
	}
	if notBefore.IsZero() || notAfter.IsZero() {
		return time.Time{}, time.Time{}, errors.New("openssl returned incomplete certificate validity")
	}
	return notBefore.UTC(), notAfter.UTC(), nil
}

func (a Adapter) run(ctx context.Context, args ...string) (Result, error) {
	return a.runInPKIDir(ctx, a.PKIDir, args...)
}

// runInPKIDir executes Easy-RSA against the given PKI directory. Besides the
// live a.PKIDir it is used for the staged first-time initialization in
// EnsurePKI, where the PKI must not live on a mount point yet.
func (a Adapter) runInPKIDir(ctx context.Context, pkiDir string, args ...string) (Result, error) {
	if !filepath.IsAbs(a.Binary) || !filepath.IsAbs(pkiDir) {
		return Result{}, errors.New("PKI paths must be absolute")
	}
	if _, err := os.Stat(a.Binary); err != nil {
		return Result{}, fmt.Errorf("easyrsa binary unavailable: %w", err)
	}
	if err := validateArgs(args); err != nil {
		return Result{}, err
	}
	command := exec.CommandContext(ctx, a.Binary, args...)
	command.Dir = pkiDir
	// Easy-RSA 3.2.5 needs an explicit temporary directory and a consistent
	// EASYRSA root when invoked from an arbitrary working directory.
	tmpDir := filepath.Join(pkiDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("easyrsa tmp dir unavailable: %w", err)
	}
	command.Env = append(os.Environ(),
		"EASYRSA_BATCH=1",
		"EASYRSA="+filepath.Dir(pkiDir),
		"EASYRSA_PKI="+pkiDir,
		"EASYRSA_TEMP_DIR="+tmpDir,
	)
	args = append([]string{"--pki-dir=" + pkiDir, "--tmp-dir=" + tmpDir}, args...)
	var output limitedBuffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	digest := sha256.Sum256(output.Bytes())
	cn := findCN(args)
	result := Result{CommonName: cn, OutputDigest: hex.EncodeToString(digest[:]), CompletedAt: time.Now().UTC()}
	if err != nil {
		return result, fmt.Errorf("easyrsa operation failed: %w", err)
	}
	// Easy-RSA 3.x creates files with 0600/0700. Re-apply the shared-volume
	// policy after every operation so OpenVPN can read only the server key and
	// public material, while the agent remains the only reader of CA/client keys.
	if err := a.FixPKIPermissions(); err != nil {
		return result, fmt.Errorf("fix PKI permissions: %w", err)
	}
	if serial, fingerprint, ok := parseSerialFingerprint(output.String(), cn, pkiDir); ok {
		result.Serial = serial
		result.Fingerprint = fingerprint
	}
	return result, nil
}

// movePKIContents moves every entry of the staging tree into dst, falling
// back to a recursive copy when the two live on different filesystems (the
// normal case: container layer -> named volume). The Easy-RSA scratch "tmp"
// directory is skipped; runInPKIDir re-creates it on demand.
func movePKIContents(src, dst string) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "tmp" {
			continue
		}
		s := filepath.Join(src, entry.Name())
		d := filepath.Join(dst, entry.Name())
		err := os.Rename(s, d)
		if err == nil {
			continue
		}
		// Cross-device renames (container layer -> named volume) are the
		// normal case; fall back to a recursive copy for any rename error.
		if cerr := copyTree(s, d); cerr != nil {
			return fmt.Errorf("move %s: %v (copy fallback: %w)", entry.Name(), err, cerr)
		}
		if rerr := os.RemoveAll(s); rerr != nil {
			return fmt.Errorf("remove staged %s: %w", entry.Name(), rerr)
		}
	}
	return nil
}

// copyTree recursively copies src to dst preserving file modes. Easy-RSA
// output contains only regular files and directories.
func copyTree(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyTree(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("unsupported PKI entry type: %s", src)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, info.Mode().Perm())
}

// FixPKIPermissions applies the shared-volume policy. Public PKI material is
// readable by both containers. OpenVPN only needs server.key; client keys and
// ca.key stay owner-only even though both containers share the volume.
// Directories are 0711 (traversable but not listable) so the unprivileged
// OpenVPN user can stat/read the public files it needs at runtime; Easy-RSA
// would otherwise reset every directory to 0750 after each operation.
func (a Adapter) FixPKIPermissions() error {
	return filepath.Walk(a.PKIDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		// Skip the tmp directory (Easy-RSA internal use, 0700 is fine).
		if info.IsDir() && info.Name() == "tmp" {
			return filepath.SkipDir
		}
		// Skip the revoked/ and renewed/ directories (archive only).
		if info.IsDir() && (info.Name() == "revoked" || info.Name() == "renewed") {
			return filepath.SkipDir
		}
		if info.IsDir() {
			mode := os.FileMode(0o711)
			if info.Name() == "tmp" {
				mode = 0o700
			}
			return os.Chmod(path, mode)
		}
		// OpenVPN creates this shared key as root; it is not Easy-RSA state and
		// is managed by the OpenVPN entrypoint, so the unprivileged agent must
		// not try to chmod it.
		if info.Name() == "tls-crypt.key" {
			return nil
		}
		mode := os.FileMode(0o644)
		if filepath.Base(filepath.Dir(path)) == "private" && strings.HasSuffix(info.Name(), ".key") {
			mode = 0o600
			if info.Name() == "server.key" {
				mode = 0o640
			}
		}
		return os.Chmod(path, mode)
	})
}

// parseSerialFingerprint extracts the certificate serial and SHA256
// fingerprint from easyrsa output, falling back to reading the issued
// certificate with openssl when Easy-RSA does not print them.
func parseSerialFingerprint(output, cn, pkiDir string) (serial, fingerprint string, ok bool) {
	serialPattern := regexp.MustCompile(`(?i)serial\s+is:?\s*([0-9A-Fa-f]{2,})`)
	fingerprintPattern := regexp.MustCompile(`(?i)SHA256 Fingerprint=([0-9A-Fa-f:]{16,})`)
	if match := serialPattern.FindStringSubmatch(output); match != nil {
		serial = strings.ToUpper(strings.ReplaceAll(match[1], " ", ""))
	}
	if match := fingerprintPattern.FindStringSubmatch(output); match != nil {
		fingerprint = strings.ToUpper(strings.ReplaceAll(match[1], " ", ""))
	}
	if (serial == "" || fingerprint == "") && cn != "" && pkiDir != "" {
		if s, f, ferr := readCertSerialFingerprint(pkiDir, cn); ferr == nil {
			if serial == "" {
				serial = s
			}
			if fingerprint == "" {
				fingerprint = f
			}
		}
	}
	ok = serial != "" || fingerprint != ""
	return serial, fingerprint, ok
}

func readCertSerialFingerprint(pkiDir, cn string) (serial, fingerprint string, err error) {
	certPath := filepath.Join(pkiDir, "issued", cn+".crt")
	if _, statErr := os.Stat(certPath); statErr != nil {
		return "", "", statErr
	}
	serialOut, serialErr := exec.Command("openssl", "x509", "-in", certPath, "-noout", "-serial").Output()
	if serialErr == nil {
		serial = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(serialOut)), "serial="))
	}
	fpOut, fpErr := exec.Command("openssl", "x509", "-in", certPath, "-noout", "-fingerprint", "-sha256").Output()
	if fpErr == nil {
		line := strings.TrimSpace(string(fpOut))
		if idx := strings.Index(line, "="); idx >= 0 {
			fingerprint = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(line[idx+1:]), " ", ""))
		}
	}
	if serial == "" && fingerprint == "" {
		err = errors.New("openssl returned no serial or fingerprint")
	}
	return serial, fingerprint, err
}

func validateArgs(args []string) error {
	for _, arg := range args {
		if arg == "" || strings.ContainsFunc(arg, func(r rune) bool { return r < 32 || r == 127 }) {
			return errors.New("invalid PKI argument")
		}
	}
	for i, arg := range args {
		if (arg == "build-client-full" || arg == "renew" || arg == "revoke") && i+1 >= len(args) {
			return errors.New("common name is missing")
		}
		if (arg == "build-client-full" || arg == "renew" || arg == "revoke") && !commonNamePattern.MatchString(args[i+1]) {
			return errors.New("invalid common name")
		}
		if arg == "--days" && (i+1 >= len(args) || !regexp.MustCompile(`^[0-9]+$`).MatchString(args[i+1])) {
			return errors.New("invalid validity days")
		}
	}
	return nil
}

func findCN(args []string) string {
	for i, arg := range args {
		if (arg == "build-client-full" || arg == "renew" || arg == "revoke") && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	const limit = 128 * 1024
	n := len(p)
	if b.Len() < limit {
		remain := limit - b.Len()
		if n > remain {
			p = p[:remain]
		}
	} else {
		p = nil
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}

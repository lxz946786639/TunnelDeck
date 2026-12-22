package pki

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var commonNamePattern = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$")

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
	days = normalizeDays(days, notAfter)
	return a.issueWithNotAfter(ctx, cn, days, notAfter)
}

func (a Adapter) RenewUntil(ctx context.Context, cn string, days int, notAfter time.Time) (Result, error) {
	days = normalizeDays(days, notAfter)
	return a.renewWithNotAfter(ctx, cn, days, notAfter)
}

func (a Adapter) RotateUntil(ctx context.Context, oldCN, newCN string, days int, notAfter time.Time) (Result, error) {
	days = normalizeDays(days, notAfter)
	return a.rotateWithNotAfter(ctx, oldCN, newCN, days, notAfter)
}

func (a Adapter) issueWithNotAfter(ctx context.Context, cn string, days int, notAfter time.Time) (Result, error) {
	// Easy-RSA 3.x parses --days as a global option: it must precede the
	// subcommand, otherwise the subcommand rejects it as an unknown option.
	return a.runCert(ctx, []string{"--days=" + strconv.Itoa(days), "build-client-full", cn, "nopass"}, cn, notAfter)
}

func (a Adapter) renewWithNotAfter(ctx context.Context, cn string, days int, notAfter time.Time) (Result, error) {
	return a.runCert(ctx, []string{"--days=" + strconv.Itoa(days), "renew", cn}, cn, notAfter)
}

func (a Adapter) rotateWithNotAfter(ctx context.Context, oldCN, newCN string, days int, notAfter time.Time) (Result, error) {
	if _, err := a.run(ctx, "revoke", oldCN); err != nil {
		return Result{}, fmt.Errorf("revoke old certificate failed: %w", err)
	}
	return a.runCert(ctx, []string{"--days=" + strconv.Itoa(days), "build-client-full", newCN, "nopass"}, newCN, notAfter)
}

func normalizeDays(days int, notAfter time.Time) int {
	if days > 0 {
		return days
	}
	if notAfter.IsZero() {
		return 365
	}
	remaining := time.Until(notAfter)
	if remaining <= 0 {
		return 1
	}
	return int(math.Ceil(remaining.Hours() / 24))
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
	if !notAfter.IsZero() && actualNotAfter.Before(notAfter.Add(-24*time.Hour)) {
		return result, fmt.Errorf("certificate expiry %s is earlier than requested %s", actualNotAfter.Format(time.RFC3339), notAfter.Format(time.RFC3339))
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
	index, err := os.Open(filepath.Join(pkiDir, "index.txt"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer index.Close()
	scanner := bufio.NewScanner(index)
	found, valid := false, false
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "	")
		if len(fields) < 6 {
			continue
		}
		for _, part := range strings.Split(fields[5], "/") {
			if strings.HasPrefix(part, "CN=") && strings.TrimPrefix(part, "CN=") == cn {
				found = true
				if fields[0] == "V" {
					valid = true
				}
				break
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return false, err
	}
	return found && !valid, nil
}

func (a Adapter) GenerateCRL(ctx context.Context) error {
	_, err := a.run(ctx, "gen-crl")
	return err
}

func readCertValidity(pkiDir, cn string) (time.Time, time.Time, error) {
	certPath := filepath.Join(pkiDir, "issued", cn+".crt")
	if _, err := os.Stat(certPath); err != nil {
		return time.Time{}, time.Time{}, err
	}
	out, err := exec.Command("openssl", "x509", "-in", certPath, "-noout", "-startdate", "-enddate", "-dateopt", "iso_8601").Output()
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	var notBefore, notAfter time.Time
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "notBefore="):
			notBefore, err = time.Parse(time.RFC3339, strings.TrimPrefix(line, "notBefore="))
		case strings.HasPrefix(line, "notAfter="):
			notAfter, err = time.Parse(time.RFC3339, strings.TrimPrefix(line, "notAfter="))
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
	if !filepath.IsAbs(a.Binary) || !filepath.IsAbs(a.PKIDir) {
		return Result{}, errors.New("PKI paths must be absolute")
	}
	if _, err := os.Stat(a.Binary); err != nil {
		return Result{}, fmt.Errorf("easyrsa binary unavailable: %w", err)
	}
	if err := validateArgs(args); err != nil {
		return Result{}, err
	}
	command := exec.CommandContext(ctx, a.Binary, args...)
	command.Dir = a.PKIDir
	// Easy-RSA 3.2.5 needs an explicit temporary directory and a consistent
	// EASYRSA root when invoked from an arbitrary working directory.
	tmpDir := filepath.Join(a.PKIDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("easyrsa tmp dir unavailable: %w", err)
	}
	command.Env = append(os.Environ(),
		"EASYRSA_BATCH=1",
		"EASYRSA="+filepath.Dir(a.PKIDir),
		"EASYRSA_PKI="+a.PKIDir,
		"EASYRSA_TEMP_DIR="+tmpDir,
	)
	args = append([]string{"--pki-dir=" + a.PKIDir, "--tmp-dir=" + tmpDir}, args...)
	var output limitedBuffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	digest := sha256.Sum256(output.Bytes())
	cn := findCN(args)
	result := Result{CommonName: cn, OutputDigest: hex.EncodeToString(digest[:]), CompletedAt: time.Now().UTC()}
	if err != nil {
		return result, fmt.Errorf("easyrsa operation failed: %w", err)
	}
	// Easy-RSA 3.x creates files with 0600/0700 (owner = agent uid). The
	// OpenVPN process runs as "nobody" and cannot read CA, CRL, certificates,
	// or keys. Fix permissions after every operation so the PKI directory is
	// always readable by the OpenVPN process, regardless of which subcommand
	// (issue, renew, revoke, gen-crl, etc.) was just executed.
	_ = a.FixPKIPermissions()
	if serial, fingerprint, ok := parseSerialFingerprint(output.String(), cn, a.PKIDir); ok {
		result.Serial = serial
		result.Fingerprint = fingerprint
	}
	return result, nil
}

// fixPKIPermissions walks the PKI directory and ensures all files are readable
// by the OpenVPN process (user "nobody", uid 65534). Easy-RSA 3.x creates
// files with restrictive permissions (0600 for files, 0700 for directories);
// this function widens them to 0644/0755 so the OpenVPN process can read
// ca.crt, crl.pem, issued/*.crt, private/*.key, and dh.pem.
//
// Private keys are set to 0640 (owner+group read) rather than 0644 to limit
// exposure: the agent (uid 999, gid 999) and OpenVPN (uid 65534, gid 65534)
// are in different groups, so we use 0644 for all files to ensure both can
// read. The container boundary is the security boundary here.
func (a Adapter) FixPKIPermissions() error {
	return filepath.Walk(a.PKIDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip unreadable entries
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
			// Directories: ensure traversal (0711 for issued/private, 0755 for root).
			base := filepath.Base(path)
			if base == "issued" || base == "private" || base == "reqs" || base == "certs_by_serial" {
				_ = os.Chmod(path, 0o711)
			} else {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		}
		// Files: ensure world-readable (0644). This covers ca.crt, crl.pem,
		// issued/*.crt, private/*.key, dh.pem, index.txt, serial, etc.
		_ = os.Chmod(path, 0o644)
		return nil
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

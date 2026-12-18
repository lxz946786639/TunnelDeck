package pki

import (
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
	CompletedAt  time.Time `json:"completed_at"`
}

func (a Adapter) Issue(ctx context.Context, cn string) (Result, error) {
	return a.run(ctx, "build-client-full", cn, "nopass")
}
func (a Adapter) Renew(ctx context.Context, cn string) (Result, error) {
	return a.run(ctx, "renew", cn, "nopass")
}
func (a Adapter) Rotate(ctx context.Context, oldCN, newCN string) (Result, error) {
	if _, err := a.run(ctx, "revoke", oldCN); err != nil {
		return Result{}, err
	}
	return a.run(ctx, "build-client-full", newCN, "nopass")
}
func (a Adapter) Revoke(ctx context.Context, cn string) (Result, error) {
	return a.run(ctx, "revoke", cn)
}
func (a Adapter) GenerateCRL(ctx context.Context) error { _, err := a.run(ctx, "gen-crl"); return err }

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
	// Easy-RSA 3.2.5 layout rules (verified against the 3.2.5 script):
	//   - Without --tmp-dir it fails with "easyrsa_mktemp - Temporary
	//     session undefined", so pass an explicit scratch dir.
	//   - default_vars() derives EASYRSA_PKI as "$EASYRSA/pki" where
	//     EASYRSA defaults to $PWD, so a relative or doubled path breaks
	//     the temp-file move. Point EASYRSA at the PKI's parent and pass
	//     the absolute PKI path via --pki-dir so the derived default
	//     resolves to the same directory.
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
	if serial, fingerprint, ok := parseSerialFingerprint(output.String(), cn, a.PKIDir); ok {
		result.Serial = serial
		result.Fingerprint = fingerprint
	}
	return result, nil
}

// parseSerialFingerprint extracts the certificate serial and SHA256
// fingerprint from easyrsa output. Easy-RSA 3 prints lines such as:
//   "The certificate serial is: 4A3B..."
//   "SHA256 Fingerprint=AB:CD:EF:..."
// Easy-RSA 3.2.5 does not print the serial for build-client-full, so the
// caller also passes the PKI directory and we fall back to reading the
// certificate file with openssl when the output does not contain the values.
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

// readCertSerialFingerprint reads the serial and SHA256 fingerprint from the
// issued certificate file using openssl. This is the reliable fallback for
// Easy-RSA 3.2.5 where build-client-full output does not include the serial.
func readCertSerialFingerprint(pkiDir, cn string) (serial, fingerprint string, err error) {
	certPath := filepath.Join(pkiDir, "issued", cn+".crt")
	if _, statErr := os.Stat(certPath); statErr != nil {
		return "", "", statErr
	}
	serialOut, serialErr := exec.CommandContext(context.Background(), "openssl", "x509", "-in", certPath, "-noout", "-serial").Output()
	if serialErr == nil {
		serial = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(serialOut)), "serial="))
	}
	fpOut, fpErr := exec.CommandContext(context.Background(), "openssl", "x509", "-in", certPath, "-noout", "-fingerprint", "-sha256").Output()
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
		if strings.ContainsFunc(arg, func(r rune) bool { return r < 32 || r == 127 }) || arg == "" {
			return errors.New("invalid PKI argument")
		}
	}
	for i, arg := range args {
		if (arg == "build-client-full" || arg == "renew" || arg == "revoke") && i+1 < len(args) && !commonNamePattern.MatchString(args[i+1]) {
			return errors.New("invalid common name")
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

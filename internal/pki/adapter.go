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
	command.Env = append(os.Environ(), "EASYRSA_BATCH=1", "EASYRSA_PKI="+a.PKIDir)
	var output limitedBuffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	digest := sha256.Sum256(output.Bytes())
	result := Result{CommonName: findCN(args), OutputDigest: hex.EncodeToString(digest[:]), CompletedAt: time.Now().UTC()}
	if err != nil {
		return result, fmt.Errorf("easyrsa operation failed: %w", err)
	}
	return result, nil
}

func validateArgs(args []string) error {
	for _, arg := range args {
		if strings.ContainsAny(arg, "\\r\\n") || arg == "" {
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

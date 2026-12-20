package computeruse

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var (
	// ErrDriverTrustFailed reports any failure of the helper trust contract.
	ErrDriverTrustFailed = errors.New("computeruse: driver trust verification failed")
)

// TrustReport summarizes the verified identity and integrity of the helper.
type TrustReport struct {
	Profile          string `json:"profile"`
	RequestedPath    string `json:"requestedPath"`
	CanonicalPath    string `json:"canonicalPath"`
	SHA256           string `json:"sha256"`
	Identifier       string `json:"identifier,omitempty"`
	TeamID           string `json:"teamId,omitempty"`
	HardenedRuntime  bool   `json:"hardenedRuntime"`
	Notarized        bool   `json:"notarized"`
	SignatureChecked bool   `json:"signatureChecked"`
	SignatureValid   bool   `json:"signatureValid"`
	PlatformNote     string `json:"platformNote,omitempty"`
}

// VerifyDriverBinary validates canonical path, regular-file type, ownership,
// non-group/world-writable permissions, SHA-256 digest and (on macOS) code
// signature requirements before any helper process may be launched.
func VerifyDriverBinary(ctx context.Context, cfg DriverTrustConfig) (TrustReport, error) {
	rep := TrustReport{
		Profile:       cfg.Profile,
		RequestedPath: cfg.PinnedPath,
	}
	if cfg.Profile != "release" && cfg.Profile != "development" {
		return rep, fmt.Errorf("%w: invalid profile %q", ErrDriverTrustFailed, cfg.Profile)
	}
	if cfg.Profile == "release" {
		if cfg.SkipCodesign {
			return rep, fmt.Errorf("%w: release profile cannot skip codesign verification", ErrDriverTrustFailed)
		}
		if strings.TrimSpace(cfg.ExpectedSHA256) == "" {
			return rep, fmt.Errorf("%w: release profile requires pinned SHA-256", ErrDriverTrustFailed)
		}
	}
	if !filepath.IsAbs(cfg.PinnedPath) {
		return rep, fmt.Errorf("%w: pinned path must be absolute: %q", ErrDriverTrustFailed, cfg.PinnedPath)
	}

	linfo, err := os.Lstat(cfg.PinnedPath)
	if err != nil {
		return rep, fmt.Errorf("%w: stat %q: %v", ErrDriverTrustFailed, cfg.PinnedPath, err)
	}
	if linfo.Mode()&os.ModeSymlink != 0 && !cfg.AllowSymlink {
		return rep, fmt.Errorf("%w: symlink not allowed at pinned path %q", ErrDriverTrustFailed, cfg.PinnedPath)
	}

	canon, err := filepath.EvalSymlinks(cfg.PinnedPath)
	if err != nil {
		return rep, fmt.Errorf("%w: resolve canonical path %q: %v", ErrDriverTrustFailed, cfg.PinnedPath, err)
	}
	canon = filepath.Clean(canon)
	rep.CanonicalPath = canon

	info, err := os.Stat(canon)
	if err != nil {
		return rep, fmt.Errorf("%w: stat canonical %q: %v", ErrDriverTrustFailed, canon, err)
	}
	if !info.Mode().IsRegular() {
		return rep, fmt.Errorf("%w: target %q is not a regular file", ErrDriverTrustFailed, canon)
	}
	if info.Mode().Perm()&0o022 != 0 {
		return rep, fmt.Errorf("%w: target %q is group- or world-writable (%04o)", ErrDriverTrustFailed, canon, info.Mode().Perm())
	}
	if err := checkOwnership(info, cfg); err != nil {
		return rep, err
	}

	digest, err := hashFileSHA256(canon)
	if err != nil {
		return rep, fmt.Errorf("%w: hash %q: %v", ErrDriverTrustFailed, canon, err)
	}
	rep.SHA256 = digest
	if want := strings.ToLower(strings.TrimSpace(cfg.ExpectedSHA256)); want != "" {
		if subtle.ConstantTimeCompare([]byte(digest), []byte(want)) != 1 {
			return rep, fmt.Errorf("%w: SHA-256 mismatch (got %s, want %s)", ErrDriverTrustFailed, digest, want)
		}
	}

	if cfg.SkipCodesign {
		rep.PlatformNote = "codesign skipped in development config"
		return rep, nil
	}
	if err := verifyPlatformSignature(ctx, canon, cfg, &rep); err != nil {
		return rep, err
	}
	return rep, nil
}

// RejectEnvOverrides returns an error if base contains unsafe inherited
// overrides targeting driver loading, dynamic libraries, or proxies.
func RejectEnvOverrides(base []string) error {
	for _, kv := range base {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || v == "" {
			continue
		}
		if strings.HasPrefix(k, "CUA_DRIVER_") || strings.HasPrefix(k, "DYLD_") || strings.HasPrefix(k, "LD_PRELOAD") {
			return fmt.Errorf("%w: forbidden environment override %s", ErrDriverTrustFailed, k)
		}
	}
	return nil
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

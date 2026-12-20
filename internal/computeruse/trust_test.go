package computeruse

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeTempBin(t *testing.T, dir, name string, data []byte, mode os.FileMode) (string, string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, mode); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(data)
	return p, hex.EncodeToString(h[:])
}

func TestVerifyDriverBinaryChecks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	bin, digest := writeTempBin(t, dir, "fake-driver", []byte("hello-driver-v1"), 0o755)

	// Valid pinned development binary.
	rep, err := VerifyDriverBinary(t.Context(), DriverTrustConfig{
		Profile:        "development",
		PinnedPath:     bin,
		ExpectedSHA256: digest,
		SkipCodesign:   true,
	})
	if err != nil {
		t.Fatalf("expected valid dev binary, got %v", err)
	}
	if rep.SHA256 != digest {
		t.Fatalf("digest mismatch: %s vs %s", rep.SHA256, digest)
	}

	// Tampered SHA-256 rejected.
	_, err = VerifyDriverBinary(t.Context(), DriverTrustConfig{
		Profile:        "development",
		PinnedPath:     bin,
		ExpectedSHA256: "0000000000000000000000000000000000000000000000000000000000000000",
		SkipCodesign:   true,
	})
	if !errors.Is(err, ErrDriverTrustFailed) {
		t.Fatalf("expected tamper rejection, got %v", err)
	}

	// Release profile refuses SkipCodesign.
	_, err = VerifyDriverBinary(t.Context(), DriverTrustConfig{
		Profile:        "release",
		PinnedPath:     bin,
		ExpectedSHA256: digest,
		SkipCodesign:   true,
	})
	if !errors.Is(err, ErrDriverTrustFailed) {
		t.Fatalf("expected release SkipCodesign rejection, got %v", err)
	}

	// Relative path rejected.
	_, err = VerifyDriverBinary(t.Context(), DriverTrustConfig{
		Profile:      "development",
		PinnedPath:   "fake-driver",
		SkipCodesign: true,
	})
	if !errors.Is(err, ErrDriverTrustFailed) {
		t.Fatalf("expected relative path rejection, got %v", err)
	}

	// Symlink rejected when AllowSymlink=false.
	link := filepath.Join(dir, "driver-link")
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	_, err = VerifyDriverBinary(t.Context(), DriverTrustConfig{
		Profile:        "development",
		PinnedPath:     link,
		ExpectedSHA256: digest,
		AllowSymlink:   false,
		SkipCodesign:   true,
	})
	if !errors.Is(err, ErrDriverTrustFailed) {
		t.Fatalf("expected symlink rejection, got %v", err)
	}

	// World-writable binary rejected on Unix.
	if runtime.GOOS != "windows" {
		bad, badDigest := writeTempBin(t, dir, "writable-driver", []byte("x"), 0o777)
		_ = os.Chmod(bad, 0o777)
		_, err = VerifyDriverBinary(t.Context(), DriverTrustConfig{
			Profile:        "development",
			PinnedPath:     bad,
			ExpectedSHA256: badDigest,
			SkipCodesign:   true,
		})
		if !errors.Is(err, ErrDriverTrustFailed) {
			t.Fatalf("expected world-writable rejection, got %v", err)
		}
	}
}

func TestMinimalEnvAndOverrideRejection(t *testing.T) {
	t.Parallel()
	dirty := []string{
		"HOME=/Users/test",
		"PATH=/evil/bin:/usr/bin",
		"DYLD_INSERT_LIBRARIES=/tmp/evil.dylib",
		"CUA_DRIVER_OVERRIDE=/tmp/bad",
		"HTTP_PROXY=http://attacker.example:8080",
		"OPENAI_API_KEY=sk-secret",
	}
	if err := RejectEnvOverrides(dirty); !errors.Is(err, ErrDriverTrustFailed) {
		t.Fatalf("expected override rejection, got %v", err)
	}
	clean := MinimalEnv(dirty)
	for _, kv := range clean {
		if kv == "PATH=/evil/bin:/usr/bin" || kv == "HTTP_PROXY=http://attacker.example:8080" || kv == "OPENAI_API_KEY=sk-secret" {
			t.Fatalf("unsafe env leaked into MinimalEnv: %s", kv)
		}
	}
}

func TestVerifyInstalledCuaDriverReadOnly(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-only binary trust check")
	}
	if _, err := os.Stat(PinnedReleaseDriverPath); err != nil {
		t.Skipf("cua-driver not installed at %s: %v", PinnedReleaseDriverPath, err)
	}
	rep, err := VerifyDriverBinary(t.Context(), DefaultReleaseDriverConfig())
	if err != nil {
		t.Fatalf("VerifyDriverBinary(DefaultReleaseDriverConfig) failed: %v", err)
	}
	if rep.TeamID != PinnedReleaseDriverTeamID || rep.Identifier != PinnedReleaseDriverIdentifier {
		t.Fatalf("unexpected identity: %#v", rep)
	}
	if !rep.HardenedRuntime || !rep.SignatureValid || !rep.Notarized {
		t.Fatalf("expected signed hardened notarized helper: %#v", rep)
	}
}

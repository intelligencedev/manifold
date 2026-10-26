package filetool

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"manifold/internal/config"
	"manifold/internal/sandbox"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func verifyExpectedSHA256(expected string, data []byte) error {
	return verifyExpectedSHA256Digest(expected, sha256Hex(data))
}

func verifyExpectedSHA256Digest(expected, actual string) error {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return nil
	}
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size {
		return errors.New("expected_sha256 must be a 64-character hexadecimal SHA-256 digest")
	}
	if !strings.EqualFold(expected, actual) {
		return fmt.Errorf("file changed since it was read: expected sha256 %s, got %s", expected, actual)
	}
	return nil
}

func fileSHA256AndLineCount(path string) (string, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	hash := sha256.New()
	buf := make([]byte, 32*1024)
	var bytesRead int64
	var lineCount int
	var lastByte byte
	for {
		n, readErr := f.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, err := hash.Write(chunk); err != nil {
				return "", 0, err
			}
			lineCount += bytes.Count(chunk, []byte{'\n'})
			bytesRead += int64(n)
			lastByte = chunk[n-1]
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", 0, readErr
		}
	}
	if bytesRead > 0 && lastByte != '\n' {
		lineCount++
	}
	return hex.EncodeToString(hash.Sum(nil)), lineCount, nil
}

type rootGuard struct {
	roots []string
	// mode is the resolved launch sandbox mode for path resolution. Empty
	// resolves to enforced; off disables root confinement. It is set once at
	// registration from the process config and is immutable for the process.
	mode config.SandboxMode
}

func newRootGuard(roots []string) rootGuard {
	seen := make(map[string]struct{}, len(roots))
	cleaned := make([]string, 0, len(roots))
	for _, root := range roots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		abs, err := filepath.Abs(root)
		if err != nil {
			abs = filepath.Clean(root)
		}
		if _, ok := seen[abs]; ok {
			continue
		}
		seen[abs] = struct{}{}
		cleaned = append(cleaned, abs)
	}
	return rootGuard{roots: cleaned}
}

// pathMode returns the mode used for path resolution: the guard's recorded mode
// when set, otherwise the context restriction, otherwise enforced.
func (g rootGuard) pathMode(ctx context.Context) config.SandboxMode {
	return sandbox.EffectiveSandboxMode(ctx, g.mode)
}

func (g rootGuard) baseDir(ctx context.Context) (string, error) {
	base, ok := sandbox.BaseDirFromContext(ctx)
	if !ok || strings.TrimSpace(base) == "" {
		return "", errors.New("no project base directory in context; file tools must run inside a project")
	}
	absBase, err := filepath.Abs(base)
	if err != nil {
		return "", fmt.Errorf("resolve base directory: %w", err)
	}
	info, err := os.Stat(absBase)
	if err != nil {
		return "", fmt.Errorf("base directory unavailable: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("base directory is not a directory")
	}
	if len(g.roots) == 0 {
		return absBase, nil
	}
	for _, root := range g.roots {
		if isWithinRoot(root, absBase) {
			return absBase, nil
		}
	}
	// A mounted project is an arbitrary host folder outside the configured
	// workdir, so it can never match the static roots. The workspace manager
	// resolves and verifies the mount before authorizing it on the context;
	// honoring that keeps mounted projects usable without widening the
	// allow-list for base directories nobody validated.
	if root, ok := sandbox.AuthorizedRootFromContext(ctx); ok {
		if absRoot, rootErr := filepath.Abs(root); rootErr == nil && isWithinRoot(absRoot, absBase) {
			return absBase, nil
		}
	}
	return "", fmt.Errorf("base directory is outside allowed roots")
}

func isWithinRoot(root, candidate string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

func cleanInputPath(p string) string {
	p = strings.TrimSpace(p)
	for strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") {
		p = p[1:]
	}
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, ".\\")
	return p
}

// resolvePath resolves user-supplied tool path input against base for the
// effective sandbox mode carried on ctx or recorded on the guard. It returns a
// display path and the actual full filesystem path. Confined modes keep the
// historical sanitization and containment; off mode disables root confinement
// and accepts absolute and escaping paths, as the plan requires. Command
// policy and approval rules are unaffected by this path resolution.
func (g rootGuard) resolvePath(ctx context.Context, base, input string) (string, string, error) {
	if g.pathMode(ctx).PathConfinementEnabled() {
		// Preserve filetool's historical handling of leading separators;
		// other path consumers reject absolute confined paths directly.
		input = cleanInputPath(input)
	}
	resolved, err := sandbox.ResolveToolPath(ctx, g.pathMode(ctx), base, input, false)
	if err != nil {
		return "", "", err
	}
	if resolved.Full == filepath.Clean(base) {
		return "", "", errors.New("path resolves to workdir root")
	}
	return resolved.Display, resolved.Full, nil
}

func readLimitedAt(path string, offset int64, maxBytes int) ([]byte, bool, error) {
	if maxBytes <= 0 {
		return nil, false, fmt.Errorf("invalid max_bytes")
	}
	if offset < 0 {
		return nil, false, fmt.Errorf("invalid offset_bytes")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, false, err
	}
	limit := int64(maxBytes) + 1
	lr := &io.LimitedReader{R: f, N: limit}
	data, err := io.ReadAll(lr)
	if err != nil {
		return nil, false, err
	}
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	return data, truncated, nil
}

// alignUTF8Window moves a byte window read from the middle of a file onto
// UTF-8 rune boundaries: it skips leading continuation bytes (an offset that
// landed inside a rune) and, when more data follows, drops an incomplete rune
// at the end. It returns the number of leading bytes skipped and the aligned
// window. The adjustment only applies when it makes the window valid text, so
// binary data is returned byte for byte.
func alignUTF8Window(data []byte, moreFollows bool) (int, []byte) {
	lead := 0
	for lead < len(data) && lead < utf8.UTFMax-1 && !utf8.RuneStart(data[lead]) {
		lead++
	}
	end := len(data)
	if moreFollows {
		for i := 1; i < utf8.UTFMax && i <= end-lead; i++ {
			if utf8.RuneStart(data[end-i]) {
				if !utf8.FullRune(data[end-i : end]) {
					end -= i
				}
				break
			}
		}
	}
	if lead == 0 && end == len(data) {
		return 0, data
	}
	// An empty window would stall pagination, so keep the raw bytes instead.
	if aligned := data[lead:end]; len(aligned) > 0 && isText(aligned) {
		return lead, aligned
	}
	return 0, data
}

func isText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if !utf8.Valid(data) {
		return false
	}
	return bytes.IndexByte(data, 0) == -1
}

func encodeContent(data []byte) (string, string) {
	if isText(data) {
		return string(data), "utf-8"
	}
	return base64.StdEncoding.EncodeToString(data), "base64"
}

func decodeContent(content, encoding string) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "", "utf-8", "utf8", "text", "plain":
		return []byte(content), nil
	case "base64":
		data, err := base64.StdEncoding.DecodeString(content)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 content")
		}
		return data, nil
	default:
		return nil, fmt.Errorf("unsupported encoding %q", encoding)
	}
}

func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".manifold-write-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

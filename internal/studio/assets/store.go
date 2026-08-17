package assets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// headBytes is how much of a file is buffered to identify it. Enough for a
// RIFF/WAVE chunk walk past a LIST or bext chunk, which is the longest header
// this package has to reach through.
const headBytes = 64 * 1024

// ErrTooLarge reports a file above the configured cap.
var ErrTooLarge = errors.New("assets: file exceeds the maximum size")

// Stored describes a file after it has been written.
type Stored struct {
	SHA256 string
	Bytes  int64
	Probe  Probe
	// Path is absolute, inside the owning project's directory.
	Path string
	// Deduplicated reports that the bytes were already present, so nothing was
	// written. Callers surface this rather than hiding it: a user who imports
	// the same loop twice should see one asset, not a mysterious no-op.
	Deduplicated bool
}

// RootResolver returns the directory that holds one project's files. It is the
// projects service in production, and a temp dir in tests.
type RootResolver func(ctx context.Context, userID int64, projectID string) (string, error)

// Store writes content-addressed files beneath a project's directory.
type Store struct {
	root     RootResolver
	maxBytes int64
}

// NewStore builds a store. maxBytes of zero or less means unlimited, which is
// only appropriate in tests.
func NewStore(root RootResolver, maxBytes int64) *Store {
	return &Store{root: root, maxBytes: maxBytes}
}

// Dir returns the directory holding a project's assets, creating it.
func (s *Store) Dir(ctx context.Context, userID int64, projectID string) (string, error) {
	root, err := s.root(ctx, userID, projectID)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "studio", "assets")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("assets: create directory: %w", err)
	}
	return dir, nil
}

// Put streams a file into the store.
//
// This is the single finalize step that every ingestion path converges on —
// chunked upload, multipart, and host import all end here — so the size cap,
// the content sniff and the content addressing cannot be bypassed by choosing a
// different route in.
//
// The file is written to a temporary name first and renamed into place only
// once its hash is known, because the hash is the name. A crash mid-write
// therefore leaves a temp file rather than a corrupt asset that something later
// trusts by its address.
func (s *Store) Put(ctx context.Context, userID int64, projectID string, r io.Reader) (Stored, error) {
	dir, err := s.Dir(ctx, userID, projectID)
	if err != nil {
		return Stored{}, err
	}

	temp, err := os.CreateTemp(dir, ".incoming-*")
	if err != nil {
		return Stored{}, fmt.Errorf("assets: create temp file: %w", err)
	}
	tempPath := temp.Name()
	// Best-effort cleanup: on the success path the file has already been
	// renamed away and these are no-ops.
	defer func() {
		temp.Close()
		os.Remove(tempPath)
	}()

	if s.maxBytes > 0 {
		// One byte over the cap is enough to detect the overrun without
		// buffering the whole oversized file.
		r = io.LimitReader(r, s.maxBytes+1)
	}

	hasher := sha256.New()
	head := make([]byte, 0, headBytes)

	written := int64(0)
	buf := make([]byte, 32*1024)
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, err := temp.Write(chunk); err != nil {
				return Stored{}, fmt.Errorf("assets: write: %w", err)
			}
			hasher.Write(chunk)
			if len(head) < headBytes {
				room := headBytes - len(head)
				if room > len(chunk) {
					room = len(chunk)
				}
				head = append(head, chunk[:room]...)
			}
			written += int64(n)
			if s.maxBytes > 0 && written > s.maxBytes {
				return Stored{}, ErrTooLarge
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return Stored{}, fmt.Errorf("assets: read: %w", readErr)
		}
	}

	if written == 0 {
		return Stored{}, fmt.Errorf("assets: file is empty")
	}

	probe, err := Sniff(head)
	if err != nil {
		return Stored{}, err
	}

	if err := temp.Sync(); err != nil {
		return Stored{}, fmt.Errorf("assets: sync: %w", err)
	}
	if err := temp.Close(); err != nil {
		return Stored{}, fmt.Errorf("assets: close: %w", err)
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	final := filepath.Join(dir, sum+probe.Extension)

	if info, err := os.Stat(final); err == nil {
		// Identical bytes are already stored. Nothing to write.
		return Stored{
			SHA256: sum, Bytes: info.Size(), Probe: probe,
			Path: final, Deduplicated: true,
		}, nil
	}

	if err := os.Rename(tempPath, final); err != nil {
		return Stored{}, fmt.Errorf("assets: commit: %w", err)
	}

	return Stored{SHA256: sum, Bytes: written, Probe: probe, Path: final}, nil
}

// Open returns a readable handle to a stored file along with its size, for
// serving with Range support.
func (s *Store) Open(ctx context.Context, userID int64, projectID, sha, extension string) (*os.File, int64, error) {
	dir, err := s.Dir(ctx, userID, projectID)
	if err != nil {
		return nil, 0, err
	}
	// The name is built from a hash this package produced, never from client
	// input, so it cannot traverse. Validate anyway: the cost is nothing and
	// the failure mode is reading arbitrary files.
	if !isHexSHA(sha) {
		return nil, 0, fmt.Errorf("assets: invalid content hash")
	}
	path := filepath.Join(dir, sha+extension)

	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

// Remove deletes a stored file. It is safe to call for a file that is already
// gone, because asset rows and files can be removed independently.
func (s *Store) Remove(ctx context.Context, userID int64, projectID, sha, extension string) error {
	if !isHexSHA(sha) {
		return fmt.Errorf("assets: invalid content hash")
	}
	dir, err := s.Dir(ctx, userID, projectID)
	if err != nil {
		return err
	}
	err = os.Remove(filepath.Join(dir, sha+extension))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func isHexSHA(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

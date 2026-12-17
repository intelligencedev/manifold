package speechmodels

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const fakeRevision = "0123456789abcdef0123456789abcdef01234567"

type fakeHub struct {
	files    map[string][]byte // request path -> body
	status   atomic.Int32
	gate     chan struct{} // when set, the first file blocks after half its bytes
	started  chan struct{}
	requests atomic.Int32
	once     sync.Once
}

func (h *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.requests.Add(1)
	if code := h.status.Load(); code != 0 {
		w.WriteHeader(int(code))
		return
	}
	body, ok := h.files[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if h.gate != nil {
		half := len(body) / 2
		_, _ = w.Write(body[:half])
		w.(http.Flusher).Flush()
		h.once.Do(func() { close(h.started) })
		select {
		case <-h.gate:
		case <-r.Context().Done():
			return
		}
		body = body[half:]
	}
	_, _ = w.Write(body)
}

func synthetic(id string, contents map[string][]byte) Model {
	m := Model{ID: id, Name: "Synthetic " + id, Repo: "example/" + id, Revision: fakeRevision}
	for _, p := range []string{"onnx/encoder_model.onnx", "tokenizer.json"} {
		sum := sha256.Sum256(contents[p])
		m.Files = append(m.Files, File{Path: p, Size: int64(len(contents[p])), SHA256: hex.EncodeToString(sum[:])})
	}
	return m
}

func newFixture(t *testing.T, hub *fakeHub, opts Options, mutate ...func(map[string][]byte)) (*Manager, Model, map[string][]byte) {
	t.Helper()
	contents := map[string][]byte{
		"onnx/encoder_model.onnx": bytes.Repeat([]byte("enc"), 4096),
		"tokenizer.json":          []byte(`{"model":{"vocab":{"a":0}}}`),
	}
	model := synthetic("synthetic", contents)
	if hub.files == nil {
		hub.files = map[string][]byte{}
		for p, b := range contents {
			hub.files["/"+model.Repo+"/resolve/"+model.Revision+"/"+p] = b
		}
	}
	for _, change := range mutate {
		change(hub.files)
	}
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	opts.Source = srv.URL
	opts.Client = srv.Client()
	if opts.Models == nil {
		opts.Models = []Model{model}
	}
	m, err := New(filepath.Join(t.TempDir(), "speech"), opts)
	require.NoError(t, err)
	t.Cleanup(m.Close)
	return m, model, contents
}

// wait joins the current download without polling.
func wait(t *testing.T, m *Manager, id string) {
	t.Helper()
	_, err := m.Wait(t.Context(), id)
	require.NoError(t, err)
}

func TestCatalogIsPinnedAndComplete(t *testing.T) {
	t.Parallel()
	hexDigest := regexp.MustCompile(`^[0-9a-f]{64}$`)
	commit := regexp.MustCompile(`^[0-9a-f]{40}$`)
	seen := map[string]bool{}
	for _, m := range Catalog() {
		assert.False(t, seen[m.ID], m.ID)
		seen[m.ID] = true
		assert.Regexp(t, commit, m.Revision)
		assert.NotEmpty(t, m.Name)
		paths := map[string]bool{}
		for _, f := range m.Files {
			paths[f.Path] = true
			assert.Regexp(t, hexDigest, f.SHA256, f.Path)
			assert.Positive(t, f.Size, f.Path)
			assert.False(t, filepath.IsAbs(f.Path) || strings.Contains(f.Path, ".."), f.Path)
		}
		// moonshine.New reads exactly these four files.
		for _, need := range []string{"onnx/encoder_model.onnx", "onnx/decoder_model.onnx", "onnx/decoder_with_past_model.onnx", "tokenizer.json"} {
			assert.True(t, paths[need], "%s lacks %s", m.ID, need)
		}
	}
	assert.True(t, seen[DefaultModel])
}

func TestLookup(t *testing.T) {
	t.Parallel()
	m, ok := Lookup("")
	require.True(t, ok)
	assert.Equal(t, DefaultModel, m.ID)
	m, ok = Lookup(" moonshine-tiny ")
	require.True(t, ok)
	assert.Equal(t, "moonshine-tiny", m.ID)
	_, ok = Lookup("whisper")
	assert.False(t, ok)

	// Callers cannot change the catalog through a returned value.
	c := Catalog()
	c[0].Files[0].SHA256 = "tampered"
	assert.NotEqual(t, "tampered", Catalog()[0].Files[0].SHA256)
}

func TestModelURLAndSize(t *testing.T) {
	t.Parallel()
	m := Model{Repo: "org/repo", Revision: fakeRevision, Files: []File{{Path: "a", Size: 3}, {Path: "onnx/b", Size: 4}}}
	assert.Equal(t, int64(7), m.Size())
	assert.Equal(t, "https://huggingface.co/org/repo/resolve/"+fakeRevision+"/onnx/b", m.url("", m.Files[1]))
	assert.Equal(t, "http://mirror.test/org/repo/resolve/"+fakeRevision+"/a", m.url("http://mirror.test/", m.Files[0]))
}

func TestNewRejectsRelativeFolder(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{"", "relative/speech"} {
		_, err := New(dir, Options{})
		assert.ErrorIs(t, err, ErrStorage, dir)
	}
	m, err := New(t.TempDir()+"/x/../speech", Options{})
	require.NoError(t, err)
	assert.Equal(t, "speech", filepath.Base(m.Dir()))
	assert.NotEmpty(t, m.List())
}

func TestDownloadVerifiesAndInstalls(t *testing.T) {
	t.Parallel()
	hub := &fakeHub{}
	m, model, contents := newFixture(t, hub, Options{})

	s, err := m.Status(model.ID)
	require.NoError(t, err)
	assert.Equal(t, StateMissing, s.State)
	_, err = m.Path(model.ID)
	assert.ErrorIs(t, err, ErrNotInstalled)

	_, err = m.Start(model.ID)
	require.NoError(t, err)
	wait(t, m, model.ID)

	s, err = m.Status(model.ID)
	require.NoError(t, err)
	assert.Equal(t, Status{ID: model.ID, Name: model.Name, State: StateReady, Received: model.Size(), Total: model.Size()}, s)
	dir, err := m.Path(model.ID)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(m.Dir(), "synthetic-01234567"), dir)
	for p, want := range contents {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	_, err = os.Stat(dir + ".partial")
	assert.ErrorIs(t, err, os.ErrNotExist)

	// A ready model is not downloaded again.
	before := hub.requests.Load()
	s, err = m.Start(model.ID)
	require.NoError(t, err)
	assert.Equal(t, StateReady, s.State)
	assert.Equal(t, before, hub.requests.Load())
}

func TestDownloadFailuresLeaveNothingBehind(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		hub   func(paths map[string][]byte)
		code  int
		error string
	}{
		{name: "server error", code: http.StatusBadGateway, error: errNetwork.Error()},
		{name: "corrupted file", hub: func(files map[string][]byte) {
			for p, b := range files {
				files[p] = bytes.ToUpper(b)
			}
		}, error: errChecksum.Error()},
		{name: "oversized file", hub: func(files map[string][]byte) {
			for p, b := range files {
				files[p] = append(b, 'x')
			}
		}, error: errChecksum.Error()},
		{name: "truncated file", hub: func(files map[string][]byte) {
			for p, b := range files {
				files[p] = b[:len(b)-1]
			}
		}, error: errChecksum.Error()},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			hub := &fakeHub{}
			hub.status.Store(int32(tc.code))
			var mutate []func(map[string][]byte)
			if tc.hub != nil {
				mutate = append(mutate, tc.hub)
			}
			m, model, _ := newFixture(t, hub, Options{}, mutate...)
			_, err := m.Start(model.ID)
			require.NoError(t, err)
			wait(t, m, model.ID)
			s, err := m.Status(model.ID)
			require.NoError(t, err)
			assert.Equal(t, StateError, s.State)
			assert.Equal(t, tc.error, s.Error)
			_, err = m.Path(model.ID)
			assert.ErrorIs(t, err, ErrNotInstalled)
			entries, err := os.ReadDir(m.Dir())
			require.NoError(t, err)
			assert.Empty(t, entries, "partial files must be removed")
		})
	}
}

func TestRetryAfterFailure(t *testing.T) {
	t.Parallel()
	hub := &fakeHub{}
	hub.status.Store(http.StatusServiceUnavailable)
	m, model, _ := newFixture(t, hub, Options{})
	_, err := m.Start(model.ID)
	require.NoError(t, err)
	wait(t, m, model.ID)
	hub.status.Store(0)
	_, err = m.Start(model.ID)
	require.NoError(t, err)
	wait(t, m, model.ID)
	s, _ := m.Status(model.ID)
	assert.Equal(t, StateReady, s.State)
	assert.Empty(t, s.Error)
}

func TestProgressAndCancel(t *testing.T) {
	t.Parallel()
	hub := &fakeHub{gate: make(chan struct{}), started: make(chan struct{})}
	defer close(hub.gate)
	m, model, _ := newFixture(t, hub, Options{})
	_, err := m.Start(model.ID)
	require.NoError(t, err)
	<-hub.started

	// Waiting respects the caller's deadline.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = m.Wait(ctx, model.ID)
	assert.ErrorIs(t, err, context.Canceled)

	// A second start joins the running download.
	s, err := m.Start(model.ID)
	require.NoError(t, err)
	assert.Equal(t, StateDownloading, s.State)
	assert.Equal(t, model.Size(), s.Total)
	assert.LessOrEqual(t, s.Received, s.Total)
	_, err = m.Path(model.ID)
	assert.ErrorIs(t, err, ErrNotInstalled)

	s, err = m.Cancel(model.ID)
	require.NoError(t, err)
	assert.Equal(t, StateMissing, s.State)
	assert.Empty(t, s.Error, "a requested cancel is not a failure")
	entries, err := os.ReadDir(m.Dir())
	require.NoError(t, err)
	assert.Empty(t, entries)
	assert.Equal(t, int32(1), hub.requests.Load())
}

func TestProgressCountsReceivedBytes(t *testing.T) {
	t.Parallel()
	hub := &fakeHub{gate: make(chan struct{}), started: make(chan struct{})}
	m, model, contents := newFixture(t, hub, Options{})
	_, err := m.Start(model.ID)
	require.NoError(t, err)
	<-hub.started
	first := int64(len(contents[model.Files[0].Path]) / 2)
	// The handler flushed half the first file; progress reaches it once the
	// client reads it. Bound the wait by the download itself, not by time.
	for {
		s, _ := m.Status(model.ID)
		require.Equal(t, StateDownloading, s.State)
		if s.Received >= first {
			assert.Less(t, s.Received, s.Total)
			break
		}
		<-mustYield()
	}
	close(hub.gate)
	wait(t, m, model.ID)
	s, _ := m.Status(model.ID)
	assert.Equal(t, StateReady, s.State)
}

// mustYield returns a closed channel after letting other goroutines run.
func mustYield() <-chan struct{} {
	ch := make(chan struct{})
	go close(ch)
	return ch
}

func TestRemoveDeletesInstall(t *testing.T) {
	t.Parallel()
	m, model, _ := newFixture(t, &fakeHub{}, Options{})
	_, err := m.Start(model.ID)
	require.NoError(t, err)
	wait(t, m, model.ID)
	dir, err := m.Path(model.ID)
	require.NoError(t, err)
	s, err := m.Remove(model.ID)
	require.NoError(t, err)
	assert.Equal(t, StateMissing, s.State)
	_, err = os.Stat(dir)
	assert.ErrorIs(t, err, os.ErrNotExist)
	// Removing a missing model succeeds.
	_, err = m.Remove(model.ID)
	assert.NoError(t, err)
}

func TestTamperedInstallIsNotReady(t *testing.T) {
	t.Parallel()
	tests := map[string]func(dir string){
		"resized file":   func(dir string) { _ = os.WriteFile(filepath.Join(dir, "tokenizer.json"), []byte("{}"), 0o600) },
		"missing file":   func(dir string) { _ = os.Remove(filepath.Join(dir, "onnx", "encoder_model.onnx")) },
		"other revision": func(dir string) { _ = os.WriteFile(filepath.Join(dir, readyMarker), []byte("old"), 0o600) },
		"no marker":      func(dir string) { _ = os.Remove(filepath.Join(dir, readyMarker)) },
	}
	for name, tamper := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m, model, _ := newFixture(t, &fakeHub{}, Options{})
			_, err := m.Start(model.ID)
			require.NoError(t, err)
			wait(t, m, model.ID)
			dir, err := m.Path(model.ID)
			require.NoError(t, err)
			tamper(dir)
			_, err = m.Path(model.ID)
			assert.ErrorIs(t, err, ErrNotInstalled)
		})
	}
}

func TestSymlinkedInstallIsNotReady(t *testing.T) {
	t.Parallel()
	m, model, _ := newFixture(t, &fakeHub{}, Options{})
	_, err := m.Start(model.ID)
	require.NoError(t, err)
	wait(t, m, model.ID)
	dir, _ := m.Path(model.ID)
	moved := filepath.Join(t.TempDir(), "elsewhere")
	require.NoError(t, os.Rename(dir, moved))
	if err := os.Symlink(moved, dir); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	_, err = m.Path(model.ID)
	assert.ErrorIs(t, err, ErrNotInstalled)
}

func TestStartChecksFreeSpace(t *testing.T) {
	t.Parallel()
	t.Run("too little", func(t *testing.T) {
		t.Parallel()
		m, model, _ := newFixture(t, &fakeHub{}, Options{FreeBytes: func(string) (uint64, error) { return spaceMargin, nil }})
		_, err := m.Start(model.ID)
		assert.ErrorIs(t, err, ErrNoSpace)
		assert.Contains(t, err.Error(), "MB")
		s, _ := m.Status(model.ID)
		assert.Equal(t, StateMissing, s.State)
	})
	t.Run("unknown", func(t *testing.T) {
		t.Parallel()
		m, model, _ := newFixture(t, &fakeHub{}, Options{FreeBytes: func(string) (uint64, error) { return 0, errors.New("statfs") }})
		_, err := m.Start(model.ID)
		assert.ErrorIs(t, err, ErrStorage)
	})
	t.Run("enough", func(t *testing.T) {
		t.Parallel()
		var asked string
		m, model, _ := newFixture(t, &fakeHub{}, Options{FreeBytes: func(p string) (uint64, error) { asked = p; return 1 << 40, nil }})
		_, err := m.Start(model.ID)
		require.NoError(t, err)
		wait(t, m, model.ID)
		assert.Equal(t, m.Dir(), asked)
	})
}

func TestStorageFailure(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	blocker := filepath.Join(parent, "speech")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	m, err := New(blocker, Options{Models: []Model{synthetic("x", map[string][]byte{})}})
	require.NoError(t, err)
	_, err = m.Start("x")
	assert.ErrorIs(t, err, ErrStorage)
}

func TestCloseCancelsAndRefusesStarts(t *testing.T) {
	t.Parallel()
	hub := &fakeHub{gate: make(chan struct{}), started: make(chan struct{})}
	defer close(hub.gate)
	m, model, _ := newFixture(t, hub, Options{})
	_, err := m.Start(model.ID)
	require.NoError(t, err)
	<-hub.started
	m.Close()
	s, _ := m.Status(model.ID)
	assert.Equal(t, StateMissing, s.State)
	_, err = m.Start(model.ID)
	assert.ErrorIs(t, err, ErrClosed)
	s, err = m.Wait(t.Context(), model.ID)
	require.NoError(t, err, "no download remains to wait for")
	assert.Equal(t, StateMissing, s.State)
	m.Close() // idempotent
}

func TestUnknownModel(t *testing.T) {
	t.Parallel()
	m, _, _ := newFixture(t, &fakeHub{}, Options{})
	_, err := m.Status("missing")
	assert.ErrorIs(t, err, ErrUnknownModel)
	_, err = m.Start("missing")
	assert.ErrorIs(t, err, ErrUnknownModel)
	_, err = m.Cancel("missing")
	assert.ErrorIs(t, err, ErrUnknownModel)
	_, err = m.Remove("missing")
	assert.ErrorIs(t, err, ErrUnknownModel)
	_, err = m.Path("missing")
	assert.ErrorIs(t, err, ErrUnknownModel)
	_, err = m.Wait(t.Context(), "missing")
	assert.ErrorIs(t, err, ErrUnknownModel)
	// The production default is not in this manager's catalog.
	_, err = m.Path("")
	assert.ErrorIs(t, err, ErrUnknownModel)
}

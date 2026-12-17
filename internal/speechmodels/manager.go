package speechmodels

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// State is the install state of one model.
type State string

const (
	StateMissing     State = "missing"
	StateDownloading State = "downloading"
	StateReady       State = "ready"
	StateError       State = "error"
)

// Status reports one model for Settings. Error is safe to show to the user.
type Status struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	State    State  `json:"state"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
	Error    string `json:"error,omitempty"`
}

var (
	ErrUnknownModel = errors.New("Unknown speech model.")
	ErrNotInstalled = errors.New("The speech model is not downloaded.")
	ErrClosed       = errors.New("Speech model storage is closed.")
	ErrStorage      = errors.New("Cannot write the speech model to the profile folder. Check disk space and permissions.")
	ErrNoSpace      = errors.New("Not enough free disk space for this speech model.")

	errNetwork  = errors.New("Download failed. Check the internet connection and retry.")
	errChecksum = errors.New("A downloaded file did not match its checksum. Retry the download.")
)

const (
	readyMarker = ".manifold-model"
	// spaceMargin keeps the volume usable after a download fills it.
	spaceMargin = 256 << 20
	// installTimeout bounds one whole download on a slow connection.
	installTimeout = 2 * time.Hour
)

// Options configures a Manager. Zero values select production behavior.
type Options struct {
	// Client performs downloads. It must follow redirects to the publisher CDN.
	Client *http.Client
	// Source replaces https://huggingface.co, for isolated tests.
	Source string
	// FreeBytes reports free space on the volume holding a path.
	FreeBytes func(path string) (uint64, error)
	// Models replaces the catalog, for isolated tests.
	Models []Model
}

// Manager owns every model folder below dir. At most one download per model
// runs at a time, and Close cancels and joins all of them.
type Manager struct {
	dir  string
	opts Options

	mu     sync.Mutex
	jobs   map[string]*job
	closed bool
}

type job struct {
	done     chan struct{}
	cancel   context.CancelFunc
	received atomic.Int64
	err      error // published by closing done
}

func (j *job) Write(b []byte) (int, error) {
	j.received.Add(int64(len(b)))
	return len(b), nil
}

func (j *job) finished() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

// New returns a manager for models stored below dir, which must be absolute.
func New(dir string, opts Options) (*Manager, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil, ErrStorage
	}
	if opts.Client == nil {
		opts.Client = &http.Client{}
	}
	if opts.Models == nil {
		opts.Models = Catalog()
	}
	return &Manager{dir: filepath.Clean(dir), opts: opts, jobs: map[string]*job{}}, nil
}

func (m *Manager) lookup(id string) (Model, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		id = DefaultModel
	}
	for _, model := range m.opts.Models {
		if model.ID == id {
			return model, true
		}
	}
	return Model{}, false
}

// Dir is the folder that holds every managed model.
func (m *Manager) Dir() string { return m.dir }

// Path returns the folder of a verified install of the model.
func (m *Manager) Path(id string) (string, error) {
	model, ok := m.lookup(id)
	if !ok {
		return "", ErrUnknownModel
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if j := m.jobs[model.ID]; j != nil && !j.finished() {
		return "", ErrNotInstalled
	}
	if !m.installed(model) {
		return "", ErrNotInstalled
	}
	return filepath.Join(m.dir, model.folder()), nil
}

// List reports every catalog model.
func (m *Manager) List() []Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Status, 0, len(m.opts.Models))
	for _, model := range m.opts.Models {
		out = append(out, m.statusLocked(model))
	}
	return out
}

// Status reports one model.
func (m *Manager) Status(id string) (Status, error) {
	model, ok := m.lookup(id)
	if !ok {
		return Status{}, ErrUnknownModel
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked(model), nil
}

func (m *Manager) statusLocked(model Model) Status {
	s := Status{ID: model.ID, Name: model.Name, State: StateMissing, Total: model.Size()}
	if j := m.jobs[model.ID]; j != nil {
		if !j.finished() {
			s.State = StateDownloading
			s.Received = min(j.received.Load(), s.Total)
			return s
		}
		if j.err != nil {
			s.State = StateError
			s.Error = j.err.Error()
			return s
		}
	}
	if m.installed(model) {
		s.State = StateReady
		s.Received = s.Total
	}
	return s
}

// Start begins downloading a model in the background. Starting a model that
// is ready or already downloading only reports its status.
func (m *Manager) Start(id string) (Status, error) {
	model, ok := m.lookup(id)
	if !ok {
		return Status{}, ErrUnknownModel
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Status{}, ErrClosed
	}
	if j := m.jobs[model.ID]; j != nil && !j.finished() || m.installed(model) {
		return m.statusLocked(model), nil
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return Status{}, ErrStorage
	}
	if m.opts.FreeBytes != nil {
		free, err := m.opts.FreeBytes(m.dir)
		if err != nil {
			return Status{}, ErrStorage
		}
		if free < uint64(model.Size())+spaceMargin {
			return Status{}, fmt.Errorf("%w It needs about %d MB.", ErrNoSpace, (model.Size()+spaceMargin)>>20)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), installTimeout)
	j := &job{done: make(chan struct{}), cancel: cancel}
	m.jobs[model.ID] = j
	go func() {
		defer close(j.done)
		defer cancel()
		j.err = m.install(ctx, model, j)
	}()
	return m.statusLocked(model), nil
}

// Wait blocks until the model's current download, if any, ends or ctx is
// done, then reports the model.
func (m *Manager) Wait(ctx context.Context, id string) (Status, error) {
	model, ok := m.lookup(id)
	if !ok {
		return Status{}, ErrUnknownModel
	}
	m.mu.Lock()
	j := m.jobs[model.ID]
	m.mu.Unlock()
	if j != nil {
		select {
		case <-j.done:
		case <-ctx.Done():
			return Status{}, ctx.Err()
		}
	}
	return m.Status(model.ID)
}

// Cancel stops a running download and discards its partial files.
func (m *Manager) Cancel(id string) (Status, error) {
	model, ok := m.lookup(id)
	if !ok {
		return Status{}, ErrUnknownModel
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked(model.ID)
	return m.statusLocked(model), nil
}

// Remove cancels any download and deletes the model's files.
func (m *Manager) Remove(id string) (Status, error) {
	model, ok := m.lookup(id)
	if !ok {
		return Status{}, ErrUnknownModel
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked(model.ID)
	final := filepath.Join(m.dir, model.folder())
	if err := errors.Join(os.RemoveAll(final), os.RemoveAll(final+".partial")); err != nil {
		return m.statusLocked(model), ErrStorage
	}
	return m.statusLocked(model), nil
}

// Close cancels and joins every download. Later starts fail with ErrClosed.
func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for id := range m.jobs {
		m.stopLocked(id)
	}
}

// The download goroutine never takes m.mu, so waiting here cannot deadlock.
func (m *Manager) stopLocked(id string) {
	if j := m.jobs[id]; j != nil {
		j.cancel()
		<-j.done
		delete(m.jobs, id)
	}
}

func (m *Manager) installed(model Model) bool {
	dir := filepath.Join(m.dir, model.folder())
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer root.Close()
	if marker, err := root.ReadFile(readyMarker); err != nil || string(marker) != model.Revision {
		return false
	}
	for _, f := range model.Files {
		st, err := root.Lstat(f.Path)
		if err != nil || !st.Mode().IsRegular() || st.Size() != f.Size {
			return false
		}
	}
	return true
}

// install downloads into a sibling partial folder and renames it into place
// only after every file matched its size and digest.
func (m *Manager) install(ctx context.Context, model Model, j *job) (err error) {
	final := filepath.Join(m.dir, model.folder())
	partial := final + ".partial"
	defer func() {
		if err != nil {
			_ = os.RemoveAll(partial)
			if ctx.Err() != nil && !errors.Is(err, errChecksum) && !errors.Is(err, ErrStorage) {
				err = errNetwork
			}
		}
	}()
	if os.RemoveAll(partial) != nil || os.Mkdir(partial, 0o700) != nil {
		return ErrStorage
	}
	root, err := os.OpenRoot(partial)
	if err != nil {
		return ErrStorage
	}
	defer root.Close()
	for _, f := range model.Files {
		if err := m.fetch(ctx, root, model, f, j); err != nil {
			return err
		}
	}
	if err := root.WriteFile(readyMarker, []byte(model.Revision), 0o600); err != nil {
		return ErrStorage
	}
	if os.RemoveAll(final) != nil || os.Rename(partial, final) != nil {
		return ErrStorage
	}
	return nil
}

func (m *Manager) fetch(ctx context.Context, root *os.Root, model Model, f File, j *job) error {
	if dir := path.Dir(f.Path); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return ErrStorage
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, model.url(m.opts.Source, f), nil)
	if err != nil {
		return errNetwork
	}
	resp, err := m.opts.Client.Do(req)
	if err != nil {
		return errNetwork
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errNetwork
	}
	out, err := root.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return ErrStorage
	}
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, hash, j), io.LimitReader(resp.Body, f.Size+1))
	closeErr := out.Close()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case copyErr != nil:
		var pathErr *os.PathError
		if errors.As(copyErr, &pathErr) {
			return ErrStorage
		}
		return errNetwork
	case closeErr != nil:
		return ErrStorage
	case n != f.Size || hex.EncodeToString(hash.Sum(nil)) != f.SHA256:
		return errChecksum
	}
	return nil
}

package agentd

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"manifold/internal/config"
	"manifold/internal/persistence/databases"
	"manifold/internal/persistence/sqlite"
)

func TestPulseImmediateClose(t *testing.T) {
	a := &app{cfg: &config.Config{}}
	runtime := newPulseRuntime(a, databases.NewMemoryPulseStore())
	for range 10 {
		require.NoError(t, runtime.Start(t.Context()))
		require.NoError(t, runtime.Close())
	}
}

func TestShutdownCancelsStreamAndJoinsDiagnostics(t *testing.T) {
	t.Parallel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	cleanup := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	var flushes atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(stopped)
	})
	server := &Server{
		httpServer:   &http.Server{Handler: handler},
		listener:     l,
		baseURL:      "http://" + l.Addr().String(),
		cancel:       cancel,
		serveStopped: make(chan struct{}),
		done:         make(chan error, 1),
		stopDiagnostics: func(context.Context) error {
			flushes.Add(1)
			close(cleanup)
			<-release
			return nil
		},
	}
	server.serve(ctx)
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(server.URL())
	require.NoError(t, err)
	defer resp.Body.Close()
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("stream outlived parent")
	}
	select {
	case <-cleanup:
	case <-time.After(time.Second):
		t.Fatal("no cleanup")
	}
	select {
	case <-server.Done():
		t.Fatal("Done signalled before flush")
	default:
	}
	wait, cancelWait := context.WithCancel(t.Context())
	cancelWait()
	require.ErrorIs(t, server.Shutdown(wait), context.Canceled)
	unblock()
	select {
	case err := <-server.Done():
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("shutdown not joined")
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := server.Shutdown(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	require.Equal(t, int32(1), flushes.Load())
}

func TestShutdownReportsDiagnosticsFailure(t *testing.T) {
	expected := errors.New("flush")
	s := &Server{stopDiagnostics: func(context.Context) error { return expected }}
	require.ErrorIs(t, s.Shutdown(t.Context()), expected)
	require.ErrorIs(t, s.Shutdown(t.Context()), expected)
}

func TestShutdownJoinsHijackedHandlerBeforeCleanup(t *testing.T) {
	t.Parallel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	flushed := make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		close(entered)
		<-release
	})
	s := &Server{
		httpServer: &http.Server{Handler: handler},
		listener:   l, cancel: cancel, serveStopped: make(chan struct{}), done: make(chan error, 1),
		stopDiagnostics: func(context.Context) error { close(flushed); return nil },
	}
	s.serve(ctx)
	client, err := net.DialTimeout("tcp", l.Addr().String(), time.Second)
	require.NoError(t, err)
	defer client.Close()
	require.NoError(t, (&http.Request{Method: "GET", Host: "localhost", URL: &url.URL{Path: "/"}}).Write(client))
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("handler not started")
	}
	wait, stop := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer stop()
	err = s.Shutdown(wait)
	close(release)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NoError(t, s.Shutdown(t.Context()))
	<-flushed
}

func TestCloseJoinsJanitors(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	a := &app{stopRuntime: cancel}
	var joined atomic.Bool
	a.janitors.Go(func() { <-ctx.Done(); joined.Store(true) })
	a.close()
	require.True(t, joined.Load())
}

func TestShutdownWaitsForLastSQLiteConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		db, err := sqlite.Open(ctx, sqlite.Config{Path: ":memory:"})
		require.NoError(t, err)
		held, err := db.Conn(ctx)
		require.NoError(t, err)
		defer held.Close()
		s := &Server{app: &app{mgr: &databases.Manager{SQLite: db}}}
		done := make(chan error, 1)
		go func() { done <- s.Shutdown(ctx) }()
		synctest.Wait()
		require.Error(t, db.PingContext(ctx))
		select {
		case <-done:
			t.Fatal("shutdown released a profile still owned by a connection")
		default:
		}
		require.NoError(t, held.Close())
		require.NoError(t, <-done)
		require.Zero(t, db.Stats().OpenConnections)
	})
}

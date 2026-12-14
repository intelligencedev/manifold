package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"manifold/internal/desktopauth"
)

func TestProjectMountsSelectAndMountProject(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/projects/mount" || request.Header.Get(desktopauth.HeaderName) != "secret" {
			http.Error(response, "unexpected request", http.StatusBadRequest)
			return
		}
		var payload map[string]string
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["rootPath"] != "/tmp/code" || payload["name"] != "code" {
			t.Fatalf("payload = %#v", payload)
		}
		_ = json.NewEncoder(response).Encode(MountedProject{ID: "project-1", Name: "code", Mounted: true})
	}))
	defer server.Close()

	mounts, err := NewProjectMounts(nil, nil, server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	mounts.selectDirectory = func() (string, error) { return "/tmp/code", nil }
	var emittedProject MountedProject
	mounts.emit = func(eventName string, data ...any) bool {
		if eventName != "manifold:project-mounted" || len(data) != 1 {
			t.Fatalf("event = %q, %#v", eventName, data)
		}
		emittedProject = data[0].(MountedProject)
		return false
	}
	project, err := mounts.SelectAndMountProject(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if project.ID != "project-1" || project.Name != "code" {
		t.Fatalf("project = %#v", project)
	}
	if emittedProject.ID != project.ID {
		t.Fatalf("emitted project = %#v", emittedProject)
	}
}

func TestProjectMountsCancel(t *testing.T) {
	t.Parallel()
	mounts, err := NewProjectMounts(nil, nil, "http://127.0.0.1:32180", "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.selectDirectory = func() (string, error) { return "", nil }
	mounts.emit = func(string, ...any) bool {
		t.Error("cancelled mounts must not emit an event")
		return false
	}
	project, err := mounts.SelectAndMountProject(t.Context())
	if err != nil || project != nil {
		t.Fatalf("SelectAndMountProject() = %#v, %v", project, err)
	}
}

func TestProjectMountsMountDropped(t *testing.T) {
	t.Parallel()
	hostRoot := t.TempDir()
	resolvedRoot, err := filepath.EvalSymlinks(hostRoot)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/api/projects/mount" {
			http.Error(response, "unexpected request", http.StatusBadRequest)
			return
		}
		var payload map[string]string
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if payload["rootPath"] != resolvedRoot || payload["name"] != filepath.Base(resolvedRoot) {
			t.Fatalf("payload = %#v", payload)
		}
		_ = json.NewEncoder(response).Encode(MountedProject{ID: "project-drop", Name: filepath.Base(resolvedRoot), Mounted: true})
	}))
	defer server.Close()

	mounts, err := NewProjectMounts(nil, nil, server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	drops := recordDrops(mounts)
	mounts.mountDropped(t.Context(), []string{hostRoot})
	require.Len(t, *drops, 2)
	require.Equal(t, ProjectDrop{Pending: true}, (*drops)[0])
	require.Empty(t, (*drops)[1].Error)
	require.False(t, (*drops)[1].Pending)
	require.Equal(t, "project-drop", (*drops)[1].Project.ID)
}

func recordDrops(mounts *ProjectMounts) *[]ProjectDrop {
	var drops []ProjectDrop
	mounts.emit = func(eventName string, data ...any) bool {
		if eventName == projectDropEvent {
			drops = append(drops, data[0].(ProjectDrop))
		}
		return false
	}
	return &drops
}

func TestProjectMountsMountDroppedRefusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		paths []string
		busy  bool
		want  ProjectDrop
	}{
		{name: "nothing", want: ProjectDrop{Error: "Drop one folder at a time."}},
		{name: "several", paths: []string{"/a", "/b"}, want: ProjectDrop{Error: "Drop one folder at a time."}},
		{name: "busy", paths: []string{"/a"}, busy: true, want: ProjectDrop{
			Pending: true, Error: "Wait for the current folder to finish mounting.",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			mounts, err := NewProjectMounts(nil, nil, "http://127.0.0.1:32180", "")
			require.NoError(t, err)
			if tt.busy {
				mounts.dropping.Lock()
				defer mounts.dropping.Unlock()
			}
			drops := recordDrops(mounts)
			mounts.mountDropped(t.Context(), tt.paths)
			require.Equal(t, []ProjectDrop{tt.want}, *drops)
		})
	}
}

func TestProjectMountsMountDroppedRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	mounts, err := NewProjectMounts(nil, nil, "http://127.0.0.1:32180", "")
	if err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(filePath, []byte("notes"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		path string
	}{
		{name: "empty", path: ""},
		{name: "relative", path: "relative/folder"},
		{name: "missing", path: filepath.Join(t.TempDir(), "missing")},
		{name: "file", path: filePath},
		{name: "oversized", path: "/" + strings.Repeat("a", 4097)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			drops := recordDrops(mounts)
			mounts.mountDropped(t.Context(), []string{test.path})
			require.Len(t, *drops, 2)
			require.NotEmpty(t, (*drops)[1].Error)
			require.Nil(t, (*drops)[1].Project)
		})
	}
}

func TestProjectMountsUnmountProject(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodDelete || request.URL.Path != "/api/projects/project-1/mount" {
			http.Error(response, "unexpected request", http.StatusBadRequest)
			return
		}
		if request.Header.Get(desktopauth.HeaderName) != "secret" {
			http.Error(response, "missing desktop token", http.StatusUnauthorized)
			return
		}
		response.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	mounts, err := NewProjectMounts(nil, nil, server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	mounts.confirmUnmount = func(_ context.Context, projectName string) bool {
		if projectName != "Code" {
			t.Fatalf("project name = %q", projectName)
		}
		return true
	}

	unmounted, err := mounts.UnmountProject(t.Context(), "project-1", "Code")
	if err != nil {
		t.Fatal(err)
	}
	if !unmounted {
		t.Fatal("UnmountProject() = false, want true")
	}
}

func TestProjectMountsUnmountProjectCancel(t *testing.T) {
	t.Parallel()
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests++
	}))
	defer server.Close()

	mounts, err := NewProjectMounts(nil, nil, server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.confirmUnmount = func(context.Context, string) bool { return false }

	unmounted, err := mounts.UnmountProject(t.Context(), "project-1", "Code")
	if err != nil {
		t.Fatal(err)
	}
	if unmounted {
		t.Fatal("UnmountProject() = true after cancellation")
	}
	if requests != 0 {
		t.Fatalf("backend requests = %d, want 0", requests)
	}
}

func TestProjectMountsUnmountProjectRejectsInvalidID(t *testing.T) {
	t.Parallel()
	mounts, err := NewProjectMounts(nil, nil, "http://127.0.0.1:32180", "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.confirmUnmount = func(context.Context, string) bool {
		t.Fatal("invalid project IDs must be rejected before confirmation")
		return false
	}

	if _, err := mounts.UnmountProject(t.Context(), "../host-folder", "Code"); err == nil {
		t.Fatal("UnmountProject() should reject an invalid project ID")
	}
}

func TestPrivateMountRejectsRedirectAndUntrustedTargets(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{"https://example.test", "http://localhost:2345", "http://user@127.0.0.1:8888", "http://127.0.0.1:123/a", "http://127.0.0.1:70000"} {
		_, err := NewProjectMounts(nil, nil, backend, "secret")
		require.Error(t, err, backend)
	}
	received := make(chan struct{}, 1)
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer other.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	p, err := NewProjectMounts(nil, nil, server.URL, "secret")
	require.NoError(t, err)
	_, err = p.mountProject(t.Context(), t.TempDir())
	require.Error(t, err)
	require.Empty(t, received)
}

func TestRevokedServicesNoLongerExposeCredentials(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("mount received after stop") }))
	defer server.Close()
	stopped := make(chan struct{})
	streams, err := NewStreams(stopped, server.URL, "secret")
	require.NoError(t, err)
	mounts, err := NewProjectMounts(nil, stopped, server.URL, "secret")
	require.NoError(t, err)
	close(stopped)
	require.Nil(t, streams.GetConfig())
	_, err = mounts.mountProject(t.Context(), t.TempDir())
	require.ErrorContains(t, err, "stopping")
}

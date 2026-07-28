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

	mounts, err := NewProjectMounts(server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	mounts.selectDirectory = func(context.Context) (string, error) { return "/tmp/code", nil }
	var emittedProject MountedProject
	mounts.emitEvent = func(_ context.Context, eventName string, data ...interface{}) {
		if eventName != "manifold:project-mounted" || len(data) != 1 {
			t.Fatalf("event = %q, %#v", eventName, data)
		}
		emittedProject = data[0].(MountedProject)
	}
	mounts.Startup(context.Background())
	project, err := mounts.SelectAndMountProject()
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
	mounts, err := NewProjectMounts("http://127.0.0.1:32180", "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.selectDirectory = func(context.Context) (string, error) { return "", nil }
	mounts.emitEvent = func(context.Context, string, ...interface{}) {
		t.Fatal("cancelled mounts must not emit an event")
	}
	mounts.Startup(context.Background())
	project, err := mounts.SelectAndMountProject()
	if err != nil || project != nil {
		t.Fatalf("SelectAndMountProject() = %#v, %v", project, err)
	}
}

func TestProjectMountsMountDroppedProject(t *testing.T) {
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

	mounts, err := NewProjectMounts(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.emitEvent = func(context.Context, string, ...interface{}) {}
	mounts.Startup(context.Background())
	project, err := mounts.MountDroppedProject(hostRoot)
	if err != nil {
		t.Fatal(err)
	}
	if project.ID != "project-drop" || !project.Mounted {
		t.Fatalf("MountDroppedProject() = %#v", project)
	}
}

func TestProjectMountsMountDroppedProjectRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	mounts, err := NewProjectMounts("http://127.0.0.1:32180", "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.Startup(context.Background())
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
			if _, err := mounts.MountDroppedProject(test.path); err == nil {
				t.Fatalf("MountDroppedProject(%q) succeeded", test.path)
			}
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

	mounts, err := NewProjectMounts(server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	mounts.confirmUnmount = func(_ context.Context, projectName string) (bool, error) {
		if projectName != "Code" {
			t.Fatalf("project name = %q", projectName)
		}
		return true, nil
	}
	mounts.Startup(context.Background())

	unmounted, err := mounts.UnmountProject("project-1", "Code")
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

	mounts, err := NewProjectMounts(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.confirmUnmount = func(context.Context, string) (bool, error) { return false, nil }
	mounts.Startup(context.Background())

	unmounted, err := mounts.UnmountProject("project-1", "Code")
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
	mounts, err := NewProjectMounts("http://127.0.0.1:32180", "")
	if err != nil {
		t.Fatal(err)
	}
	mounts.confirmUnmount = func(context.Context, string) (bool, error) {
		t.Fatal("invalid project IDs must be rejected before confirmation")
		return false, nil
	}
	mounts.Startup(context.Background())

	if _, err := mounts.UnmountProject("../host-folder", "Code"); err == nil {
		t.Fatal("UnmountProject() should reject an invalid project ID")
	}
}

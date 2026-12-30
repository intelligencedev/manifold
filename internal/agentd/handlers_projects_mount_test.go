package agentd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manifold/internal/config"
	"manifold/internal/persistence/databases"
	"manifold/internal/projects"
)

func TestProjectMountEndpointIsSingleUserOnly(t *testing.T) {
	t.Parallel()
	hostRoot := t.TempDir()
	tests := []struct {
		name       string
		singleUser bool
		status     int
	}{
		{name: "desktop single user", singleUser: true, status: http.StatusCreated},
		{name: "shared server", singleUser: false, status: http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := &app{
				cfg:             &config.Config{},
				singleUser:      test.singleUser,
				projectsService: projects.NewService(t.TempDir(), ""),
			}
			request := httptest.NewRequest(http.MethodPost, "/api/projects/mount", strings.NewReader(`{"name":"Code","rootPath":"`+hostRoot+`"}`))
			response := httptest.NewRecorder()
			app.projectDetailHandler().ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d: %s", response.Code, test.status, response.Body.String())
			}
			if test.status == http.StatusCreated {
				if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-store" {
					t.Fatalf("Cache-Control = %q, want no-store", cacheControl)
				}
				var mounted map[string]any
				if err := json.Unmarshal(response.Body.Bytes(), &mounted); err != nil {
					t.Fatal(err)
				}
				if mounted["id"] == "" || mounted["name"] != "Code" || mounted["mounted"] != true {
					t.Fatalf("mounted response = %#v", mounted)
				}
				if _, ok := mounted["sizeBytes"]; !ok {
					t.Fatalf("mounted response lacks project summary fields: %#v", mounted)
				}
			}
		})
	}
}

func TestProjectUnmountEndpointPreservesHostFolder(t *testing.T) {
	t.Parallel()
	hostRoot := t.TempDir()
	hostFile := filepath.Join(hostRoot, "keep.txt")
	if err := os.WriteFile(hostFile, []byte("host data"), 0o644); err != nil {
		t.Fatal(err)
	}
	preferenceStore := databases.NewMemoryUserPreferencesStore()
	app := &app{
		cfg:             &config.Config{},
		singleUser:      true,
		projectsService: projects.NewService(t.TempDir(), ""),
		userPrefsStore:  preferenceStore,
	}
	project, err := app.projectsService.MountProject(context.Background(), 0, "Code", hostRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := preferenceStore.SetActiveProject(context.Background(), 0, project.ID); err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodDelete, "/api/projects/"+project.ID+"/mount", nil)
	response := httptest.NewRecorder()
	app.projectDetailHandler().ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cacheControl)
	}
	if data, err := os.ReadFile(hostFile); err != nil || string(data) != "host data" {
		t.Fatalf("host file after unmount = %q, %v", data, err)
	}
	listed, err := app.projectsService.ListProjects(context.Background(), 0)
	if err != nil || len(listed) != 0 {
		t.Fatalf("projects after unmount = %+v, %v", listed, err)
	}
	prefs, err := preferenceStore.Get(context.Background(), 0)
	if err != nil || prefs.ActiveProjectID != "" {
		t.Fatalf("preferences after unmount = %+v, %v", prefs, err)
	}
}

func TestProjectUnmountEndpointIsSingleUserOnly(t *testing.T) {
	t.Parallel()
	app := &app{
		cfg:             &config.Config{},
		projectsService: projects.NewService(t.TempDir(), ""),
	}
	project, err := app.projectsService.MountProject(context.Background(), 0, "Code", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodDelete, "/api/projects/"+project.ID+"/mount", nil)
	response := httptest.NewRecorder()
	app.projectDetailHandler().ServeHTTP(response, request)

	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

func TestProjectDeleteEndpointRemovesManagedProjectAndRejectsMounted(t *testing.T) {
	t.Parallel()
	hostRoot := t.TempDir()
	hostFile := filepath.Join(hostRoot, "keep.txt")
	if err := os.WriteFile(hostFile, []byte("host data"), 0o644); err != nil {
		t.Fatal(err)
	}
	preferenceStore := databases.NewMemoryUserPreferencesStore()
	app := &app{
		cfg:             &config.Config{},
		singleUser:      true,
		projectsService: projects.NewService(t.TempDir(), ""),
		userPrefsStore:  preferenceStore,
	}

	managed, err := app.projectsService.CreateProject(context.Background(), 0, "Graph memory holdout")
	if err != nil {
		t.Fatal(err)
	}
	if err := preferenceStore.SetActiveProject(context.Background(), 0, managed.ID); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodDelete, "/api/projects/"+managed.ID, nil)
	rec := httptest.NewRecorder()
	app.projectDetailHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d: %s", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if cacheControl := rec.Header().Get("Cache-Control"); cacheControl != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cacheControl)
	}
	prefs, err := preferenceStore.Get(context.Background(), 0)
	if err != nil || prefs.ActiveProjectID != "" {
		t.Fatalf("preferences after delete = %+v, %v", prefs, err)
	}

	// Deleting again returns 404.
	recMissing := httptest.NewRecorder()
	app.projectDetailHandler().ServeHTTP(recMissing, httptest.NewRequest(http.MethodDelete, "/api/projects/"+managed.ID, nil))
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("missing delete status = %d, want %d", recMissing.Code, http.StatusNotFound)
	}

	// Deleting a mounted host folder is rejected with 409 and preserves host files.
	mounted, err := app.projectsService.MountProject(context.Background(), 0, "Code", hostRoot)
	if err != nil {
		t.Fatal(err)
	}
	recMounted := httptest.NewRecorder()
	app.projectDetailHandler().ServeHTTP(recMounted, httptest.NewRequest(http.MethodDelete, "/api/projects/"+mounted.ID, nil))
	if recMounted.Code != http.StatusConflict {
		t.Fatalf("mounted delete status = %d, want %d: %s", recMounted.Code, http.StatusConflict, recMounted.Body.String())
	}
	if data, err := os.ReadFile(hostFile); err != nil || string(data) != "host data" {
		t.Fatalf("host file after rejected delete = %q, %v", data, err)
	}
}

func TestProjectCatalogIsNotCached(t *testing.T) {
	t.Parallel()
	app := &app{
		cfg:             &config.Config{},
		projectsService: projects.NewService(t.TempDir(), ""),
	}
	request := httptest.NewRequest(http.MethodGet, "/api/projects?usage=false", nil)
	response := httptest.NewRecorder()

	app.projectsHandler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cacheControl)
	}
}

func TestProjectTreeIsNotCached(t *testing.T) {
	t.Parallel()
	app := &app{
		cfg:             &config.Config{},
		projectsService: projects.NewService(t.TempDir(), ""),
	}
	project, err := app.projectsService.CreateProject(context.Background(), 0, "Project")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/projects/"+project.ID+"/tree", nil)
	response := httptest.NewRecorder()

	app.projectDetailHandler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	if cacheControl := response.Header().Get("Cache-Control"); cacheControl != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cacheControl)
	}
}

func TestProjectArchiveEndpointIsUnavailable(t *testing.T) {
	t.Parallel()
	app := &app{
		cfg:             &config.Config{},
		singleUser:      true,
		projectsService: projects.NewService(t.TempDir(), ""),
	}
	project, err := app.projectsService.CreateProject(context.Background(), 0, "Project")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/projects/"+project.ID+"/archive", nil)
	response := httptest.NewRecorder()
	app.projectDetailHandler().ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("GET /archive status = %d, want %d", response.Code, http.StatusNotFound)
	}
}

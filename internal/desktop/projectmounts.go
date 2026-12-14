package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"manifold/internal/desktopauth"
	"manifold/internal/validation"
)

const (
	projectMountedEvent = "manifold:project-mounted"
	projectDropEvent    = "manifold:project-drop"
)

// MountedProject is the project catalog entry returned to the desktop UI after
// a host folder has been registered.
type MountedProject struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	CreatedAt   string `json:"createdAt"`
	UpdatedAt   string `json:"updatedAt"`
	SizeBytes   int64  `json:"sizeBytes"`
	Files       int    `json:"files"`
	UsageLoaded bool   `json:"usageLoaded"`
	RootPath    string `json:"rootPath"`
	Mounted     bool   `json:"mounted"`
}

// ProjectDrop reports the progress of a folder dropped on the window. Pending
// stays true while a mount is running, including when a second drop is refused.
type ProjectDrop struct {
	Pending bool            `json:"pending"`
	Project *MountedProject `json:"project,omitempty"`
	Error   string          `json:"error,omitempty"`
}

// ProjectMounts owns the native directory picker used to register host folders.
// Every exported method is callable from JavaScript, so none accepts a path.
type ProjectMounts struct {
	stopped         <-chan struct{}
	backendURL      *url.URL
	accessToken     string
	client          *http.Client
	selectDirectory func() (string, error)
	confirmUnmount  func(ctx context.Context, projectName string) bool
	emit            EventEmitter
	dropping        sync.Mutex
}

// NewProjectMounts constructs a native project-mount bridge for one backend.
func NewProjectMounts(app *application.App, stopped <-chan struct{}, backendURL, accessToken string) (*ProjectMounts, error) {
	target, err := desktopauth.BackendURL(backendURL, accessToken != "")
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	if accessToken != "" {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return &ProjectMounts{stopped: stopped,
		backendURL:  target,
		accessToken: accessToken,
		client:      client,
		selectDirectory: func() (string, error) {
			return selectFolder(app, "Choose a folder for Manifold")
		},
		confirmUnmount: func(ctx context.Context, projectName string) bool {
			message := fmt.Sprintf("Remove %q from Manifold?\n\nThe host folder and all of its files will remain untouched.", projectName)
			return confirm(ctx, app, "Unmount folder?", message, "Unmount")
		},
		emit: func(name string, data ...any) bool { return app.Event.Emit(name, data...) },
	}, nil
}

// SelectAndMountProject asks the native host for a directory and registers it.
// The filesystem path originates in native code and is never supplied by JavaScript.
func (p *ProjectMounts) SelectAndMountProject(ctx context.Context) (*MountedProject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rootPath, err := p.selectDirectory()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("desktop: select project folder: %w", err)
	}
	if strings.TrimSpace(rootPath) == "" {
		return nil, nil
	}
	return p.mountProject(ctx, rootPath)
}

// MountDroppedFolders registers folders that the user drops on the window. The
// UI only hears about progress, through projectDropEvent.
func MountDroppedFolders(ctx context.Context, window application.Window, mounts *ProjectMounts) {
	window.OnWindowEvent(events.Common.WindowFilesDropped, func(event *application.WindowEvent) {
		mounts.mountDropped(ctx, event.Context().DroppedFiles())
	})
}

func (p *ProjectMounts) mountDropped(ctx context.Context, paths []string) {
	if !p.dropping.TryLock() {
		p.emit(projectDropEvent, ProjectDrop{Pending: true, Error: "Wait for the current folder to finish mounting."})
		return
	}
	defer p.dropping.Unlock()
	if len(paths) != 1 {
		p.emit(projectDropEvent, ProjectDrop{Error: "Drop one folder at a time."})
		return
	}
	p.emit(projectDropEvent, ProjectDrop{Pending: true})
	project, err := p.mountFolder(ctx, paths[0])
	if err != nil {
		p.emit(projectDropEvent, ProjectDrop{Error: err.Error()})
		return
	}
	p.emit(projectDropEvent, ProjectDrop{Project: project})
}

func (p *ProjectMounts) mountFolder(ctx context.Context, rootPath string) (*MountedProject, error) {
	resolvedRoot, err := validateDroppedProjectRoot(rootPath)
	if err != nil {
		return nil, err
	}
	return p.mountProject(ctx, resolvedRoot)
}

func (p *ProjectMounts) mountProject(ctx context.Context, rootPath string) (*MountedProject, error) {
	payload, err := json.Marshal(map[string]string{
		"name":     filepath.Base(rootPath),
		"rootPath": rootPath,
	})
	if err != nil {
		return nil, err
	}
	target := *p.backendURL
	target.Path = "/api/projects/mount"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("desktop: create project mount request: %w", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := p.send(request)
	if err != nil {
		return nil, fmt.Errorf("desktop: mount project folder: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, fmt.Errorf("desktop: mount project folder: backend returned %s: %s", response.Status, strings.TrimSpace(string(message)))
	}
	var project MountedProject
	if err := json.NewDecoder(response.Body).Decode(&project); err != nil {
		return nil, fmt.Errorf("desktop: decode mounted project: %w", err)
	}
	if strings.TrimSpace(project.ID) == "" || strings.TrimSpace(project.Name) == "" {
		return nil, fmt.Errorf("desktop: mounted project response is missing its identity")
	}
	p.emit(projectMountedEvent, project)
	return &project, nil
}

func validateDroppedProjectRoot(rootPath string) (string, error) {
	rootPath = strings.TrimSpace(rootPath)
	if rootPath == "" || len(rootPath) > 4096 || !filepath.IsAbs(rootPath) {
		return "", fmt.Errorf("desktop: dropped project path must be an absolute folder")
	}
	resolvedRoot, err := filepath.EvalSymlinks(filepath.Clean(rootPath))
	if err != nil {
		return "", fmt.Errorf("desktop: resolve dropped project folder: %w", err)
	}
	info, err := os.Stat(resolvedRoot)
	if err != nil {
		return "", fmt.Errorf("desktop: inspect dropped project folder: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("desktop: dropped project path is not a folder")
	}
	return resolvedRoot, nil
}

// UnmountProject confirms the operation with a native dialog and removes only
// Manifold's registration for a mounted host folder. The host folder itself is
// never sent to, modified by, or removed from this method.
func (p *ProjectMounts) UnmountProject(ctx context.Context, projectID, projectName string) (bool, error) {
	cleanProjectID, err := validation.ProjectID(strings.TrimSpace(projectID))
	if err != nil || cleanProjectID == "" {
		return false, fmt.Errorf("desktop: invalid project ID")
	}
	if !p.confirmUnmount(ctx, strings.TrimSpace(projectName)) {
		return false, nil
	}

	target := *p.backendURL
	target.Path = "/api/projects/" + cleanProjectID + "/mount"
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, target.String(), nil)
	if err != nil {
		return false, fmt.Errorf("desktop: create project unmount request: %w", err)
	}
	response, err := p.send(request)
	if err != nil {
		return false, fmt.Errorf("desktop: unmount project folder: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return false, fmt.Errorf("desktop: unmount project folder: backend returned %s: %s", response.Status, strings.TrimSpace(string(message)))
	}
	return true, nil
}

func (p *ProjectMounts) send(req *http.Request) (*http.Response, error) {
	select {
	case <-p.stopped:
		return nil, fmt.Errorf("Manifold is stopping")
	default:
	}
	if p.accessToken != "" {
		req.Header.Set(desktopauth.HeaderName, p.accessToken)
	}
	return p.client.Do(req)
}

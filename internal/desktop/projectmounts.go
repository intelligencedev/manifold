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

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"manifold/internal/desktopauth"
	"manifold/internal/validation"
)

type projectDirectorySelector func(context.Context) (string, error)
type projectUnmountConfirmer func(context.Context, string) (bool, error)
type projectEventEmitter func(context.Context, string, ...interface{})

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

// ProjectMounts owns the native directory picker used to register host folders.
type ProjectMounts struct {
	mu              sync.RWMutex
	ctx             context.Context
	backendURL      *url.URL
	accessToken     string
	client          *http.Client
	selectDirectory projectDirectorySelector
	confirmUnmount  projectUnmountConfirmer
	emitEvent       projectEventEmitter
}

// NewProjectMounts constructs a native project-mount bridge for one backend.
func NewProjectMounts(backendURL, accessToken string) (*ProjectMounts, error) {
	target, err := url.Parse(backendURL)
	if err != nil {
		return nil, fmt.Errorf("desktop: parse project mount backend URL: %w", err)
	}
	if (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return nil, fmt.Errorf("desktop: project mount backend URL must be http or https with a host")
	}
	return &ProjectMounts{
		backendURL:  target,
		accessToken: accessToken,
		client:      &http.Client{Timeout: 30 * time.Second},
		selectDirectory: func(ctx context.Context) (string, error) {
			return runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{
				Title:                "Choose a folder for Manifold",
				CanCreateDirectories: true,
				ResolvesAliases:      true,
			})
		},
		confirmUnmount: func(ctx context.Context, projectName string) (bool, error) {
			selection, err := runtime.MessageDialog(ctx, runtime.MessageDialogOptions{
				Type:          runtime.QuestionDialog,
				Title:         "Unmount folder?",
				Message:       fmt.Sprintf("Remove %q from Manifold?\n\nThe host folder and all of its files will remain untouched.", projectName),
				Buttons:       []string{"Unmount", "Cancel"},
				DefaultButton: "Cancel",
				CancelButton:  "Cancel",
			})
			if err != nil {
				return false, err
			}
			return selection == "Unmount", nil
		},
		emitEvent: runtime.EventsEmit,
	}, nil
}

// Startup attaches the Wails application context used to display dialogs.
func (p *ProjectMounts) Startup(ctx context.Context) {
	p.mu.Lock()
	p.ctx = ctx
	p.mu.Unlock()
}

// SelectAndMountProject asks the native host for a directory and registers it.
// The filesystem path originates in native code and is never supplied by JavaScript.
func (p *ProjectMounts) SelectAndMountProject() (*MountedProject, error) {
	p.mu.RLock()
	ctx := p.ctx
	selector := p.selectDirectory
	p.mu.RUnlock()
	if ctx == nil {
		return nil, fmt.Errorf("desktop: native folder dialog is not ready")
	}
	rootPath, err := selector(ctx)
	if err != nil {
		return nil, fmt.Errorf("desktop: select project folder: %w", err)
	}
	if strings.TrimSpace(rootPath) == "" {
		return nil, nil
	}
	return p.mountProject(ctx, rootPath)
}

// MountDroppedProject validates a single absolute folder path supplied by the
// Wails native drop runtime and registers it through the existing backend.
func (p *ProjectMounts) MountDroppedProject(rootPath string) (*MountedProject, error) {
	p.mu.RLock()
	ctx := p.ctx
	p.mu.RUnlock()
	if ctx == nil {
		return nil, fmt.Errorf("desktop: native folder drop is not ready")
	}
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
	if p.accessToken != "" {
		request.Header.Set(desktopauth.HeaderName, p.accessToken)
	}
	response, err := p.client.Do(request)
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
	p.emitEvent(ctx, "manifold:project-mounted", project)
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
func (p *ProjectMounts) UnmountProject(projectID, projectName string) (bool, error) {
	p.mu.RLock()
	ctx := p.ctx
	confirm := p.confirmUnmount
	p.mu.RUnlock()
	if ctx == nil {
		return false, fmt.Errorf("desktop: native folder dialog is not ready")
	}
	cleanProjectID, err := validation.ProjectID(strings.TrimSpace(projectID))
	if err != nil || cleanProjectID == "" {
		return false, fmt.Errorf("desktop: invalid project ID")
	}
	confirmed, err := confirm(ctx, strings.TrimSpace(projectName))
	if err != nil {
		return false, fmt.Errorf("desktop: confirm project unmount: %w", err)
	}
	if !confirmed {
		return false, nil
	}

	target := *p.backendURL
	target.Path = "/api/projects/" + cleanProjectID + "/mount"
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, target.String(), nil)
	if err != nil {
		return false, fmt.Errorf("desktop: create project unmount request: %w", err)
	}
	if p.accessToken != "" {
		request.Header.Set(desktopauth.HeaderName, p.accessToken)
	}
	response, err := p.client.Do(request)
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

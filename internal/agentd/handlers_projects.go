package agentd

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/rs/zerolog/log"

	persist "manifold/internal/persistence"
	"manifold/internal/projects"
	"manifold/internal/workspaces"
)

var allowedTextExtensions = map[string]struct{}{
	".txt":  {},
	".md":   {},
	".log":  {},
	".json": {},
	".js":   {},
	".ts":   {},
	".go":   {},
	".py":   {},
	".java": {},
	".c":    {},
	".cpp":  {},
	".yml":  {},
	".yaml": {},
	".toml": {},
	".ini":  {},
	".sh":   {},
	".csv":  {},
}

func isAllowedTextFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == "" {
		return false
	}
	_, ok := allowedTextExtensions[ext]
	return ok
}

func (a *app) projectsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		userID, ok, err := a.resolveProjectsUser(r)
		if !ok || err != nil {
			if errors.Is(err, persist.ErrForbidden) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("Cache-Control", "no-store")
			includeUsage := r.URL.Query().Get("usage") != "false"
			list, err := a.projectsService.ListProjectsWithUsage(r.Context(), userID, includeUsage)
			if err != nil {
				log.Error().Err(err).Msg("list_projects")
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			out := make([]map[string]any, 0, len(list))
			for _, p := range list {
				out = append(out, projectSummaryRow(p, includeUsage))
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"projects": out})
		case http.MethodPost:
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			defer r.Body.Close()
			var in struct {
				Name string `json:"name"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			p, err := a.projectsService.CreateProject(r.Context(), userID, in.Name)
			if err != nil {
				log.Error().Err(err).Msg("create_project")
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(p)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

func (a *app) projectDetailHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		userID, ok, err := a.resolveProjectsUser(r)
		if !ok || err != nil {
			if errors.Is(err, persist.ErrForbidden) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/api/projects/")
		path = strings.Trim(path, "/")
		if path == "" {
			http.NotFound(w, r)
			return
		}
		if path == "mount" {
			a.handleProjectMount(w, r, userID)
			return
		}
		parts := strings.Split(path, "/")
		projectID := parts[0]
		cleanPID, err := workspaces.ValidateProjectID(projectID)
		if err != nil || cleanPID == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		projectID = cleanPID
		if len(parts) == 1 {
			a.handleProjectRootDetail(w, r, userID, projectID)
			return
		}

		if len(parts) < 2 {
			http.NotFound(w, r)
			return
		}
		switch parts[1] {
		case "mount":
			a.handleProjectUnmount(w, r, userID, projectID)
			return
		case "tree":
			a.handleProjectTree(w, r, userID, projectID)
			return
		case "files":
			a.handleProjectFiles(w, r, userID, projectID)
			return
		case "dirs":
			a.handleProjectDirCreate(w, r, userID, projectID)
			return
		case "move":
			a.handleProjectMove(w, r, userID, projectID)
			return
		}
		http.NotFound(w, r)
	}
}

func (a *app) handleProjectUnmount(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.singleUser {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodDelete {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.projectSelectionMu.Lock()
	defer a.projectSelectionMu.Unlock()
	if err := a.projectsService.UnmountProject(r.Context(), userID, projectID); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		log.Warn().Err(err).Str("project", projectID).Msg("unmount_project")
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if a.userPrefsStore != nil {
		prefs, err := a.userPrefsStore.Get(r.Context(), userID)
		if err != nil {
			log.Warn().Err(err).Int64("userId", userID).Msg("read_preferences_after_unmount_failed")
		} else if prefs.ActiveProjectID == projectID {
			if err := a.userPrefsStore.SetActiveProject(r.Context(), userID, ""); err != nil {
				log.Warn().Err(err).Int64("userId", userID).Msg("clear_active_project_after_unmount_failed")
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) handleProjectMount(w http.ResponseWriter, r *http.Request, userID int64) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.singleUser {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer r.Body.Close()
	var in struct {
		Name     string `json:"name"`
		RootPath string `json:"rootPath"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	p, err := a.projectsService.MountProject(r.Context(), userID, in.Name, in.RootPath)
	if err != nil {
		log.Warn().Err(err).Msg("mount_project")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(projectSummaryRow(p, true))
}

func projectSummaryRow(p projects.Project, usageLoaded bool) map[string]any {
	return map[string]any{
		"id":          p.ID,
		"name":        p.Name,
		"createdAt":   p.CreatedAt,
		"updatedAt":   p.UpdatedAt,
		"sizeBytes":   p.Bytes,
		"files":       p.FileCount,
		"usageLoaded": usageLoaded,
		"rootPath":    p.RootPath,
		"mounted":     p.Mounted,
	}
}

func (a *app) handleProjectRootDetail(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	switch r.Method {
	case http.MethodGet:
		a.writeProjectTree(w, r, userID, projectID, ".", "list_tree_root")
	case http.MethodDelete:
		a.handleProjectDelete(w, r, userID, projectID)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) handleProjectDelete(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	w.Header().Set("Cache-Control", "no-store")
	a.projectSelectionMu.Lock()
	defer a.projectSelectionMu.Unlock()
	if err := a.projectsService.DeleteProject(r.Context(), userID, projectID); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		log.Warn().Err(err).Str("project", projectID).Msg("delete_project")
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if a.userPrefsStore != nil {
		prefs, err := a.userPrefsStore.Get(r.Context(), userID)
		if err != nil {
			log.Warn().Err(err).Int64("userId", userID).Msg("read_preferences_after_delete_failed")
		} else if prefs.ActiveProjectID == projectID {
			if err := a.userPrefsStore.SetActiveProject(r.Context(), userID, ""); err != nil {
				log.Warn().Err(err).Int64("userId", userID).Msg("clear_active_project_after_delete_failed")
			}
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) handleProjectTree(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.writeProjectTree(w, r, userID, projectID, r.URL.Query().Get("path"), "list_tree")
}

func (a *app) writeProjectTree(w http.ResponseWriter, r *http.Request, userID int64, projectID string, path string, logMessage string) {
	w.Header().Set("Cache-Control", "no-store")
	entries, err := a.projectsService.ListTree(r.Context(), userID, projectID, path)
	if err != nil {
		log.Error().Err(err).Str("project", projectID).Str("path", path).Msg(logMessage)
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"entries": projectTreeRows(entries)})
}

func projectTreeRows(entries []projects.FileEntry) []map[string]any {
	rows := make([]map[string]any, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, map[string]any{
			"name":      e.Name,
			"path":      e.Path,
			"isDir":     e.Type == "dir",
			"sizeBytes": e.Size,
			"modTime":   e.ModTime,
		})
	}
	return rows
}

func (a *app) handleProjectFiles(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	switch r.Method {
	case http.MethodGet:
		a.handleProjectFileRead(w, r, userID, projectID)
	case http.MethodPost:
		a.handleProjectFileUpload(w, r, userID, projectID)
	case http.MethodDelete:
		a.handleProjectFileDelete(w, r, userID, projectID)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) handleProjectFileRead(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	p := r.URL.Query().Get("path")
	if p == "" {
		http.Error(w, "missing path", http.StatusBadRequest)
		return
	}
	rc, err := a.projectsService.ReadFile(r.Context(), userID, projectID, p)
	if err != nil {
		log.Error().Err(err).Str("project", projectID).Str("path", p).Msg("read_file")
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	defer rc.Close()
	streamProjectFile(w, rc, p, projectID)
}

func streamProjectFile(w http.ResponseWriter, rc io.Reader, path, projectID string) {
	var sniff [512]byte
	n, _ := io.ReadFull(rc, sniff[:])
	w.Header().Set("Content-Type", projectFileContentType(path, sniff[:n]))
	if n > 0 {
		_, _ = w.Write(sniff[:n])
	}
	if _, err := io.Copy(w, rc); err != nil {
		log.Error().Err(err).Str("project", projectID).Str("path", path).Msg("stream_file")
	}
}

func projectFileContentType(path string, sniff []byte) string {
	ct := "application/octet-stream"
	if ext := filepath.Ext(path); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			ct = mt
		}
	}
	if ct == "application/octet-stream" && len(sniff) > 0 {
		ct = http.DetectContentType(sniff)
	}
	return ct
}

func (a *app) handleProjectFileUpload(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	p := r.URL.Query().Get("path")
	name := r.URL.Query().Get("name")
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/") {
		a.handleProjectMultipartUpload(w, r, userID, projectID, p, name)
		return
	}
	if name == "" {
		http.Error(w, "missing name", http.StatusBadRequest)
		return
	}
	if !isAllowedTextFile(name) {
		http.Error(w, "unsupported file type", http.StatusBadRequest)
		return
	}
	if err := a.projectsService.UploadFile(r.Context(), userID, projectID, p, name, r.Body); err != nil {
		log.Error().Err(err).Str("project", projectID).Str("path", p).Str("name", name).Msg("upload_file_raw")
		http.Error(w, "error", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *app) handleProjectMultipartUpload(w http.ResponseWriter, r *http.Request, userID int64, projectID, path, name string) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	file, fh, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	defer file.Close()
	if name == "" {
		name = r.FormValue("name")
		if name == "" && fh != nil {
			name = fh.Filename
		}
	}
	if err := a.projectsService.UploadFile(r.Context(), userID, projectID, path, name, file); err != nil {
		log.Error().Err(err).Str("project", projectID).Str("path", path).Str("name", name).Msg("upload_file")
		http.Error(w, "error", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *app) handleProjectFileDelete(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	p := r.URL.Query().Get("path")
	if err := a.projectsService.DeleteFile(r.Context(), userID, projectID, p); err != nil {
		log.Error().Err(err).Str("project", projectID).Str("path", p).Msg("delete_file")
		http.Error(w, "error", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *app) handleProjectDirCreate(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p := r.URL.Query().Get("path")
	if err := a.projectsService.CreateDir(r.Context(), userID, projectID, p); err != nil {
		log.Error().Err(err).Str("project", projectID).Str("path", p).Msg("create_dir")
		http.Error(w, "error", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusCreated)
}

func (a *app) handleProjectMove(w http.ResponseWriter, r *http.Request, userID int64, projectID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	defer r.Body.Close()
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if err := a.projectsService.MovePath(r.Context(), userID, projectID, in.From, in.To); err != nil {
		log.Error().Err(err).Str("project", projectID).Str("from", in.From).Str("to", in.To).Msg("move_path")
		http.Error(w, "error", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resolveProjectsUser scopes project routes to the local owner, ignoring any
// userId override in the request.
func (a *app) resolveProjectsUser(*http.Request) (int64, bool, error) {
	return systemUserID, true, nil
}

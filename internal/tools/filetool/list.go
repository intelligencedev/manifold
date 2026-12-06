package filetool

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"manifold/internal/sandbox"
)

const maxListEntries = 1000

type listTool struct{ guard rootGuard }

type listArgs struct {
	Path          string `json:"path"`
	Recursive     bool   `json:"recursive"`
	Pattern       string `json:"pattern"`
	IncludeHidden bool   `json:"include_hidden"`
}

type listEntry struct {
	Path  string `json:"path"`
	Dir   bool   `json:"dir,omitempty"`
	Bytes int64  `json:"bytes,omitempty"`
}

type listResult struct {
	OK        bool        `json:"ok"`
	Error     string      `json:"error,omitempty"`
	Path      string      `json:"path,omitempty"`
	Entries   []listEntry `json:"entries"`
	Truncated bool        `json:"truncated,omitempty"`
}

func NewListTool(allowedRoots []string) *listTool {
	return &listTool{guard: newRootGuard(allowedRoots)}
}

func (t *listTool) Name() string { return "file_list" }

func (t *listTool) JSONSchema() map[string]any {
	return map[string]any{
		"name": t.Name(),
		"description": "List files and directories without running a shell. " + sandbox.SchemaPathHint() +
			" Hidden entries are optional. Symlink entries and .git directories are skipped.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":           map[string]any{"type": "string", "description": "Directory to list. Defaults to the project root."},
				"recursive":      map[string]any{"type": "boolean", "description": "Include descendants."},
				"pattern":        map[string]any{"type": "string", "description": "Optional glob such as *.go or docs/*.md. Use / for separators. Globs containing a slash match the returned path."},
				"include_hidden": map[string]any{"type": "boolean", "description": "Include names starting with a dot."},
			},
		},
	}
}

func (t *listTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args listArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if _, err := path.Match(args.Pattern, ""); err != nil {
		return listResult{Error: fmt.Sprintf("invalid glob %q: %v", args.Pattern, err)}, nil
	}
	result, err := t.list(ctx, args)
	if err != nil {
		return listResult{Error: err.Error()}, nil
	}
	return result, nil
}

func (t *listTool) list(ctx context.Context, args listArgs) (listResult, error) {
	base, err := t.guard.baseDir(ctx)
	if err != nil {
		return listResult{}, err
	}
	if strings.TrimSpace(args.Path) == "" {
		args.Path = "."
	}
	mode := t.guard.pathMode(ctx)
	resolved, err := sandbox.ResolveToolPath(ctx, mode, base, args.Path, false)
	if err != nil {
		return listResult{}, err
	}
	rootPath := resolved.Full
	relativeDir := "."
	if mode.PathConfinementEnabled() {
		rootPath = base
		relativeDir, err = filepath.Rel(base, resolved.Full)
		if err != nil {
			return listResult{}, err
		}
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return listResult{}, err
	}
	defer root.Close()

	// Keep the directory and all subsequent reads inside the validated root,
	// including if a path component changes after path resolution.
	dir, err := root.OpenRoot(relativeDir)
	if err != nil {
		return listResult{}, err
	}
	defer dir.Close()

	result := listResult{OK: true, Path: filepath.ToSlash(filepath.Clean(filepath.FromSlash(resolved.Display))), Entries: []listEntry{}}
	err = fs.WalkDir(dir.FS(), ".", func(rel string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if rel == "." {
			return nil
		}
		name := entry.Name()
		isDir := entry.IsDir()
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if !args.IncludeHidden && strings.HasPrefix(name, ".") || isDir && name == ".git" {
			if isDir {
				return fs.SkipDir
			}
			return nil
		}

		entryPath := rel
		if result.Path != "." {
			entryPath = strings.TrimSuffix(result.Path, "/") + "/" + rel
		}
		matchPath := name
		if strings.Contains(args.Pattern, "/") {
			matchPath = entryPath
		}
		matched, _ := path.Match(args.Pattern, matchPath)
		if args.Pattern == "" || matched {
			if len(result.Entries) == maxListEntries {
				result.Truncated = true
				return fs.SkipAll
			}
			item := listEntry{Path: entryPath, Dir: isDir}
			if entry.Type().IsRegular() {
				if info, err := entry.Info(); err == nil {
					item.Bytes = info.Size()
				}
			}
			result.Entries = append(result.Entries, item)
		}
		if isDir && !args.Recursive {
			return fs.SkipDir
		}
		return nil
	})
	return result, err
}

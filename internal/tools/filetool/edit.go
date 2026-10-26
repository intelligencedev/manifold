package filetool

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"manifold/internal/filelock"
	"manifold/internal/sandbox"
)

type editTool struct {
	guard        rootGuard
	maxFileBytes int64
}

type editArgs struct {
	Path           string `json:"path"`
	OldContent     string `json:"old_content"`
	NewContent     string `json:"new_content"`
	ReplaceAll     bool   `json:"replace_all"`
	ExpectedSHA256 string `json:"expected_sha256"`
}

type editResult struct {
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	Path         string `json:"path,omitempty"`
	Replacements int    `json:"replacements,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
}

// NewEditTool creates a content-anchored editor. The old content, rather than
// an absolute line number, identifies the section to replace.
func NewEditTool(allowedRoots []string, maxFileBytes int64) *editTool {
	return &editTool{
		guard:        newRootGuard(allowedRoots),
		maxFileBytes: maxFileBytes,
	}
}

func (t *editTool) Name() string { return "file_edit" }

func (t *editTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Replace one uniquely matching text block in an existing file. " + sandbox.SchemaPathHint() + " Read the file first and copy old_content exactly, including enough surrounding context to make it unique. Use file_write only for intentional whole-file replacement; use apply_patch for multi-file or structured changes.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":            map[string]any{"type": "string", "description": "File path."},
				"old_content":     map[string]any{"type": "string", "description": "Existing text to replace. It must occur exactly once unless replace_all is true."},
				"new_content":     map[string]any{"type": "string", "description": "Replacement text. Use an empty string to delete the matched text."},
				"replace_all":     map[string]any{"type": "boolean", "description": "Replace every exact occurrence of old_content. Defaults to false."},
				"expected_sha256": map[string]any{"type": "string", "description": "Optional SHA-256 from file_read. The edit fails if the file changed after it was read."},
			},
			"required": []string{"path", "old_content", "new_content"},
		},
	}
}

func (t *editTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args editArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Path) == "" {
		return editResult{OK: false, Error: "missing path"}, nil
	}
	if args.OldContent == "" {
		return editResult{OK: false, Error: "old_content must not be empty; use file_write for an intentional whole-file replacement"}, nil
	}
	if args.OldContent == args.NewContent {
		return editResult{OK: false, Error: "old_content and new_content are identical"}, nil
	}

	base, err := t.guard.baseDir(ctx)
	if err != nil {
		return editResult{OK: false, Error: err.Error()}, nil
	}
	rel, full, err := t.guard.resolvePath(ctx, base, args.Path)
	if err != nil {
		return editResult{OK: false, Error: fmt.Sprintf("invalid path: %v", err)}, nil
	}

	unlock := filelock.Lock(full)
	defer unlock()

	info, err := os.Lstat(full)
	if err != nil {
		return editResult{OK: false, Error: err.Error()}, nil
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return editResult{OK: false, Error: "refusing to edit symlink"}, nil
	}
	if info.IsDir() {
		return editResult{OK: false, Error: "path is a directory"}, nil
	}
	if t.maxFileBytes > 0 && info.Size() > t.maxFileBytes {
		return editResult{OK: false, Error: fmt.Sprintf("file exceeds size limit (%d > %d bytes)", info.Size(), t.maxFileBytes)}, nil
	}

	data, err := os.ReadFile(full)
	if err != nil {
		return editResult{OK: false, Error: err.Error()}, nil
	}
	if !isText(data) {
		return editResult{OK: false, Error: "file is not valid UTF-8 text"}, nil
	}
	if err := verifyExpectedSHA256(args.ExpectedSHA256, data); err != nil {
		return editResult{OK: false, Error: err.Error()}, nil
	}

	content := string(data)
	oldContent, newContent := normalizeEditLineEndings(content, args.OldContent, args.NewContent)
	matches := strings.Count(content, oldContent)
	if matches == 0 {
		return editResult{OK: false, Error: "old_content was not found; re-read the file and copy the exact text, including whitespace and context"}, nil
	}
	if matches > 1 && !args.ReplaceAll {
		return editResult{OK: false, Error: fmt.Sprintf("old_content matched %d locations; include more surrounding context or set replace_all=true", matches)}, nil
	}
	if !args.ReplaceAll {
		matches = 1
	}
	updated := strings.Replace(content, oldContent, newContent, matches)
	if err := writeFileAtomic(full, []byte(updated), info.Mode().Perm()); err != nil {
		return editResult{OK: false, Error: fmt.Sprintf("write file: %v", err)}, nil
	}

	return editResult{
		OK:           true,
		Path:         filepath.ToSlash(rel),
		Replacements: matches,
		SHA256:       sha256Hex([]byte(updated)),
	}, nil
}

func normalizeEditLineEndings(fileContent, oldContent, newContent string) (string, string) {
	if !strings.Contains(fileContent, "\r\n") {
		return strings.ReplaceAll(oldContent, "\r\n", "\n"), strings.ReplaceAll(newContent, "\r\n", "\n")
	}
	normalize := func(value string) string {
		value = strings.ReplaceAll(value, "\r\n", "\n")
		return strings.ReplaceAll(value, "\n", "\r\n")
	}
	return normalize(oldContent), normalize(newContent)
}

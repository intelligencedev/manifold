package filetool

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"manifold/internal/config"
	"manifold/internal/filelock"
	"manifold/internal/sandbox"
)

const (
	defaultMaxReadBytes  = config.DefaultOutputTruncateBytes
	defaultMaxWriteBytes = 1 * 1024 * 1024
	maxReadBytes         = 4 * 1024 * 1024
)

type readTool struct {
	guard           rootGuard
	defaultMaxBytes int
	maxBytes        int
}

type readArgs struct {
	Path        string   `json:"path"`
	Paths       []string `json:"paths"`
	OffsetBytes int64    `json:"offset_bytes"`
	MaxBytes    int      `json:"max_bytes"`
	StartLine   int      `json:"start_line"`
	EndLine     int      `json:"end_line"`
}

type readFileEntry struct {
	Path       string `json:"path"`
	OK         bool   `json:"ok"`
	Content    string `json:"content,omitempty"`
	Encoding   string `json:"encoding,omitempty"`
	Bytes      int64  `json:"bytes,omitempty"`
	Offset     int64  `json:"offset_bytes,omitempty"`
	NextOffset int64  `json:"next_offset_bytes,omitempty"`
	BytesRead  int    `json:"bytes_read,omitempty"`
	StartLine  int    `json:"start_line,omitempty"`
	EndLine    int    `json:"end_line,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
	LineCount  int    `json:"line_count,omitempty"`
	Error      string `json:"error,omitempty"`
}

type readResult struct {
	OK         bool            `json:"ok"`
	Error      string          `json:"error,omitempty"`
	Path       string          `json:"path,omitempty"`
	Content    string          `json:"content,omitempty"`
	Encoding   string          `json:"encoding,omitempty"`
	Bytes      int64           `json:"bytes,omitempty"`
	Offset     int64           `json:"offset_bytes,omitempty"`
	NextOffset int64           `json:"next_offset_bytes,omitempty"`
	BytesRead  int             `json:"bytes_read,omitempty"`
	StartLine  int             `json:"start_line,omitempty"`
	EndLine    int             `json:"end_line,omitempty"`
	Truncated  bool            `json:"truncated,omitempty"`
	SHA256     string          `json:"sha256,omitempty"`
	LineCount  int             `json:"line_count,omitempty"`
	Files      []readFileEntry `json:"files,omitempty"`
}

func NewReadTool(allowedRoots []string, defaultMaxBytes int) *readTool {
	if defaultMaxBytes <= 0 {
		defaultMaxBytes = defaultMaxReadBytes
	}
	if defaultMaxBytes > maxReadBytes {
		defaultMaxBytes = maxReadBytes
	}
	return &readTool{
		guard:           newRootGuard(allowedRoots),
		defaultMaxBytes: defaultMaxBytes,
		maxBytes:        maxReadBytes,
	}
}

func (t *readTool) Name() string { return "file_read" }

func (t *readTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Read one or more files. " + sandbox.SchemaPathHint() + " Text responses include a SHA-256 digest and total line count; pass the digest as expected_sha256 when editing a file you just read.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":         map[string]any{"type": "string", "description": "Single file path."},
				"paths":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Multiple file paths."},
				"offset_bytes": map[string]any{"type": "integer", "minimum": 0, "description": "Zero-based byte offset to begin reading. Use next_offset_bytes from a prior response to page through a large file."},
				"start_line":   map[string]any{"type": "integer", "minimum": 1, "description": "Optional 1-based start line (inclusive). Cannot be combined with offset_bytes."},
				"end_line":     map[string]any{"type": "integer", "minimum": 1, "description": "Optional 1-based end line (inclusive). Defaults to EOF (bounded by max_bytes). If truncated, continue with offset_bytes set to next_offset_bytes."},
				"max_bytes":    map[string]any{"type": "integer", "minimum": 1, "maximum": maxReadBytes, "description": "Maximum bytes to read per file (defaults to output truncation limit)."},
			},
		},
	}
}

func (t *readTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args readArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	paths := readArgPaths(args)
	if len(paths) == 0 {
		return readResult{OK: false, Error: "missing path(s)"}, nil
	}
	if args.OffsetBytes < 0 {
		return readResult{OK: false, Error: "offset_bytes must not be negative"}, nil
	}
	if args.StartLine < 0 || args.EndLine < 0 {
		return readResult{OK: false, Error: "start_line and end_line must not be negative"}, nil
	}
	if args.StartLine > 0 && args.EndLine > 0 && args.EndLine < args.StartLine {
		return readResult{OK: false, Error: "end_line must be >= start_line"}, nil
	}
	if (args.StartLine > 0 || args.EndLine > 0) && args.OffsetBytes > 0 {
		return readResult{OK: false, Error: "cannot combine start_line/end_line with offset_bytes"}, nil
	}

	base, err := t.guard.baseDir(ctx)
	if err != nil {
		return readResult{OK: false, Error: err.Error()}, nil
	}

	maxBytes := t.effectiveMaxBytes(args.MaxBytes)

	results := make([]readFileEntry, 0, len(paths))
	anyOK := false
	for _, p := range paths {
		var entry readFileEntry
		if args.StartLine > 0 || args.EndLine > 0 {
			entry = readOneFileLines(ctx, t.guard, base, p, args.StartLine, args.EndLine, maxBytes)
		} else {
			entry = readOneFile(ctx, t.guard, base, p, args.OffsetBytes, maxBytes)
		}
		results = append(results, entry)
		anyOK = anyOK || entry.OK
	}

	if len(paths) == 1 && args.Path != "" && len(args.Paths) == 0 {
		entry := results[0]
		return readResult{
			OK:         entry.OK,
			Error:      entry.Error,
			Path:       entry.Path,
			Content:    entry.Content,
			Encoding:   entry.Encoding,
			Bytes:      entry.Bytes,
			Offset:     entry.Offset,
			NextOffset: entry.NextOffset,
			BytesRead:  entry.BytesRead,
			StartLine:  entry.StartLine,
			EndLine:    entry.EndLine,
			Truncated:  entry.Truncated,
			SHA256:     entry.SHA256,
			LineCount:  entry.LineCount,
		}, nil
	}

	if !anyOK {
		return readResult{OK: false, Error: "no files could be read", Files: results}, nil
	}
	return readResult{OK: true, Files: results}, nil
}

func readArgPaths(args readArgs) []string {
	paths := make([]string, 0, 1+len(args.Paths))
	if args.Path != "" {
		paths = append(paths, args.Path)
	}
	if len(args.Paths) > 0 {
		paths = append(paths, args.Paths...)
	}
	return paths
}

func (t *readTool) effectiveMaxBytes(requested int) int {
	maxBytes := t.defaultMaxBytes
	if requested > 0 {
		maxBytes = requested
	}
	if maxBytes > t.maxBytes {
		maxBytes = t.maxBytes
	}
	if maxBytes <= 0 {
		maxBytes = t.defaultMaxBytes
	}
	return maxBytes
}

func readOneFile(ctx context.Context, guard rootGuard, base, path string, offset int64, maxBytes int) readFileEntry {
	entry := readFileEntry{Path: strings.TrimSpace(path)}
	rel, full, err := guard.resolvePath(ctx, base, path)
	if err != nil {
		entry.Error = fmt.Sprintf("invalid path: %v", err)
		return entry
	}
	info, err := os.Lstat(full)
	if err != nil {
		entry.Error = err.Error()
		return entry
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		entry.Error = "refusing to read symlink"
		return entry
	}
	if info.IsDir() {
		entry.Error = "path is a directory"
		return entry
	}
	unlock := filelock.Lock(full)
	defer unlock()
	data, truncated, err := readLimitedAt(full, offset, maxBytes)
	if err != nil {
		entry.Error = err.Error()
		return entry
	}
	// Keep pages on rune boundaries so a multibyte character split by
	// max_bytes or offset_bytes does not turn a text page into base64.
	lead, data := alignUTF8Window(data, truncated)
	offset += int64(lead)
	sha256, lineCount, err := fileSHA256AndLineCount(full)
	if err != nil {
		entry.Error = err.Error()
		return entry
	}
	content, encoding := encodeContent(data)
	entry.Path = rel
	entry.OK = true
	entry.Content = content
	entry.Encoding = encoding
	entry.Bytes = info.Size()
	entry.Offset = offset
	entry.NextOffset = offset + int64(len(data))
	entry.BytesRead = len(data)
	entry.Truncated = truncated
	entry.SHA256 = sha256
	entry.LineCount = lineCount
	return entry
}

func readOneFileLines(ctx context.Context, guard rootGuard, base, path string, startLine, endLine, maxBytes int) readFileEntry {
	entry := readFileEntry{Path: strings.TrimSpace(path)}
	rel, full, err := guard.resolvePath(ctx, base, path)
	if err != nil {
		entry.Error = fmt.Sprintf("invalid path: %v", err)
		return entry
	}
	info, err := os.Lstat(full)
	if err != nil {
		entry.Error = err.Error()
		return entry
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		entry.Error = "refusing to read symlink"
		return entry
	}
	if info.IsDir() {
		entry.Error = "path is a directory"
		return entry
	}
	if startLine <= 0 {
		startLine = 1
	}
	unlock := filelock.Lock(full)
	defer unlock()

	f, err := os.Open(full)
	if err != nil {
		entry.Error = err.Error()
		return entry
	}
	defer f.Close()

	reader := bufio.NewReader(f)
	var out strings.Builder
	lineNum := 0
	actualStart := 0
	actualEnd := 0
	truncated := false
	var position, startOffset int64
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			lineNum++
			if lineNum >= startLine && (endLine <= 0 || lineNum <= endLine) {
				if out.Len()+len(line) > maxBytes {
					remaining := maxBytes - out.Len()
					if out.Len() == 0 && remaining > 0 {
						out.WriteString(line[:remaining])
						actualStart = lineNum
						actualEnd = lineNum
						startOffset = position
					}
					truncated = true
					break
				}
				if actualStart == 0 {
					actualStart = lineNum
					startOffset = position
				}
				out.WriteString(line)
				actualEnd = lineNum
			} else if endLine > 0 && lineNum > endLine {
				break
			}
			position += int64(len(line))
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			entry.Error = readErr.Error()
			return entry
		}
	}

	sha256, lineCount, err := fileSHA256AndLineCount(full)
	if err != nil {
		entry.Error = err.Error()
		return entry
	}
	data := []byte(out.String())
	if truncated {
		_, data = alignUTF8Window(data, true)
	}
	content, encoding := encodeContent(data)
	entry.Path = rel
	entry.OK = true
	entry.Content = content
	entry.Encoding = encoding
	entry.Bytes = info.Size()
	entry.BytesRead = len(data)
	if actualStart > 0 {
		// A cut inside a line can only be continued by byte offset.
		entry.Offset = startOffset
		entry.NextOffset = startOffset + int64(len(data))
	}
	entry.StartLine = actualStart
	entry.EndLine = actualEnd
	entry.Truncated = truncated
	entry.SHA256 = sha256
	entry.LineCount = lineCount
	return entry
}

type writeTool struct {
	guard    rootGuard
	maxBytes int
}

type writeArgs struct {
	Path           string `json:"path"`
	Content        string `json:"content"`
	Encoding       string `json:"encoding"`
	ExpectedSHA256 string `json:"expected_sha256"`
}

type writeResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Path    string `json:"path,omitempty"`
	Bytes   int    `json:"bytes,omitempty"`
	Created bool   `json:"created,omitempty"`
	SHA256  string `json:"sha256,omitempty"`
}

func NewWriteTool(allowedRoots []string, maxBytes int) *writeTool {
	if maxBytes <= 0 {
		maxBytes = defaultMaxWriteBytes
	}
	return &writeTool{
		guard:    newRootGuard(allowedRoots),
		maxBytes: maxBytes,
	}
}

func (t *writeTool) Name() string { return "file_write" }

func (t *writeTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Create a file or intentionally replace an entire file. " + sandbox.SchemaPathHint() + " For a targeted edit, use file_edit or apply_patch instead.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":            map[string]any{"type": "string", "description": "File path."},
				"content":         map[string]any{"type": "string", "description": "File contents."},
				"encoding":        map[string]any{"type": "string", "description": "Content encoding: utf-8 (default) or base64."},
				"expected_sha256": map[string]any{"type": "string", "description": "Optional SHA-256 from file_read. The write fails if an existing file changed after it was read."},
			},
			"required": []string{"path", "content"},
		},
	}
}

func (t *writeTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args writeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Path) == "" {
		return writeResult{OK: false, Error: "missing path"}, nil
	}

	base, err := t.guard.baseDir(ctx)
	if err != nil {
		return writeResult{OK: false, Error: err.Error()}, nil
	}
	rel, full, err := t.guard.resolvePath(ctx, base, args.Path)
	if err != nil {
		return writeResult{OK: false, Error: fmt.Sprintf("invalid path: %v", err)}, nil
	}
	data, err := decodeContent(args.Content, args.Encoding)
	if err != nil {
		return writeResult{OK: false, Error: err.Error()}, nil
	}
	if t.maxBytes > 0 && len(data) > t.maxBytes {
		return writeResult{OK: false, Error: fmt.Sprintf("content exceeds limit (%d > %d bytes)", len(data), t.maxBytes)}, nil
	}
	unlock := filelock.Lock(full)
	defer unlock()

	var perm fs.FileMode = 0o644
	created := true
	if info, err := os.Lstat(full); err == nil {
		created = false
		if info.Mode()&fs.ModeSymlink != 0 {
			return writeResult{OK: false, Error: "refusing to overwrite symlink"}, nil
		}
		if info.IsDir() {
			return writeResult{OK: false, Error: "path is a directory"}, nil
		}
		current, err := os.ReadFile(full)
		if err != nil {
			return writeResult{OK: false, Error: err.Error()}, nil
		}
		if err := verifyExpectedSHA256(args.ExpectedSHA256, current); err != nil {
			return writeResult{OK: false, Error: err.Error()}, nil
		}
		perm = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return writeResult{OK: false, Error: err.Error()}, nil
	} else if strings.TrimSpace(args.ExpectedSHA256) != "" {
		return writeResult{OK: false, Error: "file changed since it was read: file does not exist"}, nil
	}

	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return writeResult{OK: false, Error: fmt.Sprintf("create directories: %v", err)}, nil
	}
	if err := writeFileAtomic(full, data, perm); err != nil {
		return writeResult{OK: false, Error: fmt.Sprintf("write file: %v", err)}, nil
	}

	return writeResult{
		OK:      true,
		Path:    rel,
		Bytes:   len(data),
		Created: created,
		SHA256:  sha256Hex(data),
	}, nil
}

type patchTool struct {
	guard        rootGuard
	maxFileBytes int64
}

type patchArgs struct {
	Path           string `json:"path"`
	StartLine      int    `json:"start_line"`
	EndLine        int    `json:"end_line"`
	Content        string `json:"content"`
	ExpectedSHA256 string `json:"expected_sha256"`
}

type patchResult struct {
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	Path         string `json:"path,omitempty"`
	StartLine    int    `json:"start_line,omitempty"`
	EndLine      int    `json:"end_line,omitempty"`
	LineCount    int    `json:"line_count,omitempty"`
	NewLineCount int    `json:"new_line_count,omitempty"`
	SHA256       string `json:"sha256,omitempty"`
}

func NewPatchTool(allowedRoots []string, maxFileBytes int64) *patchTool {
	return &patchTool{
		guard:        newRootGuard(allowedRoots),
		maxFileBytes: maxFileBytes,
	}
}

func (t *patchTool) Name() string { return "file_patch" }

func (t *patchTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Legacy line-range editor. Prefer file_edit with a unique old_content block, or apply_patch for contextual multi-file changes. Handles large files without loading them entirely into memory.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":            map[string]any{"type": "string", "description": "File path."},
				"start_line":      map[string]any{"type": "integer", "minimum": 1, "description": "1-based start line (inclusive)."},
				"end_line":        map[string]any{"type": "integer", "minimum": 1, "description": "1-based end line (inclusive)."},
				"content":         map[string]any{"type": "string", "description": "Replacement text for the specified line range."},
				"expected_sha256": map[string]any{"type": "string", "description": "Optional SHA-256 from file_read. The patch fails if the file changed after it was read."},
			},
			"required": []string{"path", "start_line", "end_line", "content"},
		},
	}
}

func (t *patchTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args patchArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Path) == "" {
		return patchResult{OK: false, Error: "missing path"}, nil
	}
	if args.StartLine <= 0 || args.EndLine <= 0 || args.EndLine < args.StartLine {
		return patchResult{OK: false, Error: "invalid line range"}, nil
	}

	base, err := t.guard.baseDir(ctx)
	if err != nil {
		return patchResult{OK: false, Error: err.Error()}, nil
	}
	rel, full, err := t.guard.resolvePath(ctx, base, args.Path)
	if err != nil {
		return patchResult{OK: false, Error: fmt.Sprintf("invalid path: %v", err)}, nil
	}
	unlock := filelock.Lock(full)
	defer unlock()
	info, err := os.Lstat(full)
	if err != nil {
		return patchResult{OK: false, Error: err.Error()}, nil
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return patchResult{OK: false, Error: "refusing to patch symlink"}, nil
	}
	if info.IsDir() {
		return patchResult{OK: false, Error: "path is a directory"}, nil
	}
	if t.maxFileBytes > 0 && info.Size() > t.maxFileBytes {
		return patchResult{OK: false, Error: fmt.Sprintf("file exceeds size limit (%d > %d bytes)", info.Size(), t.maxFileBytes)}, nil
	}
	sha256, _, err := fileSHA256AndLineCount(full)
	if err != nil {
		return patchResult{OK: false, Error: err.Error()}, nil
	}
	if err := verifyExpectedSHA256Digest(args.ExpectedSHA256, sha256); err != nil {
		return patchResult{OK: false, Error: err.Error()}, nil
	}
	span, err := locateLineRange(full, args.StartLine, args.EndLine)
	if err != nil {
		return patchResult{OK: false, Error: err.Error()}, nil
	}
	if span.lineCount == 0 {
		return patchResult{OK: false, Error: "file is empty"}, nil
	}
	if args.StartLine > span.lineCount || args.EndLine > span.lineCount {
		return patchResult{OK: false, Error: fmt.Sprintf("line range exceeds file length (%d)", span.lineCount)}, nil
	}

	replacement := replacementForRange(args.Content, span, args.StartLine, args.EndLine)
	if err := replaceFileRange(full, span.startOffset, span.endOffset, replacement, info.Mode().Perm()); err != nil {
		return patchResult{OK: false, Error: fmt.Sprintf("write file: %v", err)}, nil
	}
	updatedSHA256, _, err := fileSHA256AndLineCount(full)
	if err != nil {
		return patchResult{OK: false, Error: err.Error()}, nil
	}

	return patchResult{
		OK:           true,
		Path:         rel,
		StartLine:    args.StartLine,
		EndLine:      args.EndLine,
		LineCount:    span.lineCount,
		NewLineCount: span.lineCount - (args.EndLine - args.StartLine + 1) + replacementLineCount(args.Content),
		SHA256:       updatedSHA256,
	}, nil
}

type lineRange struct {
	startOffset int64
	endOffset   int64
	lineCount   int
	newline     string
	trailing    bool
}

func locateLineRange(path string, startLine, endLine int) (lineRange, error) {
	f, err := os.Open(path)
	if err != nil {
		return lineRange{}, err
	}
	defer f.Close()

	r := bufio.NewReader(f)
	span := lineRange{newline: "\n"}
	var offset int64
	for {
		lineStart := offset
		line, readErr := r.ReadString('\n')
		if len(line) > 0 {
			if !isText([]byte(line)) {
				return lineRange{}, errors.New("file is not valid UTF-8 text")
			}
			span.lineCount++
			offset += int64(len(line))
			if strings.HasSuffix(line, "\r\n") {
				span.newline = "\r\n"
			}
			span.trailing = strings.HasSuffix(line, "\n")
			if span.lineCount == startLine {
				span.startOffset = lineStart
			}
			if span.lineCount == endLine {
				span.endOffset = offset
			}
		}
		if errors.Is(readErr, io.EOF) {
			return span, nil
		}
		if readErr != nil {
			return lineRange{}, readErr
		}
	}
}

func replacementForRange(content string, span lineRange, startLine, endLine int) string {
	replacement := strings.Join(splitReplacementLines(content, span.newline), span.newline)
	if replacement != "" && (endLine < span.lineCount || span.trailing) {
		replacement += span.newline
	}
	return replacement
}

func replacementLineCount(content string) int {
	if content == "" {
		return 0
	}
	lines := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") {
		lines = lines[:len(lines)-1]
	}
	return len(lines)
}

func replaceFileRange(path string, startOffset, endOffset int64, replacement string, perm fs.FileMode) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()

	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".manifold-write-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := io.CopyN(tmp, src, startOffset); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.WriteString(tmp, replacement); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := src.Seek(endOffset, io.SeekStart); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

type deleteTool struct {
	guard rootGuard
}

type deleteArgs struct {
	Path      string `json:"path"`
	Recursive bool   `json:"recursive"`
}

type deleteResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Path    string `json:"path,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	WasDir  bool   `json:"was_dir,omitempty"`
}

func NewDeleteTool(allowedRoots []string) *deleteTool {
	return &deleteTool{guard: newRootGuard(allowedRoots)}
}

func (t *deleteTool) Name() string { return "file_delete" }

func (t *deleteTool) JSONSchema() map[string]any {
	return map[string]any{
		"name":        t.Name(),
		"description": "Delete a file or directory. " + sandbox.SchemaPathHint() + " Directories require recursive=true.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path":      map[string]any{"type": "string", "description": "File or directory path."},
				"recursive": map[string]any{"type": "boolean", "description": "Allow deleting directories and their contents."},
			},
			"required": []string{"path"},
		},
	}
}

func (t *deleteTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args deleteArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if strings.TrimSpace(args.Path) == "" {
		return deleteResult{OK: false, Error: "missing path"}, nil
	}

	base, err := t.guard.baseDir(ctx)
	if err != nil {
		return deleteResult{OK: false, Error: err.Error()}, nil
	}
	rel, full, err := t.guard.resolvePath(ctx, base, args.Path)
	if err != nil {
		return deleteResult{OK: false, Error: fmt.Sprintf("invalid path: %v", err)}, nil
	}
	unlock := filelock.Lock(full)
	defer unlock()
	info, err := os.Lstat(full)
	if err != nil {
		return deleteResult{OK: false, Error: err.Error()}, nil
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return deleteResult{OK: false, Error: "refusing to delete symlink"}, nil
	}

	wasDir := info.IsDir()
	if wasDir && !args.Recursive {
		return deleteResult{OK: false, Error: "path is a directory; set recursive to delete"}, nil
	}
	if wasDir {
		if err := os.RemoveAll(full); err != nil {
			return deleteResult{OK: false, Error: fmt.Sprintf("delete directory: %v", err)}, nil
		}
	} else if err := os.Remove(full); err != nil {
		return deleteResult{OK: false, Error: fmt.Sprintf("delete file: %v", err)}, nil
	}

	return deleteResult{
		OK:      true,
		Path:    rel,
		Deleted: true,
		WasDir:  wasDir,
	}, nil
}

func splitReplacementLines(content, newline string) []string {
	if content == "" {
		return nil
	}
	raw := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") && len(raw) > 0 && raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	if newline == "\r\n" {
		for i, line := range raw {
			raw[i] = strings.TrimSuffix(line, "\r")
		}
	}
	return raw
}

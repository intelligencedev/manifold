package filetool

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"manifold/internal/sandbox"
)

const (
	defaultSearchMaxResults = 100
	maxSearchResultsLimit   = 500
	maxSearchFileBytes      = 2 * 1024 * 1024
	maxSearchContextLines   = 3
	maxSearchLineBytes      = 1024
	searchMatchLeadBytes    = 256
	binarySniffBytes        = 8192
)

type searchTool struct{ guard rootGuard }

type searchArgs struct {
	Query         string `json:"query"`
	Path          string `json:"path"`
	Glob          string `json:"glob"`
	Regex         bool   `json:"regex"`
	CaseSensitive bool   `json:"case_sensitive"`
	IncludeHidden bool   `json:"include_hidden"`
	MaxResults    int    `json:"max_results"`
	ContextLines  int    `json:"context_lines"`
}

type searchMatch struct {
	Path   string   `json:"path"`
	Line   int      `json:"line"`
	Column int      `json:"column"`
	Text   string   `json:"text"`
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
}

type searchResult struct {
	OK            bool          `json:"ok"`
	Error         string        `json:"error,omitempty"`
	Path          string        `json:"path,omitempty"`
	Query         string        `json:"query,omitempty"`
	Matches       []searchMatch `json:"matches,omitempty"`
	FilesSearched int           `json:"files_searched,omitempty"`
	FilesSkipped  int           `json:"files_skipped,omitempty"`
	MatchCount    int           `json:"match_count,omitempty"`
	Truncated     bool          `json:"truncated,omitempty"`
}

// NewSearchTool constructs a pure-Go content search tool using the same root
// guard and symlink/binary safeguards as file_list.
func NewSearchTool(allowedRoots []string) *searchTool {
	return &searchTool{guard: newRootGuard(allowedRoots)}
}

func (t *searchTool) Name() string { return "file_search" }

func (t *searchTool) JSONSchema() map[string]any {
	return map[string]any{
		"name": t.Name(),
		"description": "Search file contents without running a shell. " + sandbox.SchemaPathHint() +
			" Supports literal or Go regex queries, optional glob filtering, and context lines. Skips .git, node_modules, symlinks, binary files, and files over 2 MiB. files_skipped counts files and directories that were too large or unreadable.",
		"parameters": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":          map[string]any{"type": "string", "description": "Literal text (default) or Go regex pattern to search for."},
				"path":           map[string]any{"type": "string", "description": "File or directory to search. Defaults to the project root."},
				"glob":           map[string]any{"type": "string", "description": "Optional glob filter such as *.go or docs/*.md. Use / for separators."},
				"regex":          map[string]any{"type": "boolean", "description": "Interpret query as a Go regular expression."},
				"case_sensitive": map[string]any{"type": "boolean", "description": "Match case sensitively. Defaults to false."},
				"include_hidden": map[string]any{"type": "boolean", "description": "Include hidden files and directories (except .git)."},
				"max_results":    map[string]any{"type": "integer", "minimum": 1, "maximum": maxSearchResultsLimit, "description": "Maximum matches to return (defaults to 100)."},
				"context_lines":  map[string]any{"type": "integer", "minimum": 0, "maximum": maxSearchContextLines, "description": "Lines of context before and after each match (defaults to 0)."},
			},
			"required": []string{"query"},
		},
	}
}

func (t *searchTool) Call(ctx context.Context, raw json.RawMessage) (any, error) {
	var args searchArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	if args.Query == "" {
		return searchResult{OK: false, Error: "query is required"}, nil
	}
	if args.Glob != "" {
		if _, err := path.Match(args.Glob, ""); err != nil {
			return searchResult{OK: false, Error: fmt.Sprintf("invalid glob %q: %v", args.Glob, err)}, nil
		}
	}
	matcher, err := compileSearchMatcher(args.Query, args.Regex, args.CaseSensitive)
	if err != nil {
		return searchResult{OK: false, Error: err.Error()}, nil
	}
	result, err := t.search(ctx, args, matcher)
	if err != nil {
		return searchResult{OK: false, Error: err.Error()}, nil
	}
	return result, nil
}

// lineMatcher returns the byte offset of the first match in line.
type lineMatcher func(line string) (offset int, ok bool)

func compileSearchMatcher(query string, useRegex, caseSensitive bool) (lineMatcher, error) {
	if !useRegex && caseSensitive {
		return func(line string) (int, bool) {
			idx := strings.Index(line, query)
			return idx, idx >= 0
		}, nil
	}
	pattern := query
	if !useRegex {
		pattern = regexp.QuoteMeta(query)
	}
	if !caseSensitive {
		pattern = "(?i)" + pattern
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("invalid regex %q: %w", query, err)
	}
	locate := func(line string) (int, bool) {
		loc := re.FindStringIndex(line)
		if loc == nil {
			return 0, false
		}
		return loc[0], true
	}
	if useRegex {
		return locate, nil
	}
	// Lowering is the cheap filter. It can change byte lengths, so the regex
	// supplies the position in the original line.
	needle := strings.ToLower(query)
	return func(line string) (int, bool) {
		if !strings.Contains(strings.ToLower(line), needle) {
			return 0, false
		}
		return locate(line)
	}, nil
}

func (t *searchTool) search(ctx context.Context, args searchArgs, match lineMatcher) (searchResult, error) {
	base, err := t.guard.baseDir(ctx)
	if err != nil {
		return searchResult{}, err
	}
	target := strings.TrimSpace(args.Path)
	if target == "" {
		target = "."
	}
	mode := t.guard.pathMode(ctx)
	resolved, err := sandbox.ResolveToolPath(ctx, mode, base, target, false)
	if err != nil {
		return searchResult{}, err
	}
	maxResults := args.MaxResults
	if maxResults <= 0 {
		maxResults = defaultSearchMaxResults
	}
	if maxResults > maxSearchResultsLimit {
		maxResults = maxSearchResultsLimit
	}
	ctxLines := min(max(args.ContextLines, 0), maxSearchContextLines)

	displayPath := filepath.ToSlash(filepath.Clean(filepath.FromSlash(resolved.Display)))
	res := searchResult{
		OK:      true,
		Path:    displayPath,
		Query:   args.Query,
		Matches: []searchMatch{},
	}

	info, err := os.Lstat(resolved.Full)
	if err != nil {
		return searchResult{}, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return searchResult{}, errors.New("refusing to search symlink")
	}
	if !info.IsDir() {
		if !info.Mode().IsRegular() {
			return searchResult{}, errors.New("path is not a regular file")
		}
		if info.Size() > maxSearchFileBytes {
			return searchResult{}, errors.New("file is over the 2 MiB search limit")
		}
		f, err := os.Open(resolved.Full)
		if err != nil {
			return searchResult{}, err
		}
		defer f.Close()
		matches, searched, truncated, err := searchOneFile(f, displayPath, match, ctxLines, maxResults)
		if err != nil {
			return searchResult{}, err
		}
		res.Matches = matches
		res.MatchCount = len(matches)
		if searched {
			res.FilesSearched = 1
		}
		res.Truncated = truncated
		return res, nil
	}

	rootPath := resolved.Full
	relativeDir := "."
	if mode.PathConfinementEnabled() {
		rootPath = base
		relativeDir, err = filepath.Rel(base, resolved.Full)
		if err != nil {
			return searchResult{}, err
		}
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return searchResult{}, err
	}
	defer root.Close()
	dir, err := root.OpenRoot(relativeDir)
	if err != nil {
		return searchResult{}, err
	}
	defer dir.Close()

	err = fs.WalkDir(dir.FS(), ".", func(rel string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if rel == "." {
				return walkErr
			}
			// One unreadable directory must not hide matches elsewhere.
			res.FilesSkipped++
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if rel == "." {
			return nil
		}
		name := entry.Name()
		if entry.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		isDir := entry.IsDir()
		if isDir && (name == ".git" || name == "node_modules") {
			return fs.SkipDir
		}
		if !args.IncludeHidden && strings.HasPrefix(name, ".") {
			if isDir {
				return fs.SkipDir
			}
			return nil
		}
		if isDir {
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		entryPath := rel
		if displayPath != "." {
			entryPath = strings.TrimSuffix(displayPath, "/") + "/" + rel
		}
		if args.Glob != "" {
			matchTarget := name
			if strings.Contains(args.Glob, "/") {
				matchTarget = entryPath
			}
			if ok, _ := path.Match(args.Glob, matchTarget); !ok {
				return nil
			}
		}
		finfo, err := entry.Info()
		if err != nil || finfo.Size() > maxSearchFileBytes {
			res.FilesSkipped++
			return nil
		}
		remaining := maxResults - len(res.Matches)
		if remaining <= 0 {
			res.Truncated = true
			return fs.SkipAll
		}
		// Open through the root so a path swapped for a symlink cannot escape it.
		f, err := dir.Open(filepath.FromSlash(rel))
		if err != nil {
			res.FilesSkipped++
			return nil
		}
		matches, searched, truncated, err := searchOneFile(f, entryPath, match, ctxLines, remaining)
		_ = f.Close()
		if err != nil {
			res.FilesSkipped++
			return nil
		}
		if searched {
			res.FilesSearched++
		}
		res.Matches = append(res.Matches, matches...)
		res.MatchCount = len(res.Matches)
		if truncated {
			res.Truncated = true
			return fs.SkipAll
		}
		return nil
	})
	return res, err
}

func searchOneFile(f *os.File, displayPath string, match lineMatcher, ctxLines, limit int) (matches []searchMatch, searched, truncated bool, err error) {
	// Sniff for binary content before scanning lines.
	sniff := make([]byte, binarySniffBytes)
	n, err := f.Read(sniff)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, false, err
	}
	if bytes.IndexByte(sniff[:n], 0) >= 0 {
		return nil, false, false, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, false, false, err
	}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxSearchFileBytes+1)
	var before []string // the last ctxLines lines
	matches = make([]searchMatch, 0)
	for lineNum := 1; scanner.Scan(); lineNum++ {
		line := scanner.Text()
		context := ""
		if ctxLines > 0 {
			context = clampLine(line, 0)
			for i := len(matches) - 1; i >= 0 && lineNum-matches[i].Line <= ctxLines; i-- {
				matches[i].After = append(matches[i].After, context)
			}
		}
		if offset, ok := match(line); ok && !truncated {
			if len(matches) >= limit {
				truncated = true
			} else {
				matches = append(matches, searchMatch{
					Path:   displayPath,
					Line:   lineNum,
					Column: offset + 1,
					Text:   clampLine(line, offset),
					Before: slices.Clone(before),
				})
			}
		}
		// Keep reading only to finish the last match's trailing context.
		if truncated && lineNum-matches[len(matches)-1].Line >= ctxLines {
			break
		}
		if ctxLines > 0 {
			if len(before) == ctxLines {
				before = before[1:]
			}
			before = append(before, context)
		}
	}
	return matches, true, truncated, scanner.Err()
}

// clampLine bounds a long line to a window that contains offset.
func clampLine(line string, offset int) string {
	if len(line) <= maxSearchLineBytes {
		return line
	}
	start := runeStart(line, offset-searchMatchLeadBytes)
	end := runeStart(line, start+maxSearchLineBytes)
	out := line[start:end]
	if start > 0 {
		out = "…" + out
	}
	if end < len(line) {
		out += "…"
	}
	return out
}

// runeStart moves i back to the start of the rune it falls in.
func runeStart(s string, i int) int {
	i = min(max(i, 0), len(s))
	for i > 0 && i < len(s) && !utf8.RuneStart(s[i]) {
		i--
	}
	return i
}

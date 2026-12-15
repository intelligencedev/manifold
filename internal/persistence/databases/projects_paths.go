package databases

import (
	"path"
	"strings"
)

// normalizePath normalizes directory paths for consistent lookups.
func normalizePath(p string) string {
	p = strings.TrimSpace(p)
	p = path.Clean(p)
	if p == "/" || p == "" {
		return "."
	}
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimSuffix(p, "/")
	return p
}

package skills

// The desktop process has one active profile. Prompt rendering and
// workspace change notifications must use the same cache.
var defaultCache = NewCache()

// InvalidateCacheForProject invalidates all generations of a project.
func InvalidateCacheForProject(projectID string) {
	defaultCache.Invalidate(projectID)
}

// DefaultCache returns the process cache shared with the prompt renderer.
func DefaultCache() *Cache { return defaultCache }

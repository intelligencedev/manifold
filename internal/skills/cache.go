package skills

import (
	"maps"
	"sync"
	"time"
)

// CachedSkills stores skills payload keyed by generation.
type CachedSkills struct {
	Generation       int64
	SkillsGeneration int64
	Fingerprint      string
	Skills           []Metadata
	RenderedPrompt   string
	CachedAt         time.Time
}

// Cache provides generation-aware skills caching per project.
type Cache struct {
	mu    sync.RWMutex
	cache map[cacheKey]*CachedSkills
	epoch uint64 // invalidation barrier for in-flight loads
}

// NewCache builds a skills cache.
func NewCache() *Cache {
	return &Cache{cache: make(map[cacheKey]*CachedSkills)}
}

type cacheKey struct {
	project, fingerprint string
	generation, skills   int64
}

// GetOrLoad returns cached skills for the provided generation or loads them via loader.
// loader should fetch and render skills for the provided project/generation tuple.
func (c *Cache) GetOrLoad(projectID string, generation, skillsGen int64, loader func() (*CachedSkills, error)) (*CachedSkills, error) {
	return c.GetOrLoadWithFingerprint(projectID, generation, skillsGen, "", loader)
}

// GetOrLoadWithFingerprint returns cached skills for a generation/fingerprint
// tuple or loads them via loader.
func (c *Cache) GetOrLoadWithFingerprint(projectID string, generation, skillsGen int64, fingerprint string, loader func() (*CachedSkills, error)) (*CachedSkills, error) {
	key := cacheKey{projectID, fingerprint, generation, skillsGen}

	c.mu.RLock()
	epoch := c.epoch
	if out, ok := c.cache[key]; ok {
		c.mu.RUnlock()
		return out, nil
	}
	c.mu.RUnlock()

	loaded, err := loader()
	if err != nil {
		return nil, err
	}
	if loaded != nil {
		entry := *loaded
		entry.CachedAt = time.Now().UTC()
		entry.Fingerprint = fingerprint
		loaded = &entry
		c.mu.Lock()
		if epoch == c.epoch {
			c.cache[key] = loaded
		}
		c.mu.Unlock()
	}
	return loaded, nil
}

// Invalidate clears cached entries for a project (all generations).
func (c *Cache) Invalidate(projectID string) {
	c.mu.Lock()
	c.epoch++
	maps.DeleteFunc(c.cache, func(key cacheKey, _ *CachedSkills) bool { return projectID == "" || key.project == projectID })
	c.mu.Unlock()
}

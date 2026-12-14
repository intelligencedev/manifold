package llm

import (
	"crypto/sha256"
	"sync"
)

// TokenScope is a tokenizer instance's identity. Use a new scope when changing
// provider or model. A key retains neither the SDK client nor the original text.
type TokenScope byte

type tokenKey struct {
	scope  *TokenScope
	digest [sha256.Size]byte
}

// TokenCache memoizes repeated counts within each tokenizer's lifetime.
type TokenCache struct {
	mu      sync.RWMutex
	entries map[tokenKey]int
}

const maxTokenEntries = 1024

// Get looks up a count previously measured by this tokenizer.
func (c *TokenCache) Get(scope *TokenScope, text string) (int, bool) {
	if c == nil || scope == nil {
		return 0, false
	}
	key := tokenKey{scope, sha256.Sum256([]byte(text))}
	c.mu.RLock()
	defer c.mu.RUnlock()
	n, ok := c.entries[key]
	return n, ok
}

// Set remembers a positive count. Dropping a full cache only costs a recount.
func (c *TokenCache) Set(scope *TokenScope, text string, count int) {
	if c == nil || scope == nil || count <= 0 {
		return
	}
	key := tokenKey{scope, sha256.Sum256([]byte(text))}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[tokenKey]int)
	}
	if len(c.entries) >= maxTokenEntries {
		clear(c.entries)
	}
	c.entries[key] = count
}

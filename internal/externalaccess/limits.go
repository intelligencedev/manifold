package externalaccess

import (
	"sync"
	"time"
)

type tokenBucket struct {
	tokens     float64
	maxTokens  float64
	refillRate float64
	last       time.Time
}

func (b *tokenBucket) allow(now time.Time) bool {
	if b.last.IsZero() {
		b.last = now
		b.tokens = b.maxTokens
	} else {
		elapsed := now.Sub(b.last).Seconds()
		if elapsed > 0 {
			b.tokens += elapsed * b.refillRate
			if b.tokens > b.maxTokens {
				b.tokens = b.maxTokens
			}
			b.last = now
		}
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens -= 1
	return true
}

// RateLimiter bounds both unauthenticated global requests and per-principal traffic.
type RateLimiter struct {
	mu           sync.Mutex
	now          func() time.Time
	global       tokenBucket
	perPrincipal map[string]*tokenBucket
	principalMax float64
	principalRPS float64
}

// NewRateLimiter constructs a limiter with sane localhost defaults.
func NewRateLimiter(globalRPS, globalBurst, principalRPS, principalBurst float64) *RateLimiter {
	if globalRPS <= 0 {
		globalRPS = 30
	}
	if globalBurst <= 0 {
		globalBurst = 60
	}
	if principalRPS <= 0 {
		principalRPS = 20
	}
	if principalBurst <= 0 {
		principalBurst = 40
	}
	return &RateLimiter{
		now: time.Now,
		global: tokenBucket{
			maxTokens:  globalBurst,
			refillRate: globalRPS,
		},
		perPrincipal: make(map[string]*tokenBucket),
		principalMax: principalBurst,
		principalRPS: principalRPS,
	}
}

// AllowGlobal enforces the pre-auth global request limit.
func (r *RateLimiter) AllowGlobal() bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.global.allow(r.now())
}

// AllowPrincipal enforces the authenticated per-principal request limit.
func (r *RateLimiter) AllowPrincipal(principalID string) bool {
	if r == nil {
		return true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.perPrincipal[principalID]
	if !ok {
		b = &tokenBucket{
			maxTokens:  r.principalMax,
			refillRate: r.principalRPS,
		}
		r.perPrincipal[principalID] = b
	}
	return b.allow(r.now())
}

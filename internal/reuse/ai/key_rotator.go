// Package ai provides a thread-safe API key rotation mechanism powered by gox/aix.
package ai

import (
	"errors"
	"sync"
	"time"

	"github.com/amarnathdbg101-coder/gox/aix"
)

var (
	ErrNoKeysConfigured = errors.New("no api keys configured for this provider")
	ErrAllKeysExhausted = errors.New("all api keys are currently rate limited or exhausted")
)

type KeyHealth struct {
	Key               string    `json:"key"`
	ConsecutiveErrors int       `json:"consecutive_errors"`
	IsRateLimited     bool      `json:"is_rate_limited"`
	RateLimitedUntil  time.Time `json:"rate_limited_until"`
	TotalCalls        int64     `json:"total_calls"`
	TotalSuccess      int64     `json:"total_success"`
}

// KeyRotator manages thread-safe round-robin API key rotation and health tracking
// backed by github.com/amarnathdbg101-coder/gox/aix.KeyRotator.
type KeyRotator struct {
	inner  *aix.KeyRotator
	mu     sync.Mutex
	health map[string]*KeyHealth
}

// NewKeyRotator initializes a new key rotator with the given keys.
func NewKeyRotator(keys []string) *KeyRotator {
	health := make(map[string]*KeyHealth, len(keys))
	for _, k := range keys {
		if k != "" {
			health[k] = &KeyHealth{Key: k}
		}
	}
	return &KeyRotator{
		inner:  aix.NewKeyRotator(keys),
		health: health,
	}
}

// HasKeys returns true if there is at least one key configured.
func (r *KeyRotator) HasKeys() bool {
	return r.inner.HasKeys()
}

// GetNextKey retrieves the next healthy, non-rate-limited key in round-robin sequence.
func (r *KeyRotator) GetNextKey() (string, error) {
	k, err := r.inner.Next()
	if errors.Is(err, aix.ErrNoProviders) {
		return "", ErrNoKeysConfigured
	}
	if errors.Is(err, aix.ErrAllKeysExhausted) {
		return k, ErrAllKeysExhausted
	}
	if k != "" {
		r.mu.Lock()
		if h, ok := r.health[k]; ok {
			h.TotalCalls++
			h.IsRateLimited = false
		}
		r.mu.Unlock()
	}
	return k, err
}

// MarkRateLimited sets a cooldown period for a key (e.g. after receiving HTTP 429).
func (r *KeyRotator) MarkRateLimited(key string, cooldown time.Duration) {
	r.inner.MarkRateLimited(key, cooldown)
	r.mu.Lock()
	if h, ok := r.health[key]; ok {
		h.IsRateLimited = true
		h.RateLimitedUntil = time.Now().Add(cooldown)
		h.ConsecutiveErrors++
	}
	r.mu.Unlock()
}

// MarkSuccess clears errors on a key after a successful response.
func (r *KeyRotator) MarkSuccess(key string) {
	r.inner.MarkSuccess(key)
	r.mu.Lock()
	if h, ok := r.health[key]; ok {
		h.ConsecutiveErrors = 0
		h.IsRateLimited = false
		h.TotalSuccess++
	}
	r.mu.Unlock()
}

// MarkError records a general error for a key. If error threshold is met, puts key on short cooldown.
func (r *KeyRotator) MarkError(key string) {
	r.mu.Lock()
	h, ok := r.health[key]
	if ok {
		h.ConsecutiveErrors++
		if h.ConsecutiveErrors >= 3 {
			h.IsRateLimited = true
			h.RateLimitedUntil = time.Now().Add(1 * time.Minute)
			r.mu.Unlock()
			r.inner.MarkRateLimited(key, 1*time.Minute)
			return
		}
	}
	r.mu.Unlock()
}

// KeyCount returns total active keys configured.
func (r *KeyRotator) KeyCount() int {
	return r.inner.KeyCount()
}

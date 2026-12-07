package reliability

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
)

// RateLimiterConfig holds configuration for rate limiting
type RateLimiterConfig struct {
	// Rate is the number of tokens added per second
	Rate float64
	// Burst is the maximum number of tokens that can be accumulated
	Burst int
	// WaitTimeout is the maximum time to wait for a token (0 means don't wait)
	WaitTimeout time.Duration
}

// DefaultRateLimiterConfig returns a default configuration
func DefaultRateLimiterConfig() *RateLimiterConfig {
	return &RateLimiterConfig{
		Rate:        100,  // 100 requests per second
		Burst:       200,  // Allow bursts of up to 200 requests
		WaitTimeout: 5 * time.Second,
	}
}

// ErrRateLimitExceeded is returned when the rate limit is exceeded
var ErrRateLimitExceeded = errors.New("rate limit exceeded")

// TokenBucket implements the token bucket algorithm for rate limiting
type TokenBucket struct {
	config       *RateLimiterConfig
	tokens       float64
	lastRefill   time.Time
	mu           sync.Mutex
	name         string
	rejectedCount uint64
	allowedCount  uint64
}

// NewTokenBucket creates a new token bucket rate limiter
func NewTokenBucket(name string, config *RateLimiterConfig) *RateLimiter {
	if config == nil {
		config = DefaultRateLimiterConfig()
	}

	return &RateLimiter{
		name:   name,
		config: config,
		bucket: &TokenBucket{
			config:     config,
			tokens:     float64(config.Burst),
			lastRefill: time.Now(),
			name:       name,
		},
	}
}

// RateLimiter is the main rate limiter struct
type RateLimiter struct {
	name   string
	config *RateLimiterConfig
	bucket *TokenBucket
}

// Allow checks if a request should be allowed based on the rate limit
func (rl *RateLimiter) Allow() bool {
	return rl.bucket.take(1) == nil
}

// Wait waits for permission to proceed, up to the configured timeout
func (rl *RateLimiter) Wait(ctx context.Context) error {
	return rl.bucket.waitN(ctx, 1, rl.config.WaitTimeout)
}

// Take attempts to take n tokens from the bucket
func (rl *RateLimiter) Take(n int) error {
	return rl.bucket.take(n)
}

// WaitN waits for n tokens, up to the configured timeout
func (rl *RateLimiter) WaitN(ctx context.Context, n int) error {
	return rl.bucket.waitN(ctx, n, rl.config.WaitTimeout)
}

// take attempts to take n tokens from the bucket
func (tb *TokenBucket) take(n int) error {
	tb.mu.Lock()
	defer tb.mu.Unlock()

	tb.refill()

	if tb.tokens >= float64(n) {
		tb.tokens -= float64(n)
		tb.allowedCount++
		return nil
	}

	tb.rejectedCount++
	log.Debugf("[RateLimiter:%s] Rate limit exceeded (tokens: %.2f, needed: %d)", tb.name, tb.tokens, n)
	return ErrRateLimitExceeded
}

// waitN waits for n tokens to become available
func (tb *TokenBucket) waitN(ctx context.Context, n int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		// Try to take tokens
		if err := tb.take(n); err == nil {
			return nil
		}

		// Check if we've exceeded the timeout
		if time.Now().After(deadline) {
			return ErrRateLimitExceeded
		}

		// Check context cancellation
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			// Continue waiting
		}
	}
}

// refill adds tokens to the bucket based on elapsed time
func (tb *TokenBucket) refill() {
	now := time.Now()
	elapsed := now.Sub(tb.lastRefill)
	tb.lastRefill = now

	// Calculate tokens to add based on elapsed time and rate
	tokensToAdd := elapsed.Seconds() * tb.config.Rate
	tb.tokens += tokensToAdd

	// Cap at burst size
	if tb.tokens > float64(tb.config.Burst) {
		tb.tokens = float64(tb.config.Burst)
	}
}

// Stats returns current rate limiter statistics
type RateLimiterStats struct {
	Name           string
	AvailableTokens float64
	MaxTokens      int
	RejectedCount  uint64
	AllowedCount   uint64
	RejectionRate  float64 // Percentage of rejected requests
}

// GetStats returns current statistics
func (rl *RateLimiter) GetStats() RateLimiterStats {
	rl.bucket.mu.Lock()
	defer rl.bucket.mu.Unlock()

	rl.bucket.refill()

	total := rl.bucket.allowedCount + rl.bucket.rejectedCount
	rejectionRate := 0.0
	if total > 0 {
		rejectionRate = float64(rl.bucket.rejectedCount) / float64(total) * 100
	}

	return RateLimiterStats{
		Name:           rl.name,
		AvailableTokens: rl.bucket.tokens,
		MaxTokens:      rl.config.Burst,
		RejectedCount:  rl.bucket.rejectedCount,
		AllowedCount:   rl.bucket.allowedCount,
		RejectionRate:  rejectionRate,
	}
}

// Reset resets the rate limiter statistics
func (rl *RateLimiter) Reset() {
	rl.bucket.mu.Lock()
	defer rl.bucket.mu.Unlock()

	rl.bucket.tokens = float64(rl.config.Burst)
	rl.bucket.lastRefill = time.Now()
	rl.bucket.rejectedCount = 0
	rl.bucket.allowedCount = 0
}

// PerClientRateLimiter maintains separate rate limiters for each client
type PerClientRateLimiter struct {
	config    *RateLimiterConfig
	limiters  map[string]*RateLimiter
	mu        sync.RWMutex
	maxClients int
}

// NewPerClientRateLimiter creates a rate limiter that tracks clients separately
func NewPerClientRateLimiter(config *RateLimiterConfig, maxClients int) *PerClientRateLimiter {
	if config == nil {
		config = DefaultRateLimiterConfig()
	}

	return &PerClientRateLimiter{
		config:    config,
		limiters:  make(map[string]*RateLimiter),
		maxClients: maxClients,
	}
}

// Allow checks if a request from the given client should be allowed
func (pcrl *PerClientRateLimiter) Allow(clientID string) bool {
	limiter := pcrl.getLimiter(clientID)
	if limiter == nil {
		// Too many clients, reject
		return false
	}
	return limiter.Allow()
}

// Wait waits for permission for the given client
func (pcrl *PerClientRateLimiter) Wait(ctx context.Context, clientID string) error {
	limiter := pcrl.getLimiter(clientID)
	if limiter == nil {
		return ErrRateLimitExceeded
	}
	return limiter.Wait(ctx)
}

// getLimiter gets or creates a rate limiter for the given client
func (pcrl *PerClientRateLimiter) getLimiter(clientID string) *RateLimiter {
	// Try read lock first
	pcrl.mu.RLock()
	limiter, exists := pcrl.limiters[clientID]
	pcrl.mu.RUnlock()

	if exists {
		return limiter
	}

	// Need write lock to create new limiter
	pcrl.mu.Lock()
	defer pcrl.mu.Unlock()

	// Double-check after acquiring write lock
	limiter, exists = pcrl.limiters[clientID]
	if exists {
		return limiter
	}

	// Check if we've reached max clients
	if len(pcrl.limiters) >= pcrl.maxClients {
		log.Warnf("[PerClientRateLimiter] Max clients reached (%d), rejecting new client: %s",
			pcrl.maxClients, clientID)
		return nil
	}

	// Create new limiter for this client
	limiter = NewTokenBucket(clientID, pcrl.config)
	pcrl.limiters[clientID] = limiter

	log.Debugf("[PerClientRateLimiter] Created rate limiter for client: %s", clientID)
	return limiter
}

// RemoveClient removes a client's rate limiter
func (pcrl *PerClientRateLimiter) RemoveClient(clientID string) {
	pcrl.mu.Lock()
	defer pcrl.mu.Unlock()

	delete(pcrl.limiters, clientID)
	log.Debugf("[PerClientRateLimiter] Removed rate limiter for client: %s", clientID)
}

// GetClientStats returns statistics for a specific client
func (pcrl *PerClientRateLimiter) GetClientStats(clientID string) *RateLimiterStats {
	pcrl.mu.RLock()
	limiter, exists := pcrl.limiters[clientID]
	pcrl.mu.RUnlock()

	if !exists {
		return nil
	}

	stats := limiter.GetStats()
	return &stats
}

// GetAllStats returns statistics for all clients
func (pcrl *PerClientRateLimiter) GetAllStats() map[string]RateLimiterStats {
	pcrl.mu.RLock()
	defer pcrl.mu.RUnlock()

	stats := make(map[string]RateLimiterStats, len(pcrl.limiters))
	for clientID, limiter := range pcrl.limiters {
		stats[clientID] = limiter.GetStats()
	}

	return stats
}

// ClientCount returns the current number of tracked clients
func (pcrl *PerClientRateLimiter) ClientCount() int {
	pcrl.mu.RLock()
	defer pcrl.mu.RUnlock()
	return len(pcrl.limiters)
}

// Cleanup removes idle clients that haven't been used recently
func (pcrl *PerClientRateLimiter) Cleanup(idleTimeout time.Duration) int {
	pcrl.mu.Lock()
	defer pcrl.mu.Unlock()

	removed := 0
	now := time.Now()

	for clientID, limiter := range pcrl.limiters {
		limiter.bucket.mu.Lock()
		lastUsed := limiter.bucket.lastRefill
		limiter.bucket.mu.Unlock()

		if now.Sub(lastUsed) > idleTimeout {
			delete(pcrl.limiters, clientID)
			removed++
		}
	}

	if removed > 0 {
		log.Infof("[PerClientRateLimiter] Cleaned up %d idle clients", removed)
	}

	return removed
}

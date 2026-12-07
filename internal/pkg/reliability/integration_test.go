package reliability

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestCircuitBreakerWithRetry tests circuit breaker and retry logic working together
func TestCircuitBreakerWithRetry(t *testing.T) {
	cb := NewCircuitBreaker("test-integration", &CircuitBreakerConfig{
		MaxFailures:  3,
		Timeout:      200 * time.Millisecond,
		MaxSuccesses: 2,
	})

	retryConfig := &RetryConfig{
		MaxAttempts:  5,
		InitialDelay: 10 * time.Millisecond,
		MaxDelay:     100 * time.Millisecond,
		Multiplier:   2.0,
		Jitter:       false,
	}

	attempts := 0
	failuresBeforeSuccess := 8

	ctx := context.Background()

	err := Retry(ctx, retryConfig, func(ctx context.Context) error {
		attempts++

		// Simulate a service that fails initially but recovers
		if attempts < failuresBeforeSuccess {
			return cb.Call(ctx, func(ctx context.Context) error {
				return errors.New("service unavailable")
			})
		}

		// Service recovered
		return cb.Call(ctx, func(ctx context.Context) error {
			return nil
		})
	})

	if err != nil {
		t.Logf("Integration test completed with error: %v after %d attempts", err, attempts)
	}

	stats := cb.GetStats()
	t.Logf("Circuit breaker stats: State=%s, Failures=%d, Successes=%d",
		stats.State, stats.Failures, stats.Successes)
}

// TestRateLimiterWithCircuitBreaker tests rate limiting with circuit breaker protection
func TestRateLimiterWithCircuitBreaker(t *testing.T) {
	rl := NewTokenBucket("test-rl", &RateLimiterConfig{
		Rate:        10,  // 10 per second
		Burst:       5,   // Max 5 burst
		WaitTimeout: 1 * time.Second,
	})

	cb := NewCircuitBreaker("test-cb", &CircuitBreakerConfig{
		MaxFailures:  3,
		Timeout:      100 * time.Millisecond,
		MaxSuccesses: 2,
	})

	ctx := context.Background()
	successCount := 0
	rateLimitCount := 0
	circuitOpenCount := 0

	// Simulate burst of requests
	for i := 0; i < 20; i++ {
		// Check rate limit first
		if !rl.Allow() {
			rateLimitCount++
			continue
		}

		// Then check circuit breaker
		err := cb.Call(ctx, func(ctx context.Context) error {
			// Simulate some failures to trip circuit
			if i >= 10 && i < 13 {
				return errors.New("backend error")
			}
			successCount++
			return nil
		})

		if err == ErrCircuitOpen {
			circuitOpenCount++
		}
	}

	t.Logf("Results: Success=%d, RateLimited=%d, CircuitOpen=%d",
		successCount, rateLimitCount, circuitOpenCount)

	if rateLimitCount == 0 {
		t.Error("Expected some requests to be rate limited")
	}

	rlStats := rl.GetStats()
	t.Logf("Rate limiter stats: Allowed=%d, Rejected=%d, Rate=%.2f%%",
		rlStats.AllowedCount, rlStats.RejectedCount, rlStats.RejectionRate)
}

// TestPerClientRateLimiterConcurrent tests per-client rate limiting under concurrent load
func TestPerClientRateLimiterConcurrent(t *testing.T) {
	pcrl := NewPerClientRateLimiter(&RateLimiterConfig{
		Rate:        100,
		Burst:       10,
		WaitTimeout: 1 * time.Second,
	}, 5) // Max 5 clients

	var wg sync.WaitGroup
	clientCounts := make(map[string]int)
	var mu sync.Mutex

	// Simulate 10 clients making requests concurrently
	for clientID := 1; clientID <= 10; clientID++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			clientName := string(rune('A' + id - 1))

			allowed := 0
			denied := 0

			// Each client makes 20 requests
			for i := 0; i < 20; i++ {
				if pcrl.Allow(clientName) {
					allowed++
				} else {
					denied++
				}
			}

			mu.Lock()
			clientCounts[clientName] = allowed
			mu.Unlock()
		}(clientID)
	}

	wg.Wait()

	// Check that max clients limit was enforced
	trackedClients := pcrl.ClientCount()
	if trackedClients > 5 {
		t.Errorf("Client count = %d, should not exceed max of 5", trackedClients)
	}

	t.Logf("Tracked clients: %d", trackedClients)
	for client, count := range clientCounts {
		t.Logf("Client %s: %d requests allowed", client, count)
	}

	// Verify some clients were rejected due to max limit
	// clientCounts will have all 10 clients since they all tried to make requests
	// But only 5 clients should have non-zero counts (the ones that were accepted)
	allowedClients := 0
	for _, count := range clientCounts {
		if count > 0 {
			allowedClients++
		}
	}

	if allowedClients > 5 {
		t.Errorf("Expected at most 5 clients to be allowed, got %d", allowedClients)
	}
}

// TestRetryWithBackoff tests exponential backoff behavior
func TestRetryWithBackoff(t *testing.T) {
	config := &RetryConfig{
		MaxAttempts:  4,
		InitialDelay: 50 * time.Millisecond,
		MaxDelay:     500 * time.Millisecond,
		Multiplier:   2.0,
		Jitter:       false,
	}

	attempts := 0
	attemptTimes := []time.Time{}

	ctx := context.Background()
	start := time.Now()

	err := Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		attemptTimes = append(attemptTimes, time.Now())

		if attempts < 3 {
			return errors.New("temporary failure")
		}
		return nil
	})

	duration := time.Since(start)

	if err != nil {
		t.Errorf("Retry() error = %v, want nil", err)
	}

	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}

	// Verify exponential backoff delays
	if len(attemptTimes) >= 2 {
		delay1 := attemptTimes[1].Sub(attemptTimes[0])
		t.Logf("Delay between attempt 1 and 2: %v (expected ~50ms)", delay1)

		if len(attemptTimes) >= 3 {
			delay2 := attemptTimes[2].Sub(attemptTimes[1])
			t.Logf("Delay between attempt 2 and 3: %v (expected ~100ms)", delay2)

			// Delay 2 should be roughly 2x delay 1
			if delay2 < delay1 {
				t.Errorf("Second delay (%v) should be >= first delay (%v)", delay2, delay1)
			}
		}
	}

	t.Logf("Total duration: %v for %d attempts", duration, attempts)
}

// TestErrorClassification tests error classification helpers
func TestErrorClassification(t *testing.T) {
	testCases := []struct {
		name           string
		err            error
		expectNetwork  bool
		expectTimeout  bool
		expectTemporary bool
	}{
		{
			name:           "connection refused",
			err:            errors.New("connection refused"),
			expectNetwork:  true,
			expectTimeout:  false,
			expectTemporary: true,
		},
		{
			name:           "timeout",
			err:            errors.New("i/o timeout"),
			expectNetwork:  true,
			expectTimeout:  true,
			expectTemporary: true,
		},
		{
			name:           "context deadline exceeded",
			err:            errors.New("context deadline exceeded"),
			expectNetwork:  false,
			expectTimeout:  true,
			expectTemporary: true,
		},
		{
			name:           "other error",
			err:            errors.New("permission denied"),
			expectNetwork:  false,
			expectTimeout:  false,
			expectTemporary: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			isNetwork := IsNetworkError(tc.err)
			isTimeout := IsTimeoutError(tc.err)
			isTemporary := IsTemporary(tc.err)

			if isNetwork != tc.expectNetwork {
				t.Errorf("IsNetworkError() = %v, want %v", isNetwork, tc.expectNetwork)
			}
			if isTimeout != tc.expectTimeout {
				t.Errorf("IsTimeoutError() = %v, want %v", isTimeout, tc.expectTimeout)
			}
			if isTemporary != tc.expectTemporary {
				t.Errorf("IsTemporary() = %v, want %v", isTemporary, tc.expectTemporary)
			}
		})
	}
}

// TestCircuitBreakerRecoveryWithRetry tests circuit breaker recovery using retry logic
func TestCircuitBreakerRecoveryWithRetry(t *testing.T) {
	cb := NewCircuitBreaker("recovery-test", &CircuitBreakerConfig{
		MaxFailures:  2,
		Timeout:      100 * time.Millisecond,
		MaxSuccesses: 2,
	})

	retryConfig := &RetryConfig{
		MaxAttempts:  10,
		InitialDelay: 50 * time.Millisecond,
		MaxDelay:     200 * time.Millisecond,
		Multiplier:   1.5,
		Jitter:       false,
		RetryableErrors: func(err error) bool {
			// Don't retry on circuit open, wait for it to recover
			return err != ErrCircuitOpen
		},
	}

	callCount := 0
	ctx := context.Background()

	// Simulate a service that fails, causing circuit to open, then recovers
	err := Retry(ctx, retryConfig, func(ctx context.Context) error {
		callCount++

		return cb.Call(ctx, func(ctx context.Context) error {
			// Fail first 2 calls to trip circuit
			if callCount <= 2 {
				return errors.New("service down")
			}

			// After circuit trips and reopens, start succeeding
			if callCount > 2 && cb.GetStats().State != StateOpen {
				return nil
			}

			// While circuit is open, report that to caller
			return errors.New("waiting for recovery")
		})
	})

	if err != nil {
		t.Logf("Test completed with error: %v after %d calls", err, callCount)
	}

	stats := cb.GetStats()
	t.Logf("Final circuit breaker state: %s, Total calls: %d", stats.State, callCount)
	t.Logf("Failures: %d, Successes: %d, Last state change: %v ago",
		stats.Failures, stats.Successes, time.Since(stats.LastStateChange))
}

// BenchmarkIntegratedSystem benchmarks all reliability features working together
func BenchmarkIntegratedSystem(b *testing.B) {
	rl := NewTokenBucket("bench-rl", DefaultRateLimiterConfig())
	cb := NewCircuitBreaker("bench-cb", &CircuitBreakerConfig{
		MaxFailures:  5,
		Timeout:      1 * time.Second,
		MaxSuccesses: 2,
	})
	retryConfig := DefaultRetryConfig()

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Rate limit check
		if !rl.Allow() {
			continue
		}

		// Circuit breaker protection with retry
		Retry(ctx, retryConfig, func(ctx context.Context) error {
			return cb.Call(ctx, func(ctx context.Context) error {
				// Simulate work
				return nil
			})
		})
	}
}

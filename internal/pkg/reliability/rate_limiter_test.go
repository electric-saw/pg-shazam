package reliability

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestNewTokenBucket(t *testing.T) {
	config := DefaultRateLimiterConfig()
	rl := NewTokenBucket("test", config)

	if rl == nil {
		t.Fatal("NewTokenBucket returned nil")
	}

	if rl.name != "test" {
		t.Errorf("name = %v, want test", rl.name)
	}

	stats := rl.GetStats()
	if stats.MaxTokens != config.Burst {
		t.Errorf("MaxTokens = %d, want %d", stats.MaxTokens, config.Burst)
	}
}

func TestRateLimiterAllow(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  10,   // 10 per second
		Burst: 5,    // Max 5 tokens
		WaitTimeout: 1 * time.Second,
	}

	rl := NewTokenBucket("test", config)

	// Should allow first 5 requests (burst)
	for i := 0; i < 5; i++ {
		if !rl.Allow() {
			t.Errorf("Request %d should be allowed", i)
		}
	}

	// 6th request should be denied (no tokens left)
	if rl.Allow() {
		t.Error("Request 6 should be denied")
	}
}

func TestRateLimiterRefill(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  100,  // 100 per second = 1 token every 10ms
		Burst: 5,
		WaitTimeout: 1 * time.Second,
	}

	rl := NewTokenBucket("test", config)

	// Exhaust tokens
	for i := 0; i < 5; i++ {
		rl.Allow()
	}

	// Should be denied
	if rl.Allow() {
		t.Error("Should be denied after burst exhausted")
	}

	// Wait for refill (100ms should give us ~10 tokens)
	time.Sleep(100 * time.Millisecond)

	// Should be allowed now (tokens refilled)
	if !rl.Allow() {
		t.Error("Should be allowed after refill")
	}
}

func TestRateLimiterWait(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  50,   // 50 per second
		Burst: 2,
		WaitTimeout: 200 * time.Millisecond,
	}

	rl := NewTokenBucket("test", config)
	ctx := context.Background()

	// Exhaust tokens
	rl.Allow()
	rl.Allow()

	// Wait should succeed (tokens will refill)
	start := time.Now()
	err := rl.Wait(ctx)
	duration := time.Since(start)

	if err != nil {
		t.Errorf("Wait() error = %v, want nil", err)
	}

	// Should have waited some time for refill
	if duration < 10*time.Millisecond {
		t.Errorf("Wait duration = %v, should be > 10ms", duration)
	}
}

func TestRateLimiterWaitTimeout(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  1,    // Very slow refill
		Burst: 1,
		WaitTimeout: 50 * time.Millisecond,
	}

	rl := NewTokenBucket("test", config)
	ctx := context.Background()

	// Exhaust token
	rl.Allow()

	// Wait should timeout (refill too slow)
	err := rl.Wait(ctx)

	if err != ErrRateLimitExceeded {
		t.Errorf("Wait() error = %v, want ErrRateLimitExceeded", err)
	}
}

func TestRateLimiterWaitContextCancellation(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  1,
		Burst: 1,
		WaitTimeout: 5 * time.Second,
	}

	rl := NewTokenBucket("test", config)
	ctx, cancel := context.WithCancel(context.Background())

	// Exhaust token
	rl.Allow()

	// Cancel context after 50ms
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	// Wait should be cancelled
	err := rl.Wait(ctx)

	if err != context.Canceled {
		t.Errorf("Wait() error = %v, want context.Canceled", err)
	}
}

func TestRateLimiterTakeN(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  100,
		Burst: 10,
		WaitTimeout: 1 * time.Second,
	}

	rl := NewTokenBucket("test", config)

	// Take 5 tokens
	err := rl.Take(5)
	if err != nil {
		t.Errorf("Take(5) error = %v, want nil", err)
	}

	// Take another 5 tokens
	err = rl.Take(5)
	if err != nil {
		t.Errorf("Take(5) error = %v, want nil", err)
	}

	// Try to take 1 more (should fail)
	err = rl.Take(1)
	if err != ErrRateLimitExceeded {
		t.Errorf("Take(1) error = %v, want ErrRateLimitExceeded", err)
	}
}

func TestRateLimiterStats(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  100,
		Burst: 5,
		WaitTimeout: 1 * time.Second,
	}

	rl := NewTokenBucket("test", config)

	// Make some requests
	rl.Allow() // Allowed
	rl.Allow() // Allowed
	rl.Allow() // Allowed
	rl.Allow() // Allowed
	rl.Allow() // Allowed
	rl.Allow() // Denied (no tokens)
	rl.Allow() // Denied

	stats := rl.GetStats()

	if stats.Name != "test" {
		t.Errorf("stats.Name = %v, want test", stats.Name)
	}

	if stats.AllowedCount != 5 {
		t.Errorf("stats.AllowedCount = %d, want 5", stats.AllowedCount)
	}

	if stats.RejectedCount != 2 {
		t.Errorf("stats.RejectedCount = %d, want 2", stats.RejectedCount)
	}

	expectedRate := float64(2) / float64(7) * 100 // ~28.57%
	if stats.RejectionRate < expectedRate-1 || stats.RejectionRate > expectedRate+1 {
		t.Errorf("stats.RejectionRate = %.2f, want ~%.2f", stats.RejectionRate, expectedRate)
	}
}

func TestRateLimiterReset(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  100,
		Burst: 5,
		WaitTimeout: 1 * time.Second,
	}

	rl := NewTokenBucket("test", config)

	// Exhaust tokens and track stats
	for i := 0; i < 10; i++ {
		rl.Allow()
	}

	stats := rl.GetStats()
	if stats.AllowedCount == 0 {
		t.Error("Should have some allowed requests before reset")
	}

	// Reset
	rl.Reset()

	stats = rl.GetStats()
	if stats.AllowedCount != 0 {
		t.Errorf("stats.AllowedCount after reset = %d, want 0", stats.AllowedCount)
	}

	if stats.RejectedCount != 0 {
		t.Errorf("stats.RejectedCount after reset = %d, want 0", stats.RejectedCount)
	}

	// Should have full burst available
	if stats.AvailableTokens < float64(config.Burst)-0.1 {
		t.Errorf("stats.AvailableTokens after reset = %.2f, want ~%d", stats.AvailableTokens, config.Burst)
	}
}

func TestRateLimiterConcurrency(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  1000, // High rate for testing
		Burst: 100,
		WaitTimeout: 1 * time.Second,
	}

	rl := NewTokenBucket("test", config)

	var wg sync.WaitGroup
	allowed := 0
	denied := 0
	var mu sync.Mutex

	// Run 200 concurrent requests
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()

			if rl.Allow() {
				mu.Lock()
				allowed++
				mu.Unlock()
			} else {
				mu.Lock()
				denied++
				mu.Unlock()
			}
		}()
	}

	wg.Wait()

	if allowed+denied != 200 {
		t.Errorf("Total requests = %d, want 200", allowed+denied)
	}

	// Should allow roughly burst size (100) initially
	if allowed < 90 || allowed > 110 {
		t.Logf("Allowed: %d, Denied: %d", allowed, denied)
	}
}

func TestPerClientRateLimiter(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  10,
		Burst: 5,
		WaitTimeout: 1 * time.Second,
	}

	pcrl := NewPerClientRateLimiter(config, 10)

	// Client 1 requests
	for i := 0; i < 5; i++ {
		if !pcrl.Allow("client1") {
			t.Errorf("Client1 request %d should be allowed", i)
		}
	}

	// Client 1 exhausted, should be denied
	if pcrl.Allow("client1") {
		t.Error("Client1 should be denied after burst")
	}

	// Client 2 should still have tokens
	if !pcrl.Allow("client2") {
		t.Error("Client2 first request should be allowed")
	}

	if pcrl.ClientCount() != 2 {
		t.Errorf("ClientCount = %d, want 2", pcrl.ClientCount())
	}
}

func TestPerClientRateLimiterMaxClients(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  10,
		Burst: 5,
		WaitTimeout: 1 * time.Second,
	}

	pcrl := NewPerClientRateLimiter(config, 2) // Max 2 clients

	// Add 2 clients
	pcrl.Allow("client1")
	pcrl.Allow("client2")

	if pcrl.ClientCount() != 2 {
		t.Errorf("ClientCount = %d, want 2", pcrl.ClientCount())
	}

	// Try to add 3rd client - should be rejected
	if pcrl.Allow("client3") {
		t.Error("Client3 should be rejected (max clients reached)")
	}

	if pcrl.ClientCount() != 2 {
		t.Errorf("ClientCount = %d, should still be 2", pcrl.ClientCount())
	}
}

func TestPerClientRateLimiterRemoveClient(t *testing.T) {
	config := DefaultRateLimiterConfig()
	pcrl := NewPerClientRateLimiter(config, 10)

	// Add a client
	pcrl.Allow("client1")

	if pcrl.ClientCount() != 1 {
		t.Errorf("ClientCount = %d, want 1", pcrl.ClientCount())
	}

	// Remove client
	pcrl.RemoveClient("client1")

	if pcrl.ClientCount() != 0 {
		t.Errorf("ClientCount after removal = %d, want 0", pcrl.ClientCount())
	}
}

func TestPerClientRateLimiterGetClientStats(t *testing.T) {
	config := DefaultRateLimiterConfig()
	pcrl := NewPerClientRateLimiter(config, 10)

	// Add a client and make requests
	pcrl.Allow("client1")
	pcrl.Allow("client1")

	stats := pcrl.GetClientStats("client1")
	if stats == nil {
		t.Fatal("GetClientStats returned nil for existing client")
	}

	if stats.AllowedCount < 2 {
		t.Errorf("stats.AllowedCount = %d, want >= 2", stats.AllowedCount)
	}

	// Non-existent client
	stats = pcrl.GetClientStats("nonexistent")
	if stats != nil {
		t.Error("GetClientStats should return nil for non-existent client")
	}
}

func TestPerClientRateLimiterGetAllStats(t *testing.T) {
	config := DefaultRateLimiterConfig()
	pcrl := NewPerClientRateLimiter(config, 10)

	// Add multiple clients
	pcrl.Allow("client1")
	pcrl.Allow("client2")
	pcrl.Allow("client3")

	allStats := pcrl.GetAllStats()

	if len(allStats) != 3 {
		t.Errorf("GetAllStats returned %d clients, want 3", len(allStats))
	}

	for clientID, stats := range allStats {
		if stats.Name != clientID {
			t.Errorf("Stats for %s has name %s", clientID, stats.Name)
		}
	}
}

func TestPerClientRateLimiterCleanup(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  10,
		Burst: 5,
		WaitTimeout: 1 * time.Second,
	}

	pcrl := NewPerClientRateLimiter(config, 10)

	// Add clients
	pcrl.Allow("client1")
	pcrl.Allow("client2")

	// Wait for them to become idle
	time.Sleep(50 * time.Millisecond)

	// Add a recent client
	pcrl.Allow("client3")

	// Cleanup idle clients (older than 40ms)
	removed := pcrl.Cleanup(40 * time.Millisecond)

	// Should remove client1 and client2, but not client3
	if removed != 2 {
		t.Errorf("Cleanup removed %d clients, want 2", removed)
	}

	if pcrl.ClientCount() != 1 {
		t.Errorf("ClientCount after cleanup = %d, want 1", pcrl.ClientCount())
	}
}

func TestPerClientRateLimiterWait(t *testing.T) {
	config := &RateLimiterConfig{
		Rate:  100,
		Burst: 2,
		WaitTimeout: 100 * time.Millisecond,
	}

	pcrl := NewPerClientRateLimiter(config, 10)
	ctx := context.Background()

	// Exhaust tokens for client1
	pcrl.Allow("client1")
	pcrl.Allow("client1")

	// Wait should succeed (tokens refill)
	err := pcrl.Wait(ctx, "client1")
	if err != nil {
		t.Errorf("Wait() error = %v, want nil", err)
	}
}

// Benchmark tests
func BenchmarkRateLimiterAllow(b *testing.B) {
	config := DefaultRateLimiterConfig()
	rl := NewTokenBucket("bench", config)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rl.Allow()
	}
}

func BenchmarkRateLimiterAllowContended(b *testing.B) {
	config := DefaultRateLimiterConfig()
	rl := NewTokenBucket("bench", config)

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			rl.Allow()
		}
	})
}

func BenchmarkPerClientRateLimiterAllow(b *testing.B) {
	config := DefaultRateLimiterConfig()
	pcrl := NewPerClientRateLimiter(config, 1000)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clientID := "client1"
		pcrl.Allow(clientID)
	}
}

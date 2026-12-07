package proxy

import (
	"sync"
	"testing"
)

func TestNewBufferPool(t *testing.T) {
	pool := NewBufferPool()
	if pool == nil {
		t.Fatal("Expected non-nil buffer pool")
	}
	if pool.smallPool == nil || pool.mediumPool == nil || pool.largePool == nil {
		t.Error("Expected all pools to be initialized")
	}
}

func TestBufferPoolSmallBuffer(t *testing.T) {
	pool := NewBufferPool()

	// Get small buffer
	buf := pool.Get(1024) // 1KB
	if len(buf) != 1024 {
		t.Errorf("Expected buffer length 1024, got %d", len(buf))
	}
	if cap(buf) != SmallBufferSize {
		t.Errorf("Expected buffer capacity %d, got %d", SmallBufferSize, cap(buf))
	}

	// Return buffer
	pool.Put(buf)

	stats := pool.GetStats()
	if stats.SmallGets != 1 {
		t.Errorf("Expected 1 small get, got %d", stats.SmallGets)
	}
	if stats.SmallPuts != 1 {
		t.Errorf("Expected 1 small put, got %d", stats.SmallPuts)
	}
}

func TestBufferPoolMediumBuffer(t *testing.T) {
	pool := NewBufferPool()

	// Get medium buffer
	buf := pool.Get(32 * 1024) // 32KB
	if len(buf) != 32*1024 {
		t.Errorf("Expected buffer length %d, got %d", 32*1024, len(buf))
	}
	if cap(buf) != MediumBufferSize {
		t.Errorf("Expected buffer capacity %d, got %d", MediumBufferSize, cap(buf))
	}

	pool.Put(buf)

	stats := pool.GetStats()
	if stats.MediumGets != 1 {
		t.Errorf("Expected 1 medium get, got %d", stats.MediumGets)
	}
	if stats.MediumPuts != 1 {
		t.Errorf("Expected 1 medium put, got %d", stats.MediumPuts)
	}
}

func TestBufferPoolLargeBuffer(t *testing.T) {
	pool := NewBufferPool()

	// Get large buffer
	buf := pool.Get(512 * 1024) // 512KB
	if len(buf) != 512*1024 {
		t.Errorf("Expected buffer length %d, got %d", 512*1024, len(buf))
	}
	if cap(buf) != LargeBufferSize {
		t.Errorf("Expected buffer capacity %d, got %d", LargeBufferSize, cap(buf))
	}

	pool.Put(buf)

	stats := pool.GetStats()
	if stats.LargeGets != 1 {
		t.Errorf("Expected 1 large get, got %d", stats.LargeGets)
	}
	if stats.LargePuts != 1 {
		t.Errorf("Expected 1 large put, got %d", stats.LargePuts)
	}
}

func TestBufferPoolOversizedBuffer(t *testing.T) {
	pool := NewBufferPool()

	// Get buffer larger than largest pool
	size := 2 * 1024 * 1024 // 2MB
	buf := pool.Get(size)
	if len(buf) != size {
		t.Errorf("Expected buffer length %d, got %d", size, len(buf))
	}

	// This should trigger an allocation
	stats := pool.GetStats()
	if stats.Allocations != 1 {
		t.Errorf("Expected 1 allocation, got %d", stats.Allocations)
	}

	// Put it back (should be a no-op for oversized buffers)
	pool.Put(buf)
}

func TestBufferPoolReuse(t *testing.T) {
	pool := NewBufferPool()

	// Get and return multiple times
	for i := 0; i < 5; i++ {
		buf := pool.Get(2048)
		if len(buf) != 2048 {
			t.Errorf("Expected buffer length 2048, got %d", len(buf))
		}
		pool.Put(buf)
	}

	stats := pool.GetStats()
	if stats.SmallGets != 5 {
		t.Errorf("Expected 5 small gets, got %d", stats.SmallGets)
	}
	if stats.SmallPuts != 5 {
		t.Errorf("Expected 5 small puts, got %d", stats.SmallPuts)
	}
	if stats.GetSmallPoolUsage() != 0 {
		t.Errorf("Expected 0 small buffers in use, got %d", stats.GetSmallPoolUsage())
	}
}

func TestBufferPoolSizeSelection(t *testing.T) {
	pool := NewBufferPool()

	testCases := []struct {
		requestSize  int
		expectedPool string
	}{
		{100, "small"},
		{SmallBufferSize, "small"},
		{SmallBufferSize + 1, "medium"},
		{MediumBufferSize, "medium"},
		{MediumBufferSize + 1, "large"},
		{LargeBufferSize, "large"},
		{LargeBufferSize + 1, "allocation"},
	}

	for _, tc := range testCases {
		buf := pool.Get(tc.requestSize)
		if len(buf) != tc.requestSize {
			t.Errorf("For size %d: expected length %d, got %d", tc.requestSize, tc.requestSize, len(buf))
		}
		pool.Put(buf)
	}

	stats := pool.GetStats()
	if stats.SmallGets != 2 {
		t.Errorf("Expected 2 small gets, got %d", stats.SmallGets)
	}
	if stats.MediumGets != 2 {
		t.Errorf("Expected 2 medium gets, got %d", stats.MediumGets)
	}
	if stats.LargeGets != 2 {
		t.Errorf("Expected 2 large gets, got %d", stats.LargeGets)
	}
	if stats.Allocations != 1 {
		t.Errorf("Expected 1 allocation, got %d", stats.Allocations)
	}
}

func TestBufferPoolConcurrency(t *testing.T) {
	pool := NewBufferPool()
	concurrency := 100
	iterations := 100

	var wg sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// Mix of different sizes
			sizes := []int{1024, 32 * 1024, 512 * 1024}
			for j := 0; j < iterations; j++ {
				size := sizes[j%len(sizes)]
				buf := pool.Get(size)
				if len(buf) != size {
					t.Errorf("Goroutine %d: expected length %d, got %d", id, size, len(buf))
				}
				// Simulate some work
				buf[0] = byte(id)
				pool.Put(buf)
			}
		}(i)
	}

	wg.Wait()

	stats := pool.GetStats()
	totalOps := uint64(concurrency * iterations)
	expectedPerSize := totalOps / 3 // We use 3 different sizes

	// Allow some variance due to modulo distribution
	tolerance := uint64(concurrency)
	if stats.SmallGets < expectedPerSize-tolerance || stats.SmallGets > expectedPerSize+tolerance {
		t.Errorf("Expected ~%d small gets, got %d", expectedPerSize, stats.SmallGets)
	}
	if stats.MediumGets < expectedPerSize-tolerance || stats.MediumGets > expectedPerSize+tolerance {
		t.Errorf("Expected ~%d medium gets, got %d", expectedPerSize, stats.MediumGets)
	}
	if stats.LargeGets < expectedPerSize-tolerance || stats.LargeGets > expectedPerSize+tolerance {
		t.Errorf("Expected ~%d large gets, got %d", expectedPerSize, stats.LargeGets)
	}

	// All buffers should be returned
	if stats.GetTotalPoolUsage() != 0 {
		t.Errorf("Expected 0 buffers in use after concurrent test, got %d", stats.GetTotalPoolUsage())
	}
}

func TestBufferPoolPutNil(t *testing.T) {
	pool := NewBufferPool()
	// Should not panic
	pool.Put(nil)

	stats := pool.GetStats()
	if stats.SmallPuts != 0 {
		t.Error("Expected no puts for nil buffer")
	}
}

func TestBufferPoolStats(t *testing.T) {
	pool := NewBufferPool()

	// Get some buffers
	buf1 := pool.Get(1024)
	buf2 := pool.Get(32 * 1024)
	buf3 := pool.Get(512 * 1024)

	stats := pool.GetStats()
	if stats.GetTotalPoolUsage() != 3 {
		t.Errorf("Expected 3 buffers in use, got %d", stats.GetTotalPoolUsage())
	}

	// Return some
	pool.Put(buf1)
	stats = pool.GetStats()
	if stats.GetTotalPoolUsage() != 2 {
		t.Errorf("Expected 2 buffers in use after one put, got %d", stats.GetTotalPoolUsage())
	}

	// Return rest
	pool.Put(buf2)
	pool.Put(buf3)
	stats = pool.GetStats()
	if stats.GetTotalPoolUsage() != 0 {
		t.Errorf("Expected 0 buffers in use, got %d", stats.GetTotalPoolUsage())
	}
}

func TestBufferPoolReuseRate(t *testing.T) {
	pool := NewBufferPool()

	// Initial state - no reuse yet
	stats := pool.GetStats()
	if stats.GetReuseRate() != 0.0 {
		t.Errorf("Expected 0%% reuse rate initially, got %.2f%%", stats.GetReuseRate())
	}

	// Get and put once - should show some reuse pattern
	buf := pool.Get(1024)
	pool.Put(buf)

	stats = pool.GetStats()
	// After 1 get and 1 put, reuse rate should be 100%
	if stats.GetReuseRate() != 100.0 {
		t.Errorf("Expected 100%% reuse rate after balanced get/put, got %.2f%%", stats.GetReuseRate())
	}

	// Get multiple times but only put once
	pool.Get(1024)
	pool.Get(1024)

	stats = pool.GetStats()
	// 3 gets, 1 put = 33.3% reuse rate
	expectedRate := (1.0 / 3.0) * 100.0
	if diff := stats.GetReuseRate() - expectedRate; diff > 1.0 || diff < -1.0 {
		t.Errorf("Expected ~%.2f%% reuse rate, got %.2f%%", expectedRate, stats.GetReuseRate())
	}
}

func TestGlobalBufferPool(t *testing.T) {
	// Initialize global pool
	InitGlobalBufferPool()
	if GlobalBufferPool == nil {
		t.Fatal("Expected global buffer pool to be initialized")
	}

	// Test convenience functions
	buf := GetBuffer(1024)
	if len(buf) != 1024 {
		t.Errorf("Expected buffer length 1024, got %d", len(buf))
	}

	PutBuffer(buf)

	stats := GlobalBufferPool.GetStats()
	if stats.SmallGets != 1 {
		t.Errorf("Expected 1 get on global pool, got %d", stats.SmallGets)
	}
}

func TestGlobalBufferPoolUninitialized(t *testing.T) {
	// Temporarily clear global pool
	oldPool := GlobalBufferPool
	GlobalBufferPool = nil
	defer func() { GlobalBufferPool = oldPool }()

	// Should fall back to regular allocation
	buf := GetBuffer(1024)
	if len(buf) != 1024 {
		t.Errorf("Expected buffer length 1024, got %d", len(buf))
	}

	// Should not panic
	PutBuffer(buf)
}

// Benchmarks

func BenchmarkBufferPoolSmallGet(b *testing.B) {
	pool := NewBufferPool()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get(1024)
		pool.Put(buf)
	}
}

func BenchmarkBufferPoolMediumGet(b *testing.B) {
	pool := NewBufferPool()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get(32 * 1024)
		pool.Put(buf)
	}
}

func BenchmarkBufferPoolLargeGet(b *testing.B) {
	pool := NewBufferPool()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := pool.Get(512 * 1024)
		pool.Put(buf)
	}
}

func BenchmarkBufferDirectAllocation(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		buf := make([]byte, 32*1024)
		_ = buf
	}
}

func BenchmarkBufferPoolConcurrent(b *testing.B) {
	pool := NewBufferPool()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			buf := pool.Get(32 * 1024)
			pool.Put(buf)
		}
	})
}

func BenchmarkBufferDirectAllocationConcurrent(b *testing.B) {
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			buf := make([]byte, 32*1024)
			_ = buf
		}
	})
}

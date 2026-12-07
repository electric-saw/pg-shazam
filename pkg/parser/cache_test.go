package parser

import (
	"sync"
	"testing"
)

func TestNewParserCache(t *testing.T) {
	cache, err := NewParserCache(100)
	if err != nil {
		t.Fatalf("Failed to create parser cache: %v", err)
	}
	if cache == nil {
		t.Fatal("Expected non-nil cache")
	}

	hits, misses, size := cache.GetStats()
	if hits != 0 || misses != 0 || size != 0 {
		t.Errorf("Expected empty cache stats, got hits=%d, misses=%d, size=%d", hits, misses, size)
	}
}

func TestParserCacheHit(t *testing.T) {
	cache, err := NewParserCache(10)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	query := "SELECT * FROM users WHERE id = 1"

	// First call - should miss
	qry1, err := cache.ParseQuery(query)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if qry1 == nil {
		t.Fatal("Expected non-nil query")
	}

	hits, misses, size := cache.GetStats()
	if hits != 0 || misses != 1 || size != 1 {
		t.Errorf("After first parse: expected hits=0, misses=1, size=1, got hits=%d, misses=%d, size=%d", hits, misses, size)
	}

	// Second call - should hit
	qry2, err := cache.ParseQuery(query)
	if err != nil {
		t.Fatalf("Parse error: %v", err)
	}
	if qry2 == nil {
		t.Fatal("Expected non-nil query")
	}

	hits, misses, size = cache.GetStats()
	if hits != 1 || misses != 1 || size != 1 {
		t.Errorf("After second parse: expected hits=1, misses=1, size=1, got hits=%d, misses=%d, size=%d", hits, misses, size)
	}

	// Verify same query result
	if qry1.Operation != qry2.Operation {
		t.Errorf("Cached query operation mismatch")
	}
	if qry1.TableName != qry2.TableName {
		t.Errorf("Cached query table name mismatch")
	}
}

func TestParserCacheMiss(t *testing.T) {
	cache, err := NewParserCache(10)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	queries := []string{
		"SELECT * FROM users WHERE id = 1",
		"SELECT * FROM orders WHERE user_id = 1",
		"INSERT INTO users (name) VALUES ('test')",
	}

	for _, query := range queries {
		qry, err := cache.ParseQuery(query)
		if err != nil {
			t.Fatalf("Parse error for query %q: %v", query, err)
		}
		if qry == nil {
			t.Fatalf("Expected non-nil query for %q", query)
		}
	}

	hits, misses, size := cache.GetStats()
	if hits != 0 || misses != 3 || size != 3 {
		t.Errorf("Expected hits=0, misses=3, size=3, got hits=%d, misses=%d, size=%d", hits, misses, size)
	}
}

func TestParserCacheLRUEviction(t *testing.T) {
	cache, err := NewParserCache(2) // Small cache for eviction testing
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	// Add 3 queries to cache of size 2
	queries := []string{
		"SELECT * FROM users WHERE id = 1",
		"SELECT * FROM users WHERE id = 2",
		"SELECT * FROM users WHERE id = 3",
	}

	for _, query := range queries {
		_, err := cache.ParseQuery(query)
		if err != nil {
			t.Fatalf("Parse error: %v", err)
		}
	}

	// Cache should have only 2 entries
	_, _, size := cache.GetStats()
	if size != 2 {
		t.Errorf("Expected cache size=2 after eviction, got size=%d", size)
	}

	// First query should have been evicted (LRU)
	cache.ParseQuery(queries[0])
	hits, misses, _ := cache.GetStats()
	// After 3 adds + 1 query: should be 3 misses, 0 hits (first query evicted)
	if hits != 0 || misses != 4 {
		t.Errorf("Expected first query evicted: hits=0, misses=4, got hits=%d, misses=%d", hits, misses)
	}
}

func TestParserCacheConcurrency(t *testing.T) {
	cache, err := NewParserCache(100)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	queries := []string{
		"SELECT * FROM users WHERE id = 1",
		"SELECT * FROM orders WHERE user_id = 1",
		"INSERT INTO users (name) VALUES ('test')",
		"UPDATE users SET name = 'test' WHERE id = 1",
		"DELETE FROM users WHERE id = 1",
	}

	var wg sync.WaitGroup
	concurrency := 50

	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			query := queries[idx%len(queries)]
			for j := 0; j < 10; j++ {
				_, err := cache.ParseQuery(query)
				if err != nil {
					t.Errorf("Parse error: %v", err)
				}
			}
		}(i)
	}

	wg.Wait()

	hits, misses, size := cache.GetStats()
	if size != len(queries) {
		t.Errorf("Expected cache size=%d, got size=%d", len(queries), size)
	}
	if hits == 0 {
		t.Error("Expected some cache hits from concurrent access")
	}
	t.Logf("Concurrent test: hits=%d, misses=%d, size=%d", hits, misses, size)
}

func TestParserCacheHitRate(t *testing.T) {
	cache, err := NewParserCache(10)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	query := "SELECT * FROM users WHERE id = 1"

	// 1 miss + 9 hits = 90% hit rate
	for i := 0; i < 10; i++ {
		_, err := cache.ParseQuery(query)
		if err != nil {
			t.Fatalf("Parse error: %v", err)
		}
	}

	hitRate := cache.HitRate()
	expectedRate := 90.0
	if hitRate != expectedRate {
		t.Errorf("Expected hit rate=%.1f%%, got %.1f%%", expectedRate, hitRate)
	}
}

func TestParserCacheClear(t *testing.T) {
	cache, err := NewParserCache(10)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	// Add some entries
	cache.ParseQuery("SELECT * FROM users")
	cache.ParseQuery("SELECT * FROM orders")

	hits, misses, size := cache.GetStats()
	_ = hits    // Used after cache.Clear()
	_ = misses  // Used after cache.Clear()
	if size != 2 {
		t.Errorf("Expected size=2 before clear, got size=%d", size)
	}

	// Clear cache
	cache.Clear()

	hits, misses, size = cache.GetStats()
	if hits != 0 || misses != 0 || size != 0 {
		t.Errorf("After clear: expected all stats=0, got hits=%d, misses=%d, size=%d", hits, misses, size)
	}
}

func TestParserCacheInvalidQuery(t *testing.T) {
	cache, err := NewParserCache(10)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	// Invalid query should return error and not be cached
	_, err = cache.ParseQuery("INVALID SQL SYNTAX")
	if err == nil {
		t.Error("Expected error for invalid query")
	}

	_, _, size := cache.GetStats()
	// Invalid queries count as misses but aren't cached
	if size != 0 {
		t.Errorf("Expected size=0 for invalid query, got size=%d", size)
	}
}

// Benchmarks

func BenchmarkParserCacheHit(b *testing.B) {
	cache, _ := NewParserCache(1000)
	query := "SELECT * FROM users WHERE id = 1"

	// Warm up cache
	cache.ParseQuery(query)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := cache.ParseQuery(query)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParserCacheMiss(b *testing.B) {
	cache, _ := NewParserCache(1)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Each query is unique, forcing a cache miss
		query := "SELECT * FROM users WHERE id = " + string(rune(i))
		_, err := cache.ParseQuery(query)
		if err != nil {
			// Expected for some invalid queries
			continue
		}
	}
}

func BenchmarkParserNoCache(b *testing.B) {
	query := "SELECT * FROM users WHERE id = 1"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := ParseQuery(query)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParserCacheConcurrent(b *testing.B) {
	cache, _ := NewParserCache(10)
	queries := []string{
		"SELECT * FROM users WHERE id = 1",
		"SELECT * FROM orders WHERE user_id = 1",
		"INSERT INTO users (name) VALUES ('test')",
	}

	// Warm up cache
	for _, q := range queries {
		cache.ParseQuery(q)
	}

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := 0
		for pb.Next() {
			query := queries[i%len(queries)]
			_, err := cache.ParseQuery(query)
			if err != nil {
				b.Error(err)
			}
			i++
		}
	})
}

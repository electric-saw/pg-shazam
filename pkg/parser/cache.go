package parser

import (
	"sync"

	lru "github.com/hashicorp/golang-lru/v2"
)

// ParserCache provides LRU caching for parsed queries
type ParserCache struct {
	cache  *lru.Cache[string, *Query]
	mu     sync.RWMutex
	hits   uint64
	misses uint64
}

// NewParserCache creates a new parser cache with the specified size
func NewParserCache(size int) (*ParserCache, error) {
	cache, err := lru.New[string, *Query](size)
	if err != nil {
		return nil, err
	}
	return &ParserCache{
		cache: cache,
	}, nil
}

// ParseQuery attempts to get the cached parse result, otherwise parses and caches
func (pc *ParserCache) ParseQuery(query string) (*Query, error) {
	// Check cache first (read lock)
	pc.mu.RLock()
	if cached, ok := pc.cache.Get(query); ok {
		pc.hits++
		pc.mu.RUnlock()
		return cached, nil
	}
	pc.mu.RUnlock()

	// Cache miss
	pc.mu.Lock()
	pc.misses++
	pc.mu.Unlock()

	// Parse query (this will try enhanced parser first, then legacy)
	qry, err := ParseQuery(query)
	if err != nil {
		return nil, err
	}

	// Cache successful parse
	pc.mu.Lock()
	pc.cache.Add(query, qry)
	pc.mu.Unlock()

	return qry, nil
}

// GetStats returns cache statistics
func (pc *ParserCache) GetStats() (hits, misses uint64, size int) {
	pc.mu.RLock()
	defer pc.mu.RUnlock()
	return pc.hits, pc.misses, pc.cache.Len()
}

// Clear removes all entries from the cache
func (pc *ParserCache) Clear() {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	pc.cache.Purge()
	pc.hits = 0
	pc.misses = 0
}

// HitRate returns the cache hit rate as a percentage
func (pc *ParserCache) HitRate() float64 {
	pc.mu.RLock()
	defer pc.mu.RUnlock()

	total := pc.hits + pc.misses
	if total == 0 {
		return 0.0
	}
	return float64(pc.hits) / float64(total) * 100.0
}

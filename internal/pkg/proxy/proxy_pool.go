package proxy

import (
	"context"
	"log"
	"net"
	"sync"
	"sync/atomic"

	"github.com/electric-saw/pg-shazam/internal/pkg/backend"
	"github.com/electric-saw/pg-shazam/internal/pkg/raft"

	"github.com/jackc/puddle"
)

type ProxyPool struct {
	shazam            *backend.Shazam
	coordinator       *raft.ProxyCoordinator
	pool              *puddle.Pool
	activeConnections int64
	totalConnections  int64
	mu                sync.RWMutex
	proxies           map[*Proxy]bool
}

func NewProxyPool(shazam *backend.Shazam, coordinator *raft.ProxyCoordinator) *ProxyPool {
	p := &ProxyPool{
		shazam:      shazam,
		coordinator: coordinator,
		proxies:     make(map[*Proxy]bool),
	}

	p.pool = puddle.NewPool(p.createProxy, p.destroyProxy, shazam.Cfg.Pool.MaxConns)
	err := p.pool.CreateResource(context.Background())
	if err != nil {
		log.Fatalf("Failed to create pool resource %s", err.Error())
	}
	return p
}

func (p *ProxyPool) AddJob(conn net.Conn) error {
	r, err := p.pool.Acquire(context.Background())
	if err != nil {
		return err
	}

	proxy := r.Value().(*Proxy)

	// Increment connection counters
	atomic.AddInt64(&p.activeConnections, 1)
	atomic.AddInt64(&p.totalConnections, 1)

	go func() {
		defer func() {
			// Decrement active connection counter when done
			atomic.AddInt64(&p.activeConnections, -1)
			r.Release()
		}()

		proxy.Run(conn)
	}()

	return nil
}

func (p *ProxyPool) createProxy(ctx context.Context) (interface{}, error) {
	proxy := NewProxy(ctx, p.shazam, p.coordinator)

	// Track proxy instance
	p.mu.Lock()
	p.proxies[proxy] = true
	p.mu.Unlock()

	return proxy, nil
}

func (p *ProxyPool) destroyProxy(value interface{}) {
	proxy := value.(*Proxy)

	// Remove from tracking
	p.mu.Lock()
	delete(p.proxies, proxy)
	p.mu.Unlock()

	proxy.Close()
}

// GetActiveConnections returns the current number of active connections
func (p *ProxyPool) GetActiveConnections() int {
	return int(atomic.LoadInt64(&p.activeConnections))
}

// GetTotalConnections returns the total number of connections handled
func (p *ProxyPool) GetTotalConnections() int {
	return int(atomic.LoadInt64(&p.totalConnections))
}

// GetProxyCount returns the number of proxy instances in the pool
func (p *ProxyPool) GetProxyCount() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return len(p.proxies)
}

// GetPoolStats returns statistics about the proxy pool
func (p *ProxyPool) GetPoolStats() map[string]interface{} {
	p.mu.RLock()
	defer p.mu.RUnlock()

	totalActiveQueries := 0
	var queryStats []QueryStats

	for proxy := range p.proxies {
		totalActiveQueries += proxy.GetActiveQueryCount()
		queryStats = append(queryStats, proxy.GetQueryStats()...)
	}

	return map[string]interface{}{
		"active_connections": p.GetActiveConnections(),
		"total_connections":  p.GetTotalConnections(),
		"proxy_count":        len(p.proxies),
		"active_queries":     totalActiveQueries,
		"pool_size":          p.pool.Stat().TotalResources(),
		"available_proxies":  p.pool.Stat().IdleResources(),
		"query_stats":        queryStats,
	}
}

// CancelQuery cancels a query across all proxies in the pool
func (p *ProxyPool) CancelQuery(processID, secretKey uint32) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	for proxy := range p.proxies {
		if err := proxy.CancelQuery(processID, secretKey); err == nil {
			return nil // Successfully cancelled
		}
	}

	return ErrQueryNotFound
}

// ClearParserCaches clears parser caches for all proxy instances
func (p *ProxyPool) ClearParserCaches() int {
	p.mu.RLock()
	defer p.mu.RUnlock()

	cleared := 0
	for proxy := range p.proxies {
		if proxy.parserCache != nil {
			proxy.parserCache.Clear()
			cleared++
		}
	}

	return cleared
}

// GetParserCacheStats returns aggregated parser cache statistics
func (p *ProxyPool) GetParserCacheStats() map[string]interface{} {
	p.mu.RLock()
	defer p.mu.RUnlock()

	totalHits := uint64(0)
	totalMisses := uint64(0)
	totalSize := 0
	cachesFound := 0

	for proxy := range p.proxies {
		if proxy.parserCache != nil {
			hits, misses, size := proxy.parserCache.GetStats()
			totalHits += hits
			totalMisses += misses
			totalSize += size
			cachesFound++
		}
	}

	hitRate := 0.0
	total := totalHits + totalMisses
	if total > 0 {
		hitRate = float64(totalHits) / float64(total) * 100.0
	}

	return map[string]interface{}{
		"caches_found": cachesFound,
		"total_hits":   totalHits,
		"total_misses": totalMisses,
		"total_size":   totalSize,
		"hit_rate":     hitRate,
	}
}

// Shutdown gracefully shuts down the proxy pool
func (p *ProxyPool) Shutdown() {
	p.mu.RLock()
	proxies := make([]*Proxy, 0, len(p.proxies))
	for proxy := range p.proxies {
		proxies = append(proxies, proxy)
	}
	p.mu.RUnlock()

	// Cancel all active queries
	for _, proxy := range proxies {
		proxy.Close()
	}

	// Close the pool
	p.pool.Close()
}

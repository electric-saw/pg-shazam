package backend

import (
	"context"
	"fmt"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/config"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/metrics"
	"github.com/electric-saw/pg-shazam/internal/pkg/reliability"
	"github.com/electric-saw/pg-shazam/internal/pkg/tracing"
)

type Cluster struct {
	ID               int
	rw               *Client
	ro               []*Client
	rwCircuitBreaker *reliability.CircuitBreaker
	roCircuitBreaker *reliability.CircuitBreaker
}

func NewCluster(clusterCfg *config.Cluster, pool *config.Pool) (*Cluster, error) {
	rw, err := NewClient(clusterCfg.Rw, pool)
	if err != nil {
		return nil, err
	}

	c := &Cluster{
		rw: rw,
	}

	for _, serverCfg := range clusterCfg.Ro {
		server, err := NewClient(serverCfg, pool)
		if err != nil {
			c.Close()
			return nil, err
		}

		c.ro = append(c.ro, server)
	}

	// Initialize circuit breakers for RW and RO pools
	// Will be set with actual cluster ID later via SetCircuitBreakers
	c.rwCircuitBreaker = reliability.NewCircuitBreaker(
		fmt.Sprintf("cluster-%d-rw", c.ID),
		&reliability.CircuitBreakerConfig{
			MaxFailures:  5,
			Timeout:      30 * time.Second,
			MaxSuccesses: 2,
		},
	)

	c.roCircuitBreaker = reliability.NewCircuitBreaker(
		fmt.Sprintf("cluster-%d-ro", c.ID),
		&reliability.CircuitBreakerConfig{
			MaxFailures:  5,
			Timeout:      30 * time.Second,
			MaxSuccesses: 2,
		},
	)

	return c, nil
}

// SetCircuitBreakers updates circuit breaker names with the actual cluster ID
func (c *Cluster) SetCircuitBreakers() {
	c.rwCircuitBreaker = reliability.NewCircuitBreaker(
		fmt.Sprintf("cluster-%d-rw", c.ID),
		&reliability.CircuitBreakerConfig{
			MaxFailures:  5,
			Timeout:      30 * time.Second,
			MaxSuccesses: 2,
		},
	)

	c.roCircuitBreaker = reliability.NewCircuitBreaker(
		fmt.Sprintf("cluster-%d-ro", c.ID),
		&reliability.CircuitBreakerConfig{
			MaxFailures:  5,
			Timeout:      30 * time.Second,
			MaxSuccesses: 2,
		},
	)
}

func (c *Cluster) GetROConnection(ctx context.Context) (*Conn, error) {
	// Start tracing span for pool acquisition
	_, span := tracing.StartSpan(ctx, "pool.acquireROConnection")
	defer func() {
		if span != nil {
			span.End()
		}
	}()

	// Check circuit breaker first
	var conn *Conn
	var acquireErr error

	cbErr := c.roCircuitBreaker.Call(ctx, func(ctx context.Context) error {
		s := c.byLowConnections()

		log.Debugf("GetConnection selected %d: %s", s.Id, s.Server.ConnectionStringHiddenPass())

		// Update pool metrics before acquiring
		c.updatePoolMetrics()

		// Add pool attributes to span
		if s.pool != nil {
			stat := s.pool.Stat()
			span.SetAttributes(tracing.PoolAttributes(
				c.ID, "ro",
				stat.AcquiredConns(),
				stat.IdleConns(),
				stat.MaxConns(),
			)...)
		}

		start := time.Now()
		var err error
		conn, err = s.Acquire(ctx)
		duration := time.Since(start)
		metrics.RecordPoolAcquire(c.ID, "ro", duration)

		acquireErr = err
		return err
	})

	// If circuit breaker rejected the call, return that error
	if cbErr == reliability.ErrCircuitOpen {
		tracing.RecordError(span, cbErr, "circuit breaker is open")
		log.Warnf("[Cluster:%d] RO circuit breaker is open, rejecting connection request", c.ID)
		return nil, cbErr
	}

	// If there was an error during acquisition, return it
	if acquireErr != nil {
		tracing.RecordError(span, acquireErr, "failed to acquire RO connection")
		return nil, acquireErr
	}

	tracing.RecordSuccess(span, "RO connection acquired")
	return conn, nil
}

func (c *Cluster) GetRWConnection(ctx context.Context) (*Conn, error) {
	// Start tracing span for pool acquisition
	_, span := tracing.StartSpan(ctx, "pool.acquireRWConnection")
	defer func() {
		if span != nil {
			span.End()
		}
	}()

	// Check circuit breaker first
	var conn *Conn
	var acquireErr error

	cbErr := c.rwCircuitBreaker.Call(ctx, func(ctx context.Context) error {
		// Update pool metrics before acquiring
		c.updatePoolMetrics()

		// Add pool attributes to span
		if c.rw.pool != nil {
			stat := c.rw.pool.Stat()
			span.SetAttributes(tracing.PoolAttributes(
				c.ID, "rw",
				stat.AcquiredConns(),
				stat.IdleConns(),
				stat.MaxConns(),
			)...)
		}

		start := time.Now()
		var err error
		conn, err = c.rw.Acquire(ctx)
		duration := time.Since(start)
		metrics.RecordPoolAcquire(c.ID, "rw", duration)

		acquireErr = err
		return err
	})

	// If circuit breaker rejected the call, return that error
	if cbErr == reliability.ErrCircuitOpen {
		tracing.RecordError(span, cbErr, "circuit breaker is open")
		log.Warnf("[Cluster:%d] RW circuit breaker is open, rejecting connection request", c.ID)
		return nil, cbErr
	}

	// If there was an error during acquisition, return it
	if acquireErr != nil {
		tracing.RecordError(span, acquireErr, "failed to acquire RW connection")
		return nil, acquireErr
	}

	tracing.RecordSuccess(span, "RW connection acquired")
	return conn, nil
}

// updatePoolMetrics updates Prometheus metrics for all pools in this cluster
func (c *Cluster) updatePoolMetrics() {
	// Update RW pool metrics
	if c.rw != nil && c.rw.pool != nil {
		stat := c.rw.pool.Stat()
		metrics.UpdatePoolMetrics(
			c.ID,
			"rw",
			stat.AcquiredConns(),
			stat.IdleConns(),
			stat.MaxConns(),
		)

		if stat.EmptyAcquireCount() > 0 {
			metrics.RecordPoolEmptyAcquire(c.ID, "rw")
		}
	}

	// Update RO pool metrics
	for i, ro := range c.ro {
		if ro != nil && ro.pool != nil {
			stat := ro.pool.Stat()
			metrics.UpdatePoolMetrics(
				c.ID,
				"ro",
				stat.AcquiredConns(),
				stat.IdleConns(),
				stat.MaxConns(),
			)

			if stat.EmptyAcquireCount() > 0 {
				metrics.RecordPoolEmptyAcquire(c.ID, "ro")
			}
		}
		// Only update first RO pool to avoid metric spam
		if i == 0 {
			break
		}
	}
}

// WarmUp pre-establishes connections to eliminate cold-start latency
func (c *Cluster) WarmUp(ctx context.Context, rwCount, roCount int) error {
	log.Infof("[WarmUp] Warming up cluster %d: %d RW connections, %d RO connections", c.ID, rwCount, roCount)

	start := time.Now()
	var errors []error

	// Warm up RW connections
	rwConns := make([]*Conn, 0, rwCount)
	for i := 0; i < rwCount; i++ {
		conn, err := c.GetRWConnection(ctx)
		if err != nil {
			log.Warnf("[WarmUp] Failed to warm up RW connection %d/%d for cluster %d: %v", i+1, rwCount, c.ID, err)
			errors = append(errors, fmt.Errorf("RW connection %d: %w", i+1, err))
			continue
		}
		rwConns = append(rwConns, conn)
	}

	// Release RW connections back to pool
	for _, conn := range rwConns {
		conn.Release()
	}

	// Warm up RO connections
	roConns := make([]*Conn, 0, roCount)
	for i := 0; i < roCount; i++ {
		conn, err := c.GetROConnection(ctx)
		if err != nil {
			log.Warnf("[WarmUp] Failed to warm up RO connection %d/%d for cluster %d: %v", i+1, roCount, c.ID, err)
			errors = append(errors, fmt.Errorf("RO connection %d: %w", i+1, err))
			continue
		}
		roConns = append(roConns, conn)
	}

	// Release RO connections back to pool
	for _, conn := range roConns {
		conn.Release()
	}

	duration := time.Since(start)
	if len(errors) > 0 {
		log.Warnf("[WarmUp] Cluster %d warm-up completed with %d errors in %s", c.ID, len(errors), duration)
		return fmt.Errorf("warm-up completed with %d errors", len(errors))
	}

	log.Infof("[WarmUp] Cluster %d warm-up completed successfully in %s", c.ID, duration)
	return nil
}

func (c *Cluster) Close() {
	c.rw.Close()
	for _, ro := range c.ro {
		ro.Close()
	}
}

// GetRWHost returns the RW host connection string
func (c *Cluster) GetRWHost() string {
	if c.rw == nil || c.rw.Server == nil {
		return ""
	}
	return c.rw.Server.ConnectionStringHiddenPass()
}

// GetROHosts returns all RO host connection strings
func (c *Cluster) GetROHosts() []string {
	hosts := make([]string, 0, len(c.ro))
	for _, ro := range c.ro {
		if ro != nil && ro.Server != nil {
			hosts = append(hosts, ro.Server.ConnectionStringHiddenPass())
		}
	}
	return hosts
}

// GetROClients returns all RO client instances
func (c *Cluster) GetROClients() []*Client {
	return c.ro
}

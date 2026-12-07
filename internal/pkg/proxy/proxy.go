package proxy

import (
	"context"
	"net"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/backend"
	"github.com/electric-saw/pg-shazam/internal/pkg/definitions"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/metrics"
	"github.com/electric-saw/pg-shazam/internal/pkg/raft"
	"github.com/electric-saw/pg-shazam/internal/pkg/reliability"
	"github.com/electric-saw/pg-shazam/internal/pkg/state"
	"github.com/electric-saw/pg-shazam/internal/pkg/tracing"
	"github.com/electric-saw/pg-shazam/pkg/parser"
)

type Proxy struct {
	ctx                 context.Context
	stateStore          state.StateStore
	shazam              *backend.Shazam
	coordinator         *raft.ProxyCoordinator
	cancellationMgr     *CancellationManager
	activeConn          *backend.Conn
	connectionRateLimit *reliability.RateLimiter          // Global connection rate limiting
	queryRateLimit      *reliability.PerClientRateLimiter // Per-client query rate limiting
	parserCache         *parser.ParserCache                // Parser result cache
	statementTimeout    time.Duration                     // Per-query statement timeout (0 = disabled)
}

func NewProxy(ctx context.Context, shazam *backend.Shazam, coordinator *raft.ProxyCoordinator) *Proxy {
	stateStore := shazam.GetStateManager()

	// Initialize rate limiters if enabled
	var connectionRateLimit *reliability.RateLimiter
	var queryRateLimit *reliability.PerClientRateLimiter

	if shazam.Cfg.RateLimit != nil && shazam.Cfg.RateLimit.Enabled {
		// Global connection rate limiter
		connectionRateLimit = reliability.NewTokenBucket(
			"global-connections",
			&reliability.RateLimiterConfig{
				Rate:        shazam.Cfg.RateLimit.ConnectionsPerSecond,
				Burst:       shazam.Cfg.RateLimit.ConnectionBurst,
				WaitTimeout: 5 * time.Second,
			},
		)
		log.Infof("[RateLimit] Connection rate limiting enabled: %.0f conn/s, burst: %d",
			shazam.Cfg.RateLimit.ConnectionsPerSecond, shazam.Cfg.RateLimit.ConnectionBurst)

		// Per-client query rate limiter
		queryRateLimit = reliability.NewPerClientRateLimiter(
			&reliability.RateLimiterConfig{
				Rate:        shazam.Cfg.RateLimit.QueriesPerSecond,
				Burst:       shazam.Cfg.RateLimit.QueryBurst,
				WaitTimeout: 5 * time.Second,
			},
			shazam.Cfg.RateLimit.MaxClients,
		)
		log.Infof("[RateLimit] Query rate limiting enabled: %.0f qps/client, burst: %d, max clients: %d",
			shazam.Cfg.RateLimit.QueriesPerSecond, shazam.Cfg.RateLimit.QueryBurst, shazam.Cfg.RateLimit.MaxClients)
	}

	// Initialize parser cache if enabled
	var parserCache *parser.ParserCache
	if shazam.Cfg.Performance != nil && shazam.Cfg.Performance.ParserCacheEnabled {
		cache, err := parser.NewParserCache(shazam.Cfg.Performance.ParserCacheSize)
		if err != nil {
			log.Warnf("[ParserCache] Failed to create parser cache: %v, falling back to no cache", err)
		} else {
			parserCache = cache
			log.Infof("[ParserCache] Parser caching enabled: size=%d entries (~%d MB)",
				shazam.Cfg.Performance.ParserCacheSize,
				(shazam.Cfg.Performance.ParserCacheSize*200)/1024/1024)
		}
	}

	// Initialize buffer pool if enabled
	if shazam.Cfg.Performance != nil && shazam.Cfg.Performance.BufferPoolingEnabled {
		InitGlobalBufferPool()
		log.Infof("[BufferPool] Buffer pooling enabled: 3 pool sizes (4KB, 64KB, 1MB)")
	}

	// Per-query statement timeout
	var statementTimeout time.Duration
	if shazam.Cfg.Pool != nil {
		statementTimeout = shazam.Cfg.Pool.QueryTimeoutDuration()
		if statementTimeout > 0 {
			log.Infof("[Timeout] Statement timeout enabled: %s", statementTimeout)
		}
	}

	cancellationMgr := NewCancellationManager(stateStore)
	if coordinator != nil {
		cancellationMgr.SetCoordinator(coordinator)
	}

	return &Proxy{
		ctx:                 ctx,
		shazam:              shazam,
		stateStore:          stateStore,
		coordinator:         coordinator,
		cancellationMgr:     cancellationMgr,
		connectionRateLimit: connectionRateLimit,
		queryRateLimit:      queryRateLimit,
		parserCache:         parserCache,
		statementTimeout:    statementTimeout,
	}
}

func (p *Proxy) Run(conn net.Conn) {
	// Start tracing span for entire connection lifecycle
	ctx, span := tracing.StartSpan(p.ctx, "proxy.connection",
		tracing.ClientAttributes(conn.RemoteAddr().String(), "", "")...)
	defer span.End()

	// Check global connection rate limit
	if p.connectionRateLimit != nil {
		if !p.connectionRateLimit.Allow() {
			log.Warnf("[RateLimit] Connection from %s rejected: global connection rate limit exceeded",
				conn.RemoteAddr().String())
			tracing.RecordError(span, reliability.ErrRateLimitExceeded, "connection rate limit exceeded")
			metrics.RecordConnectionError()
			metrics.RecordRateLimitRejection("connection")
			conn.Close()
			return
		}
		metrics.RecordRateLimitAllowed("connection")
	}

	// Track connection metrics
	connStart := time.Now()
	metrics.IncrementActiveConnections()
	defer func() {
		metrics.DecrementActiveConnections()
		metrics.RecordConnectionDuration(time.Since(connStart))
	}()

	defer p.closeConn(conn)

	client := definitions.NewFrontendClient(conn)

	// Startup phase
	_, startupSpan := tracing.StartSpan(ctx, "proxy.startup")
	close, err := p.startup(client)
	startupSpan.End()

	if err != nil {
		tracing.RecordError(span, err, "startup failed")
		metrics.RecordConnectionError()
		if !close {
			p.handeError(client, err)
		} else {
			return
		}
	}

	// Update span with authenticated client info
	span.SetAttributes(tracing.ClientAttributes(
		conn.RemoteAddr().String(),
		client.Username,
		client.CurrDatabase,
	)...)

	defer p.DeleteSession(int64(client.ProcessID))

	// Handle messages
	err = p.handleMessages(ctx, client)
	if err != nil {
		tracing.RecordError(span, err, "message handling failed")
	} else {
		tracing.RecordSuccess(span, "connection completed")
	}
	p.handeError(client, err)
}

func (p *Proxy) closeConn(conn net.Conn) {
	log.Infof("Closing connection %s", conn.RemoteAddr())
	conn.Close()
}

func (p *Proxy) Close() {
	if p.cancellationMgr != nil {
		p.cancellationMgr.Shutdown()
	}
}

func (p *Proxy) DeleteSession(pid int64) {
	err := p.stateStore.DeleteSession(pid)
	if err != nil {
		log.Warnf("Fail on delete session %d: %s", pid, err)
	}
}

func (p *Proxy) handeError(client *definitions.FrontendClient, err error) {
	if err != nil && err.Error() != "EOF" {
		log.Errorf("[%d]- %s", client.ProcessID, err.Error())
	}
}

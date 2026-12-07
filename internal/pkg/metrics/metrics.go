package metrics

import (
	"fmt"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// Query metrics
	QueryDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "pgshazam_query_duration_seconds",
			Help:    "Query execution duration in seconds",
			Buckets: prometheus.ExponentialBuckets(0.001, 2, 15), // 1ms to 16s
		},
		[]string{"operation", "table", "cluster"},
	)

	QueriesTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_queries_total",
			Help: "Total number of queries processed",
		},
		[]string{"operation", "table", "cluster", "status"},
	)

	QueryErrors = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_query_errors_total",
			Help: "Total number of query errors",
		},
		[]string{"error_type", "operation", "cluster"},
	)

	// Parse metrics
	ParseDuration = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "pgshazam_parse_duration_seconds",
			Help:    "Query parsing duration in seconds",
			Buckets: prometheus.ExponentialBuckets(0.00001, 2, 15), // 10μs to 327ms
		},
	)

	ParseErrors = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pgshazam_parse_errors_total",
			Help: "Total number of query parsing errors",
		},
	)

	ParseCacheHits = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pgshazam_parse_cache_hits_total",
			Help: "Total number of parser cache hits",
		},
	)

	ParseCacheMisses = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pgshazam_parse_cache_misses_total",
			Help: "Total number of parser cache misses",
		},
	)

	// Connection pool metrics
	PoolAcquireDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "pgshazam_pool_acquire_duration_seconds",
			Help:    "Time to acquire connection from pool",
			Buckets: prometheus.ExponentialBuckets(0.0001, 2, 15), // 100μs to 3.2s
		},
		[]string{"cluster", "pool_type"},
	)

	PoolConnectionsActive = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "pgshazam_pool_connections_active",
			Help: "Number of active connections in pool",
		},
		[]string{"cluster", "pool_type"},
	)

	PoolConnectionsIdle = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "pgshazam_pool_connections_idle",
			Help: "Number of idle connections in pool",
		},
		[]string{"cluster", "pool_type"},
	)

	PoolConnectionsMax = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "pgshazam_pool_connections_max",
			Help: "Maximum number of connections allowed in pool",
		},
		[]string{"cluster", "pool_type"},
	)

	PoolUtilization = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "pgshazam_pool_utilization_ratio",
			Help: "Pool utilization ratio (active / max)",
		},
		[]string{"cluster", "pool_type"},
	)

	PoolAcquireCount = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_pool_acquire_total",
			Help: "Total number of connection acquisitions",
		},
		[]string{"cluster", "pool_type"},
	)

	PoolEmptyAcquireCount = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_pool_empty_acquire_total",
			Help: "Total number of empty acquires (pool exhausted)",
		},
		[]string{"cluster", "pool_type"},
	)

	// Proxy metrics
	ActiveConnections = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "pgshazam_active_connections",
			Help: "Current number of active client connections",
		},
	)

	ConnectionsTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pgshazam_connections_total",
			Help: "Total number of client connections",
		},
	)

	ConnectionDuration = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "pgshazam_connection_duration_seconds",
			Help:    "Client connection duration",
			Buckets: prometheus.ExponentialBuckets(1, 2, 15), // 1s to 9h
		},
	)

	ConnectionErrors = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pgshazam_connection_errors_total",
			Help: "Total number of connection errors",
		},
	)

	// Sharding metrics
	ClusterQueries = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_cluster_queries_total",
			Help: "Total queries routed to each cluster",
		},
		[]string{"cluster_id"},
	)

	ShardKeyMisses = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "pgshazam_shard_key_misses_total",
			Help: "Total number of queries without shard keys",
		},
	)

	RoutingDuration = promauto.NewHistogram(
		prometheus.HistogramOpts{
			Name:    "pgshazam_routing_duration_seconds",
			Help:    "Time spent routing queries",
			Buckets: prometheus.ExponentialBuckets(0.000001, 2, 15), // 1μs to 32ms
		},
	)

	// Bytes transferred
	BytesSent = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_bytes_sent_total",
			Help: "Total bytes sent to clients",
		},
		[]string{"cluster"},
	)

	BytesReceived = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_bytes_received_total",
			Help: "Total bytes received from clients",
		},
		[]string{"cluster"},
	)

	// Raft metrics (if enabled)
	RaftLeader = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "pgshazam_raft_is_leader",
			Help: "Whether this node is the Raft leader (1) or not (0)",
		},
	)

	RaftPeers = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "pgshazam_raft_peers",
			Help: "Number of peers in Raft cluster",
		},
	)

	// Rate limiting metrics
	RateLimitRejections = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_rate_limit_rejections_total",
			Help: "Total number of requests rejected by rate limiter",
		},
		[]string{"type"}, // connection or query
	)

	RateLimitAllowed = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_rate_limit_allowed_total",
			Help: "Total number of requests allowed by rate limiter",
		},
		[]string{"type"}, // connection or query
	)

	RateLimitClientCount = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "pgshazam_rate_limit_tracked_clients",
			Help: "Number of clients currently tracked by rate limiter",
		},
	)

	// Circuit breaker metrics
	CircuitBreakerState = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "pgshazam_circuit_breaker_state",
			Help: "Circuit breaker state (0=closed, 1=open, 2=half-open)",
		},
		[]string{"name"}, // cluster-X-rw or cluster-X-ro
	)

	CircuitBreakerFailures = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "pgshazam_circuit_breaker_failures",
			Help: "Number of consecutive failures in circuit breaker",
		},
		[]string{"name"},
	)

	CircuitBreakerSuccesses = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "pgshazam_circuit_breaker_successes",
			Help: "Number of consecutive successes in circuit breaker (relevant in half-open state)",
		},
		[]string{"name"},
	)

	CircuitBreakerRejects = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_circuit_breaker_rejects_total",
			Help: "Total number of requests rejected by circuit breaker",
		},
		[]string{"name"},
	)

	// Retry metrics
	RetryAttempts = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "pgshazam_retry_attempts",
			Help:    "Number of retry attempts per operation",
			Buckets: []float64{0, 1, 2, 3, 4, 5, 10}, // 0 = success first time
		},
		[]string{"operation"}, // connection_acquire, query_execute, etc.
	)

	RetrySuccess = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_retry_success_total",
			Help: "Total number of operations that succeeded after retry",
		},
		[]string{"operation"},
	)

	RetryExhausted = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "pgshazam_retry_exhausted_total",
			Help: "Total number of operations that failed after all retries",
		},
		[]string{"operation"},
	)
)

// QueryTimer helps track query execution time and record metrics
type QueryTimer struct {
	startTime time.Time
	operation string
	table     string
	clusterID int
}

// NewQueryTimer creates a new query timer
func NewQueryTimer(operation, table string, clusterID int) *QueryTimer {
	return &QueryTimer{
		startTime: time.Now(),
		operation: operation,
		table:     table,
		clusterID: clusterID,
	}
}

// Done records the query completion with the given error (if any)
func (qt *QueryTimer) Done(err error) {
	duration := time.Since(qt.startTime).Seconds()

	labels := prometheus.Labels{
		"operation": qt.operation,
		"table":     qt.table,
		"cluster":   fmt.Sprintf("%d", qt.clusterID),
	}

	QueryDuration.With(labels).Observe(duration)

	status := "success"
	if err != nil {
		status = "error"
		errorType := ClassifyError(err)
		QueryErrors.With(prometheus.Labels{
			"error_type": errorType,
			"operation":  qt.operation,
			"cluster":    fmt.Sprintf("%d", qt.clusterID),
		}).Inc()
	}

	labels["status"] = status
	QueriesTotal.With(labels).Inc()
}

// RecordQuery records metrics for a query execution
func RecordQuery(operation, table string, clusterID int, duration float64, err error) {
	labels := prometheus.Labels{
		"operation": operation,
		"table":     table,
		"cluster":   fmt.Sprintf("%d", clusterID),
	}

	QueryDuration.With(labels).Observe(duration)

	status := "success"
	if err != nil {
		status = "error"
		errorType := ClassifyError(err)
		QueryErrors.With(prometheus.Labels{
			"error_type": errorType,
			"operation":  operation,
			"cluster":    fmt.Sprintf("%d", clusterID),
		}).Inc()
	}

	labels["status"] = status
	QueriesTotal.With(labels).Inc()
}

// RecordParseDuration records query parsing duration
func RecordParseDuration(duration time.Duration) {
	ParseDuration.Observe(duration.Seconds())
}

// RecordParseError increments parse error counter
func RecordParseError() {
	ParseErrors.Inc()
}

// RecordPoolAcquire records connection pool acquisition metrics
func RecordPoolAcquire(clusterID int, poolType string, duration time.Duration) {
	labels := prometheus.Labels{
		"cluster":   fmt.Sprintf("%d", clusterID),
		"pool_type": poolType,
	}

	PoolAcquireDuration.With(labels).Observe(duration.Seconds())
	PoolAcquireCount.With(labels).Inc()
}

// UpdatePoolMetrics updates connection pool metrics
func UpdatePoolMetrics(clusterID int, poolType string, active, idle, max int32) {
	labels := prometheus.Labels{
		"cluster":   fmt.Sprintf("%d", clusterID),
		"pool_type": poolType,
	}

	PoolConnectionsActive.With(labels).Set(float64(active))
	PoolConnectionsIdle.With(labels).Set(float64(idle))
	PoolConnectionsMax.With(labels).Set(float64(max))

	if max > 0 {
		utilization := float64(active) / float64(max)
		PoolUtilization.With(labels).Set(utilization)
	}
}

// RecordPoolEmptyAcquire records when pool is exhausted
func RecordPoolEmptyAcquire(clusterID int, poolType string) {
	PoolEmptyAcquireCount.With(prometheus.Labels{
		"cluster":   fmt.Sprintf("%d", clusterID),
		"pool_type": poolType,
	}).Inc()
}

// IncrementActiveConnections increments active client connections
func IncrementActiveConnections() {
	ActiveConnections.Inc()
	ConnectionsTotal.Inc()
}

// DecrementActiveConnections decrements active client connections
func DecrementActiveConnections() {
	ActiveConnections.Dec()
}

// RecordConnectionDuration records client connection duration
func RecordConnectionDuration(duration time.Duration) {
	ConnectionDuration.Observe(duration.Seconds())
}

// RecordConnectionError increments connection error counter
func RecordConnectionError() {
	ConnectionErrors.Inc()
}

// RecordClusterQuery records a query routed to a cluster
func RecordClusterQuery(clusterID int) {
	ClusterQueries.With(prometheus.Labels{
		"cluster_id": fmt.Sprintf("%d", clusterID),
	}).Inc()
}

// RecordShardKeyMiss records a query without shard key
func RecordShardKeyMiss() {
	ShardKeyMisses.Inc()
}

// RecordRoutingDuration records query routing duration
func RecordRoutingDuration(duration time.Duration) {
	RoutingDuration.Observe(duration.Seconds())
}

// RecordBytesSent records bytes sent to client
func RecordBytesSent(clusterID int, bytes int64) {
	BytesSent.With(prometheus.Labels{
		"cluster": fmt.Sprintf("%d", clusterID),
	}).Add(float64(bytes))
}

// RecordBytesReceived records bytes received from client
func RecordBytesReceived(clusterID int, bytes int64) {
	BytesReceived.With(prometheus.Labels{
		"cluster": fmt.Sprintf("%d", clusterID),
	}).Add(float64(bytes))
}

// UpdateRaftMetrics updates Raft-related metrics
func UpdateRaftMetrics(isLeader bool, peerCount int) {
	if isLeader {
		RaftLeader.Set(1)
	} else {
		RaftLeader.Set(0)
	}
	RaftPeers.Set(float64(peerCount))
}

// ClassifyError classifies errors into categories for metrics
func ClassifyError(err error) string {
	if err == nil {
		return "none"
	}

	errStr := strings.ToLower(err.Error())

	switch {
	case strings.Contains(errStr, "rate limit"):
		return "rate_limit"
	case strings.Contains(errStr, "circuit"):
		return "circuit_breaker"
	case strings.Contains(errStr, "connection refused"):
		return "connection_refused"
	case strings.Contains(errStr, "timeout"), strings.Contains(errStr, "deadline exceeded"):
		return "timeout"
	case strings.Contains(errStr, "syntax error"), strings.Contains(errStr, "parse error"):
		return "syntax_error"
	case strings.Contains(errStr, "permission denied"), strings.Contains(errStr, "access denied"):
		return "permission_denied"
	case strings.Contains(errStr, "deadlock"):
		return "deadlock"
	case strings.Contains(errStr, "connection reset"), strings.Contains(errStr, "broken pipe"):
		return "connection_reset"
	case strings.Contains(errStr, "no such table"), strings.Contains(errStr, "no such column"):
		return "invalid_object"
	case strings.Contains(errStr, "duplicate key"), strings.Contains(errStr, "unique constraint"):
		return "constraint_violation"
	case strings.Contains(errStr, "context canceled"):
		return "canceled"
	default:
		return "other"
	}
}

// RecordRateLimitRejection records a rate limit rejection
func RecordRateLimitRejection(limitType string) {
	RateLimitRejections.With(prometheus.Labels{
		"type": limitType,
	}).Inc()
}

// RecordRateLimitAllowed records a rate limit allow
func RecordRateLimitAllowed(limitType string) {
	RateLimitAllowed.With(prometheus.Labels{
		"type": limitType,
	}).Inc()
}

// UpdateRateLimitClientCount updates the number of tracked clients
func UpdateRateLimitClientCount(count int) {
	RateLimitClientCount.Set(float64(count))
}

// RecordQueryError records a query error (convenience function)
func RecordQueryError() {
	// This increments the generic error counter
	// Specific error classification happens in QueryTimer.Done()
	ConnectionErrors.Inc()
}

// UpdateCircuitBreakerState updates circuit breaker state metric
func UpdateCircuitBreakerState(name string, state int) {
	// state: 0=closed, 1=open, 2=half-open
	CircuitBreakerState.With(prometheus.Labels{
		"name": name,
	}).Set(float64(state))
}

// UpdateCircuitBreakerFailures updates circuit breaker failure count
func UpdateCircuitBreakerFailures(name string, failures uint32) {
	CircuitBreakerFailures.With(prometheus.Labels{
		"name": name,
	}).Set(float64(failures))
}

// UpdateCircuitBreakerSuccesses updates circuit breaker success count
func UpdateCircuitBreakerSuccesses(name string, successes uint32) {
	CircuitBreakerSuccesses.With(prometheus.Labels{
		"name": name,
	}).Set(float64(successes))
}

// RecordCircuitBreakerReject records a circuit breaker rejection
func RecordCircuitBreakerReject(name string) {
	CircuitBreakerRejects.With(prometheus.Labels{
		"name": name,
	}).Inc()
}

// RecordRetryAttempts records the number of retry attempts
func RecordRetryAttempts(operation string, attempts int) {
	RetryAttempts.With(prometheus.Labels{
		"operation": operation,
	}).Observe(float64(attempts))
}

// RecordRetrySuccess records a successful retry
func RecordRetrySuccess(operation string) {
	RetrySuccess.With(prometheus.Labels{
		"operation": operation,
	}).Inc()
}

// RecordRetryExhausted records when all retries are exhausted
func RecordRetryExhausted(operation string) {
	RetryExhausted.With(prometheus.Labels{
		"operation": operation,
	}).Inc()
}

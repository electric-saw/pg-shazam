package api

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sync"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/backend"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/gin-gonic/gin"
)

//go:embed dashboard/*
var dashboardFS embed.FS

// DashboardAPI provides HTTP endpoints for the monitoring dashboard
type DashboardAPI struct {
	api *Api
}

// DashboardMetrics represents the complete metrics for the dashboard
type DashboardMetrics struct {
	Timestamp      time.Time                      `json:"timestamp"`
	Clusters       []ClusterMetrics               `json:"clusters"`
	ShardingStats  *backend.RingStats             `json:"sharding_stats"`
	ProxyStats     ProxyStats                     `json:"proxy_stats"`
	RaftStats      interface{}                    `json:"raft_stats,omitempty"`
}

// ClusterMetrics represents metrics for a single cluster
type ClusterMetrics struct {
	ID              int     `json:"id"`
	Name            string  `json:"name"`
	RWHost          string  `json:"rw_host"`
	ROHosts         []string `json:"ro_hosts"`
	QueryCount      uint64  `json:"query_count"`
	ActiveConns     int     `json:"active_conns"`
	TotalConns      int     `json:"total_conns"`
	AvgLatencyMs    float64 `json:"avg_latency_ms"`
	ErrorRate       float64 `json:"error_rate"`
}

// ProxyStats represents proxy-level statistics
type ProxyStats struct {
	ActiveConnections int     `json:"active_connections"`
	TotalQueries      uint64  `json:"total_queries"`
	QueriesPerSecond  float64 `json:"queries_per_second"`
	AvgProxyLatencyMs float64 `json:"avg_proxy_latency_ms"`
	Uptime            int64   `json:"uptime_seconds"`
}

// NewDashboardAPI creates a new dashboard API instance
func NewDashboardAPI(api *Api) *DashboardAPI {
	return &DashboardAPI{
		api: api,
	}
}

// SetupRoutes sets up the dashboard HTTP routes
func (d *DashboardAPI) SetupRoutes(router *gin.Engine) {
	// Serve static dashboard files
	staticFS, err := fs.Sub(dashboardFS, "dashboard")
	if err != nil {
		log.Errorf("Failed to setup dashboard filesystem: %v", err)
		return
	}
	router.StaticFS("/dashboard", http.FS(staticFS))

	// API endpoints
	api := router.Group("/api/dashboard")
	{
		api.GET("/metrics", d.getMetrics)
		api.GET("/clusters", d.getClusters)
		api.GET("/clusters/:id/stats", d.getClusterStats)
		api.GET("/sharding", d.getShardingStats)
		api.GET("/queries/active", d.getActiveQueries)
		api.GET("/queries/history", d.getQueryHistory)
		api.GET("/health", d.getHealth)
	}

	// WebSocket endpoint for real-time updates
	api.GET("/ws", d.handleWebSocket)

	log.Infof("Dashboard API routes configured")
}

// getMetrics returns complete dashboard metrics
func (d *DashboardAPI) getMetrics(c *gin.Context) {
	metrics := &DashboardMetrics{
		Timestamp:     time.Now(),
		Clusters:      d.getClusterMetrics(),
		ShardingStats: d.getShardingMetrics(),
		ProxyStats:    d.getProxyMetrics(),
	}

	if d.api.coordinator != nil {
		// Add Raft stats if available
		metrics.RaftStats = d.api.coordinator.Stats()
	}

	c.JSON(http.StatusOK, metrics)
}

// getClusters returns information about all clusters
func (d *DashboardAPI) getClusters(c *gin.Context) {
	clusters := make([]map[string]interface{}, 0, len(d.api.shazam.Clusters))

	for i, cluster := range d.api.shazam.Clusters {
		clusterInfo := map[string]interface{}{
			"id":     i,
			"rw":     cluster.GetRWHost(),
			"ro":     cluster.GetROHosts(),
			"health": "healthy", // TODO: implement actual health check
		}
		clusters = append(clusters, clusterInfo)
	}

	c.JSON(http.StatusOK, gin.H{
		"clusters": clusters,
		"count":    len(clusters),
	})
}

// getClusterStats returns detailed statistics for a specific cluster
func (d *DashboardAPI) getClusterStats(c *gin.Context) {
	clusterID := c.Param("id")

	// TODO: Implement cluster-specific stats
	c.JSON(http.StatusOK, gin.H{
		"cluster_id": clusterID,
		"stats":      "TODO",
	})
}

// getShardingStats returns sharding distribution statistics
func (d *DashboardAPI) getShardingStats(c *gin.Context) {
	stats := d.getShardingMetrics()
	c.JSON(http.StatusOK, stats)
}

// getActiveQueries returns currently executing queries
func (d *DashboardAPI) getActiveQueries(c *gin.Context) {
	// TODO: Implement active query tracking
	c.JSON(http.StatusOK, gin.H{
		"active_queries": []interface{}{},
		"count":          0,
	})
}

// getQueryHistory returns recent query history
func (d *DashboardAPI) getQueryHistory(c *gin.Context) {
	// TODO: Implement query history tracking
	c.JSON(http.StatusOK, gin.H{
		"queries": []interface{}{},
		"count":   0,
	})
}

// getHealth returns overall system health
func (d *DashboardAPI) getHealth(c *gin.Context) {
	health := gin.H{
		"status":    "healthy",
		"timestamp": time.Now(),
		"clusters":  len(d.api.shazam.Clusters),
	}

	if d.api.coordinator != nil {
		health["raft_enabled"] = true
		health["raft_leader"] = d.api.coordinator.IsLeader()
	}

	c.JSON(http.StatusOK, health)
}

// handleWebSocket handles WebSocket connections for real-time updates
func (d *DashboardAPI) handleWebSocket(c *gin.Context) {
	// TODO: Implement WebSocket support for real-time metrics streaming
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": "WebSocket support coming soon",
	})
}

// Helper methods

func (d *DashboardAPI) getClusterMetrics() []ClusterMetrics {
	metrics := make([]ClusterMetrics, 0, len(d.api.shazam.Clusters))

	for i, cluster := range d.api.shazam.Clusters {
		cm := ClusterMetrics{
			ID:           i,
			Name:         fmt.Sprintf("cluster-%d", i),
			RWHost:       cluster.GetRWHost(),
			ROHosts:      cluster.GetROHosts(),
			QueryCount:   0, // TODO: Track query count per cluster
			ActiveConns:  0, // TODO: Get from connection pool
			TotalConns:   0, // TODO: Get from connection pool
			AvgLatencyMs: 0, // TODO: Track latency
			ErrorRate:    0, // TODO: Track error rate
		}
		metrics = append(metrics, cm)
	}

	return metrics
}

func (d *DashboardAPI) getShardingMetrics() *backend.RingStats {
	// Try to get stats from enhanced ring if available
	if enhancedRing, ok := d.api.shazam.GetRing().(*backend.EnhancedRing); ok {
		return enhancedRing.GetStats()
	}

	// Return empty stats if not available
	return &backend.RingStats{
		QueryCount:      make(map[int]uint64),
		KeyDistribution: make(map[int]uint64),
	}
}

func (d *DashboardAPI) getProxyMetrics() ProxyStats {
	return ProxyStats{
		ActiveConnections: d.api.proxyPool.GetActiveConnections(),
		TotalQueries:      0, // TODO: Track total queries
		QueriesPerSecond:  0, // TODO: Calculate QPS
		AvgProxyLatencyMs: 0, // TODO: Track latency
		Uptime:            0, // TODO: Add startTime to Api struct
	}
}

// RingStats represents sharding ring statistics
type RingStats struct {
	mu                sync.RWMutex
	QueryCount        map[int]uint64
	KeyDistribution   map[int]uint64
	LastRebalance     int64
	VirtualNodesCount int
}

// MarshalJSON ensures proper JSON serialization of RingStats
func (rs *RingStats) MarshalJSON() ([]byte, error) {
	rs.mu.RLock()
	defer rs.mu.RUnlock()

	return json.Marshal(struct {
		QueryCount        map[int]uint64 `json:"query_count"`
		KeyDistribution   map[int]uint64 `json:"key_distribution"`
		LastRebalance     int64          `json:"last_rebalance"`
		VirtualNodesCount int            `json:"virtual_nodes_count"`
	}{
		QueryCount:        rs.QueryCount,
		KeyDistribution:   rs.KeyDistribution,
		LastRebalance:     rs.LastRebalance,
		VirtualNodesCount: rs.VirtualNodesCount,
	})
}

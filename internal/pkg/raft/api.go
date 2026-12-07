package raft

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/gin-gonic/gin"
)

// CoordinatorAPI provides HTTP endpoints for the proxy coordinator
type CoordinatorAPI struct {
	coordinator  *ProxyCoordinator
	router       *gin.Engine
	cancelHandler func(processID, secretKey uint32) bool
}

// NewCoordinatorAPI creates a new API instance
func NewCoordinatorAPI(coordinator *ProxyCoordinator) *CoordinatorAPI {
	api := &CoordinatorAPI{
		coordinator: coordinator,
		router:      gin.New(),
	}

	api.setupRoutes()
	return api
}

// SetCancelHandler registers the local cancellation function used by the
// /internal/cancel endpoint for cross-proxy query cancellation.
func (api *CoordinatorAPI) SetCancelHandler(h func(processID, secretKey uint32) bool) {
	api.cancelHandler = h
}

// setupRoutes configures the HTTP routes
func (api *CoordinatorAPI) setupRoutes() {
	// Middleware
	api.router.Use(gin.Logger())
	api.router.Use(gin.Recovery())
	api.router.Use(api.corsMiddleware())

	// Health check
	api.router.GET("/health", api.healthCheck)

	// Raft cluster management
	raft := api.router.Group("/raft")
	{
		raft.GET("/stats", api.getRaftStats)
		raft.GET("/leader", api.getLeader)
		raft.POST("/join", api.joinCluster)
		raft.POST("/leave", api.leaveCluster)
	}

	// Proxy management
	proxies := api.router.Group("/proxies")
	{
		proxies.GET("/", api.getAllProxies)
		proxies.GET("/best", api.getBestProxy)
		proxies.POST("/register", api.registerProxy)
		proxies.DELETE("/:id", api.unregisterProxy)
		proxies.PUT("/:id/load", api.updateProxyLoad)
		proxies.PUT("/:id/status", api.updateProxyStatus)
	}

	// DDL lock management
	ddl := api.router.Group("/ddl")
	{
		ddl.GET("/locks", api.getDDLLocks)
		ddl.POST("/lock", api.lockDDL)
		ddl.DELETE("/lock/:operation", api.unlockDDL)
	}

	// Events
	api.router.GET("/events", api.getEvents)

	// Query management
	queries := api.router.Group("/queries")
	{
		queries.GET("/", api.getActiveQueries)
		queries.GET("/stats", api.getQueryStats)
		queries.POST("/cancel", api.cancelQuery)
	}

	// Internal proxy-to-proxy forwarding
	api.router.POST("/internal/apply", api.applyCommand)
}

// Request/Response types

type JoinRequest struct {
	NodeID  string `json:"node_id" binding:"required"`
	Address string `json:"address" binding:"required"`
}

type RegisterProxyRequest struct {
	ProxyID    string `json:"proxy_id" binding:"required"`
	Address    string `json:"address" binding:"required"`
	APIAddress string `json:"api_address"`
}

type UpdateLoadRequest struct {
	Load int `json:"load" binding:"required"`
}

type UpdateStatusRequest struct {
	Status string `json:"status" binding:"required"`
}

type LockDDLRequest struct {
	Operation string `json:"operation" binding:"required"`
	Timeout   string `json:"timeout,omitempty"`
}

type CancelQueryRequest struct {
	ProcessID uint32 `json:"process_id" binding:"required"`
	SecretKey uint32 `json:"secret_key" binding:"required"`
}

type APIResponse struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
}

// Health check endpoint
func (api *CoordinatorAPI) healthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"status":    "healthy",
			"timestamp": time.Now(),
			"node_id":   api.coordinator.nodeID,
			"is_leader": api.coordinator.IsLeader(),
		},
	})
}

// Get Raft statistics
func (api *CoordinatorAPI) getRaftStats(c *gin.Context) {
	stats := api.coordinator.Stats()
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data:    stats,
	})
}

// Get current leader information
func (api *CoordinatorAPI) getLeader(c *gin.Context) {
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"is_leader":   api.coordinator.IsLeader(),
			"leader_addr": api.coordinator.GetLeaderAddress(),
			"node_id":     api.coordinator.nodeID,
		},
	})
}

// Join a node to the Raft cluster
func (api *CoordinatorAPI) joinCluster(c *gin.Context) {
	var req JoinRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Invalid request: %v", err),
		})
		return
	}

	if !api.coordinator.IsLeader() {
		c.JSON(http.StatusForbidden, APIResponse{
			Success: false,
			Error:   "Not the leader",
		})
		return
	}

	if err := api.coordinator.Join(req.NodeID, req.Address); err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to join node: %v", err),
		})
		return
	}

	log.Infof("Node %s joined cluster at %s", req.NodeID, req.Address)
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]string{
			"message": fmt.Sprintf("Node %s joined successfully", req.NodeID),
		},
	})
}

// Leave the Raft cluster
func (api *CoordinatorAPI) leaveCluster(c *gin.Context) {
	if err := api.coordinator.Leave(); err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to leave cluster: %v", err),
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]string{
			"message": "Left cluster successfully",
		},
	})
}

// Get all registered proxies
func (api *CoordinatorAPI) getAllProxies(c *gin.Context) {
	proxies := api.coordinator.GetAllProxies()
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data:    proxies,
	})
}

// Get the best proxy (lowest load)
func (api *CoordinatorAPI) getBestProxy(c *gin.Context) {
	proxy := api.coordinator.GetBestProxy()
	if proxy == nil {
		c.JSON(http.StatusNotFound, APIResponse{
			Success: false,
			Error:   "No active proxies available",
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data:    proxy,
	})
}

// Register a new proxy
func (api *CoordinatorAPI) registerProxy(c *gin.Context) {
	var req RegisterProxyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Invalid request: %v", err),
		})
		return
	}

	if !api.coordinator.IsLeader() {
		// Forward to leader
		leaderAddr := api.coordinator.GetLeaderAddress()
		c.JSON(http.StatusTemporaryRedirect, APIResponse{
			Success: false,
			Error:   "Not the leader",
			Data: map[string]string{
				"leader_address": leaderAddr,
			},
		})
		return
	}

	if err := api.coordinator.RegisterProxy(req.ProxyID, req.Address, req.APIAddress); err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to register proxy: %v", err),
		})
		return
	}

	log.Infof("Proxy %s registered at %s", req.ProxyID, req.Address)
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]string{
			"message": fmt.Sprintf("Proxy %s registered successfully", req.ProxyID),
		},
	})
}

// Unregister a proxy
func (api *CoordinatorAPI) unregisterProxy(c *gin.Context) {
	proxyID := c.Param("id")
	if proxyID == "" {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   "Proxy ID is required",
		})
		return
	}

	if !api.coordinator.IsLeader() {
		leaderAddr := api.coordinator.GetLeaderAddress()
		c.JSON(http.StatusTemporaryRedirect, APIResponse{
			Success: false,
			Error:   "Not the leader",
			Data: map[string]string{
				"leader_address": leaderAddr,
			},
		})
		return
	}

	if err := api.coordinator.UnregisterProxy(proxyID); err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to unregister proxy: %v", err),
		})
		return
	}

	log.Infof("Proxy %s unregistered", proxyID)
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]string{
			"message": fmt.Sprintf("Proxy %s unregistered successfully", proxyID),
		},
	})
}

// Update proxy load
func (api *CoordinatorAPI) updateProxyLoad(c *gin.Context) {
	proxyID := c.Param("id")
	if proxyID == "" {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   "Proxy ID is required",
		})
		return
	}

	var req UpdateLoadRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Invalid request: %v", err),
		})
		return
	}

	if err := api.coordinator.UpdateLoad(proxyID, req.Load); err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to update proxy load: %v", err),
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"message":  fmt.Sprintf("Load updated for proxy %s", proxyID),
			"proxy_id": proxyID,
			"load":     req.Load,
		},
	})
}

// Update proxy status
func (api *CoordinatorAPI) updateProxyStatus(c *gin.Context) {
	proxyID := c.Param("id")
	if proxyID == "" {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   "Proxy ID is required",
		})
		return
	}

	var req UpdateStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Invalid request: %v", err),
		})
		return
	}

	// Validate status
	validStatuses := map[string]bool{
		"active":   true,
		"inactive": true,
		"failed":   true,
	}
	if !validStatuses[req.Status] {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   "Invalid status. Valid values: active, inactive, failed",
		})
		return
	}

	// For status updates, we can allow non-leaders to forward
	if !api.coordinator.IsLeader() {
		leaderAddr := api.coordinator.GetLeaderAddress()
		c.JSON(http.StatusTemporaryRedirect, APIResponse{
			Success: false,
			Error:   "Not the leader",
			Data: map[string]string{
				"leader_address": leaderAddr,
			},
		})
		return
	}

	// Update status via Raft command
	command := map[string]interface{}{
		"type": CommandUpdateStatus,
		"data": map[string]interface{}{
			"id":     proxyID,
			"status": req.Status,
		},
	}

	data, err := json.Marshal(command)
	if err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to marshal command: %v", err),
		})
		return
	}

	future := api.coordinator.raft.Apply(data, 5*time.Second)
	if err := future.Error(); err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to update proxy status: %v", err),
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"message":  fmt.Sprintf("Status updated for proxy %s", proxyID),
			"proxy_id": proxyID,
			"status":   req.Status,
		},
	})
}

// Get all DDL locks
func (api *CoordinatorAPI) getDDLLocks(c *gin.Context) {
	locks := api.coordinator.fsm.GetDDLLocks()
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data:    locks,
	})
}

// Lock DDL operation
func (api *CoordinatorAPI) lockDDL(c *gin.Context) {
	var req LockDDLRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Invalid request: %v", err),
		})
		return
	}

	// Parse timeout
	timeout := 30 * time.Second // Default
	if req.Timeout != "" {
		if t, err := time.ParseDuration(req.Timeout); err == nil {
			timeout = t
		} else {
			c.JSON(http.StatusBadRequest, APIResponse{
				Success: false,
				Error:   fmt.Sprintf("Invalid timeout format: %v", err),
			})
			return
		}
	}

	if err := api.coordinator.LockDDL(req.Operation, timeout); err != nil {
		c.JSON(http.StatusConflict, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to acquire DDL lock: %v", err),
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"message":   fmt.Sprintf("DDL lock acquired for operation %s", req.Operation),
			"operation": req.Operation,
			"timeout":   timeout.String(),
		},
	})
}

// Unlock DDL operation
func (api *CoordinatorAPI) unlockDDL(c *gin.Context) {
	operation := c.Param("operation")
	if operation == "" {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   "Operation name is required",
		})
		return
	}

	if err := api.coordinator.UnlockDDL(operation); err != nil {
		c.JSON(http.StatusConflict, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Failed to release DDL lock: %v", err),
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"message":   fmt.Sprintf("DDL lock released for operation %s", operation),
			"operation": operation,
		},
	})
}

// Get events (Server-Sent Events)
func (api *CoordinatorAPI) getEvents(c *gin.Context) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("Access-Control-Allow-Origin", "*")

	// Parse query parameters
	lastEventID := c.Query("last_event_id")
	_ = lastEventID // TODO: Implement event filtering by ID

	// Create a channel for this client
	clientEvents := make(chan ProxyEvent, 10)
	defer close(clientEvents)

	// Start a goroutine to forward events to this client
	go func() {
		for {
			select {
			case event := <-api.coordinator.Events():
				select {
				case clientEvents <- event:
				default:
					// Client buffer is full, skip event
				}
			case <-c.Request.Context().Done():
				return
			}
		}
	}()

	// Send initial status
	c.SSEvent("connected", map[string]interface{}{
		"node_id":   api.coordinator.nodeID,
		"is_leader": api.coordinator.IsLeader(),
		"timestamp": time.Now(),
	})
	c.Writer.Flush()

	// Send events to client
	for {
		select {
		case event := <-clientEvents:
			c.SSEvent(event.Type, event)
			c.Writer.Flush()
		case <-c.Request.Context().Done():
			return
		}
	}
}

// CORS middleware
func (api *CoordinatorAPI) corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Origin, Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}

		c.Next()
	}
}

// Start starts the HTTP server
func (api *CoordinatorAPI) Start(addr string) error {
	log.Infof("Starting Raft Coordinator API on %s", addr)
	return api.router.Run(addr)
}

// GetRouter returns the gin router for testing or embedding
func (api *CoordinatorAPI) GetRouter() *gin.Engine {
	return api.router
}

// Get active queries across all proxies
func (api *CoordinatorAPI) getActiveQueries(c *gin.Context) {
	// This would need to be implemented to query all proxies
	// For now, return empty response
	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"active_queries": []interface{}{},
			"message":        "Query tracking requires proxy integration",
		},
	})
}

// Get query statistics
func (api *CoordinatorAPI) getQueryStats(c *gin.Context) {
	proxies := api.coordinator.GetAllProxies()
	stats := map[string]interface{}{
		"total_proxies":   len(proxies),
		"active_proxies":  0,
		"total_queries":   0,
		"queries_per_sec": 0,
	}

	for _, proxy := range proxies {
		if proxy.Status == "active" {
			stats["active_proxies"] = stats["active_proxies"].(int) + 1
		}
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data:    stats,
	})
}

// Cancel a query locally. Used for cross-proxy cancellation: a proxy that
// does not own the query returns 404 and the requester tries the next peer.
func (api *CoordinatorAPI) cancelQuery(c *gin.Context) {
	var req CancelQueryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Invalid request: %v", err),
		})
		return
	}

	if api.cancelHandler == nil || !api.cancelHandler(req.ProcessID, req.SecretKey) {
		c.JSON(http.StatusNotFound, APIResponse{
			Success: false,
			Error:   "query not found on this node",
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{
		Success: true,
		Data: map[string]interface{}{
			"message":    "Query cancelled",
			"process_id": req.ProcessID,
		},
	})
}

// applyCommand applies a raw Raft command forwarded from a follower proxy.
func (api *CoordinatorAPI) applyCommand(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		c.JSON(http.StatusBadRequest, APIResponse{
			Success: false,
			Error:   fmt.Sprintf("Invalid request body: %v", err),
		})
		return
	}

	if err := api.coordinator.ApplyRawCommand(body); err != nil {
		c.JSON(http.StatusInternalServerError, APIResponse{
			Success: false,
			Error:   err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, APIResponse{Success: true})
}

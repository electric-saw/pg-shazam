package proxy

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/backend"
	"github.com/electric-saw/pg-shazam/internal/pkg/definitions"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/raft"
	"github.com/electric-saw/pg-shazam/internal/pkg/state"
	"github.com/jackc/pgx/v5/pgproto3"
)

// CancellationManager handles query cancellation across the proxy
type CancellationManager struct {
	mu              sync.RWMutex
	activeQueries   map[uint32]*ActiveQuery
	stateStore      state.StateStore
	coordinator     *raft.ProxyCoordinator
	cleanupInterval time.Duration
	queryTimeout    time.Duration
	stopChan        chan struct{}
}

// ActiveQuery represents an active query that can be cancelled
type ActiveQuery struct {
	ProcessID    uint32
	SecretKey    uint32
	Client       *definitions.FrontendClient
	Connection   *backend.Conn
	Context      context.Context
	CancelFunc   context.CancelFunc
	StartTime    time.Time
	QueryString  string
	DatabaseName string
	Username     string
	mu           sync.RWMutex
	cancelled    bool
}

// NewCancellationManager creates a new cancellation manager
func NewCancellationManager(stateStore state.StateStore) *CancellationManager {
	cm := &CancellationManager{
		activeQueries:   make(map[uint32]*ActiveQuery),
		stateStore:      stateStore,
		cleanupInterval: 30 * time.Second,
		queryTimeout:    5 * time.Minute, // Default query timeout
		stopChan:        make(chan struct{}),
	}

	// Start cleanup goroutine
	go cm.cleanupRoutine()

	return cm
}

// SetCoordinator enables cross-proxy cancellation: when a query is not
// registered on this node, the cancel request is forwarded to peer proxies.
func (cm *CancellationManager) SetCoordinator(coordinator *raft.ProxyCoordinator) {
	cm.coordinator = coordinator
}

// RegisterQuery registers a new active query
func (cm *CancellationManager) RegisterQuery(client *definitions.FrontendClient, conn *backend.Conn, queryString string) *ActiveQuery {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), cm.queryTimeout)

	query := &ActiveQuery{
		ProcessID:    client.ProcessID,
		SecretKey:    client.SecretKey,
		Client:       client,
		Connection:   conn,
		Context:      ctx,
		CancelFunc:   cancel,
		StartTime:    time.Now(),
		QueryString:  queryString,
		DatabaseName: client.CurrDatabase,
		Username:     client.Username,
	}

	cm.activeQueries[client.ProcessID] = query

	// Store in persistent state for cross-proxy cancellation
	session := &state.Session{
		NodeId: cm.stateStore.GetNodeID(),
		PID:    client.ProcessID,
		Secret: client.SecretKey,
	}

	cancelFunc := &proxyCancelSession{
		manager:   cm,
		processID: client.ProcessID,
		secretKey: client.SecretKey,
	}

	if err := cm.stateStore.SetSession(session, cancelFunc); err != nil {
		log.Warnf("Failed to store session for cancellation: %v", err)
	}

	log.Debugf("Registered query for cancellation: PID=%d, Query=%s", client.ProcessID, queryString)
	return query
}

// UnregisterQuery removes a query from active tracking
func (cm *CancellationManager) UnregisterQuery(processID uint32) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if query, exists := cm.activeQueries[processID]; exists {
		query.mu.Lock()
		if !query.cancelled {
			query.CancelFunc()
		}
		query.mu.Unlock()

		delete(cm.activeQueries, processID)

		// Remove from persistent state
		if err := cm.stateStore.DeleteSession(int64(processID)); err != nil {
			log.Warnf("Failed to remove session from state: %v", err)
		}

		log.Debugf("Unregistered query: PID=%d", processID)
	}
}

// CancelQuery cancels a specific query by process ID and secret key
func (cm *CancellationManager) CancelQuery(processID, secretKey uint32) error {
	cm.mu.RLock()
	query, exists := cm.activeQueries[processID]
	cm.mu.RUnlock()

	if !exists {
		// Try to load from persistent state
		session, err := cm.stateStore.GetSession(processID)
		if err == nil {
			// Verify secret key
			if session.Secret != secretKey {
				log.Warnf("Invalid secret key for cancellation: PID=%d", processID)
				return ErrInvalidSecretKey
			}

			// Use state store cancellation mechanism
			return cm.stateStore.CancelQuery(session)
		}

		// Not registered here: try every other proxy in the cluster
		if cm.coordinator != nil && cm.coordinator.BroadcastCancel(processID, secretKey) {
			return nil
		}

		log.Warnf("Query not found for cancellation: PID=%d", processID)
		return err
	}

	// Verify secret key
	if query.SecretKey != secretKey {
		log.Warnf("Invalid secret key for cancellation: PID=%d", processID)
		return ErrInvalidSecretKey
	}

	query.mu.Lock()
	defer query.mu.Unlock()

	if query.cancelled {
		log.Debugf("Query already cancelled: PID=%d", processID)
		return nil
	}

	query.cancelled = true

	// Cancel the context first
	query.CancelFunc()

	// If we have an active backend connection, try to cancel it
	if query.Connection != nil {
		go func() {
			if err := query.Connection.Cancel(); err != nil {
				log.Warnf("Failed to cancel backend connection: %v", err)
			}
		}()
	}

	// Send cancellation response to client if still connected
	if query.Client != nil && query.Client.Conn != nil {
		go func() {
			cm.sendCancelResponse(query.Client)
		}()
	}

	log.Infof("Cancelled query: PID=%d, Duration=%v", processID, time.Since(query.StartTime))
	return nil
}

// HandleCancelRequest handles a PostgreSQL CancelRequest message
func (cm *CancellationManager) HandleCancelRequest(msg *pgproto3.CancelRequest) error {
	log.Debugf("Received cancel request: PID=%d, SecretKey=%d", msg.ProcessID, msg.SecretKey)
	return cm.CancelQuery(msg.ProcessID, msg.SecretKey)
}

// CancelAllQueries cancels all active queries (used during shutdown)
func (cm *CancellationManager) CancelAllQueries() {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	log.Infof("Cancelling all active queries (%d queries)", len(cm.activeQueries))

	for processID, query := range cm.activeQueries {
		query.mu.Lock()
		if !query.cancelled {
			query.cancelled = true
			query.CancelFunc()

			if query.Connection != nil {
				go func(conn *backend.Conn) {
					if err := conn.Cancel(); err != nil {
						log.Warnf("Failed to cancel backend connection: %v", err)
					}
				}(query.Connection)
			}
		}
		query.mu.Unlock()

		// Clean up state
		if err := cm.stateStore.DeleteSession(int64(processID)); err != nil {
			log.Warnf("Failed to clean up session: %v", err)
		}
	}

	// Clear all active queries
	cm.activeQueries = make(map[uint32]*ActiveQuery)
}

// GetActiveQueries returns information about all active queries
func (cm *CancellationManager) GetActiveQueries() map[uint32]*ActiveQuery {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	result := make(map[uint32]*ActiveQuery)
	for k, v := range cm.activeQueries {
		result[k] = &ActiveQuery{
			ProcessID:    v.ProcessID,
			SecretKey:    v.SecretKey,
			StartTime:    v.StartTime,
			QueryString:  v.QueryString,
			DatabaseName: v.DatabaseName,
			Username:     v.Username,
		}
	}

	return result
}

// GetQueryCount returns the number of active queries
func (cm *CancellationManager) GetQueryCount() int {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return len(cm.activeQueries)
}

// IsQueryActive checks if a query is currently active
func (cm *CancellationManager) IsQueryActive(processID uint32) bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	_, exists := cm.activeQueries[processID]
	return exists
}

// SetQueryTimeout sets the default query timeout
func (cm *CancellationManager) SetQueryTimeout(timeout time.Duration) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.queryTimeout = timeout
}

// Shutdown gracefully shuts down the cancellation manager
func (cm *CancellationManager) Shutdown() {
	log.Infof("Shutting down cancellation manager")

	// Stop cleanup routine
	close(cm.stopChan)

	// Cancel all active queries
	cm.CancelAllQueries()
}

// cleanupRoutine periodically cleans up stale queries
func (cm *CancellationManager) cleanupRoutine() {
	ticker := time.NewTicker(cm.cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			cm.cleanupStaleQueries()
		case <-cm.stopChan:
			return
		}
	}
}

// cleanupStaleQueries removes queries that have been running too long or are orphaned
func (cm *CancellationManager) cleanupStaleQueries() {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	now := time.Now()
	var toRemove []uint32

	for processID, query := range cm.activeQueries {
		query.mu.RLock()
		shouldRemove := false

		// Check if query has been running too long
		if now.Sub(query.StartTime) > cm.queryTimeout*2 {
			log.Warnf("Removing stale query: PID=%d, Duration=%v", processID, now.Sub(query.StartTime))
			shouldRemove = true
		}

		// Check if client connection is still alive
		if query.Client != nil && query.Client.Conn != nil {
			// Try to write a small amount of data to check connection
			if err := query.Client.Conn.SetWriteDeadline(now.Add(1 * time.Second)); err != nil {
				log.Debugf("Client connection appears dead: PID=%d", processID)
				shouldRemove = true
			}
		}

		query.mu.RUnlock()

		if shouldRemove {
			toRemove = append(toRemove, processID)
		}
	}

	// Remove stale queries
	for _, processID := range toRemove {
		if query, exists := cm.activeQueries[processID]; exists {
			query.mu.Lock()
			if !query.cancelled {
				query.cancelled = true
				query.CancelFunc()
			}
			query.mu.Unlock()

			delete(cm.activeQueries, processID)

			// Clean up persistent state
			if err := cm.stateStore.DeleteSession(int64(processID)); err != nil {
				log.Warnf("Failed to clean up stale session: %v", err)
			}
		}
	}

	if len(toRemove) > 0 {
		log.Debugf("Cleaned up %d stale queries", len(toRemove))
	}
}

// sendCancelResponse sends a cancellation response to the client
func (cm *CancellationManager) sendCancelResponse(client *definitions.FrontendClient) {
	if client == nil || client.Conn == nil {
		return
	}

	// Send query cancellation message
	errorResponse := &pgproto3.ErrorResponse{
		Severity: "ERROR",
		Code:     "57014", // PostgreSQL error code for query_canceled
		Message:  "canceling statement due to user request",
	}

	buf := GetBuffer(SmallBufferSize)
	buf = buf[:0]

	var err error
	buf, err = errorResponse.Encode(buf)
	if err != nil {
		log.Warnf("Failed to encode error response: %v", err)
		PutBuffer(buf)
		return
	}
	buf, err = (&pgproto3.ReadyForQuery{TxStatus: 'I'}).Encode(buf)
	if err != nil {
		log.Warnf("Failed to encode ready for query: %v", err)
		PutBuffer(buf)
		return
	}

	if _, err := client.Conn.Write(buf); err != nil {
		log.Warnf("Failed to send cancel response to client: %v", err)
	}
	PutBuffer(buf)
}

// Custom errors
var (
	ErrInvalidSecretKey = fmt.Errorf("invalid secret key for cancellation")
	ErrQueryNotFound    = fmt.Errorf("query not found")
)

// QueryStats represents statistics about query execution
type QueryStats struct {
	ProcessID    uint32        `json:"process_id"`
	Username     string        `json:"username"`
	DatabaseName string        `json:"database_name"`
	QueryString  string        `json:"query_string"`
	StartTime    time.Time     `json:"start_time"`
	Duration     time.Duration `json:"duration"`
	Status       string        `json:"status"` // "running", "cancelled", "completed"
}

// GetQueryStats returns statistics for all active and recent queries
func (cm *CancellationManager) GetQueryStats() []QueryStats {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	var stats []QueryStats
	now := time.Now()

	for _, query := range cm.activeQueries {
		query.mu.RLock()
		stat := QueryStats{
			ProcessID:    query.ProcessID,
			Username:     query.Username,
			DatabaseName: query.DatabaseName,
			QueryString:  query.QueryString,
			StartTime:    query.StartTime,
			Duration:     now.Sub(query.StartTime),
			Status:       "running",
		}
		if query.cancelled {
			stat.Status = "cancelled"
		}
		query.mu.RUnlock()

		stats = append(stats, stat)
	}

	return stats
}

// proxyCancelSession implements the CancelSession interface
type proxyCancelSession struct {
	manager   *CancellationManager
	processID uint32
	secretKey uint32
}

func (p *proxyCancelSession) Cancel() error {
	return p.manager.CancelQuery(p.processID, p.secretKey)
}

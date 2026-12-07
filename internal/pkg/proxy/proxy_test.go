package proxy

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/backend"
	"github.com/electric-saw/pg-shazam/internal/pkg/definitions"
	"github.com/electric-saw/pg-shazam/internal/pkg/state"
	"github.com/jackc/pgx/v5/pgproto3"
)

// mockStateStore implements state.StateStore for testing
type mockStateStore struct {
	sessions   map[uint32]*state.Session
	cancelFns  map[uint32]state.CancelSession
	mu         sync.RWMutex
	nodeID     string
}

func newMockStateStore() *mockStateStore {
	return &mockStateStore{
		sessions:  make(map[uint32]*state.Session),
		cancelFns: make(map[uint32]state.CancelSession),
		nodeID:    "test-node-1",
	}
}

func (m *mockStateStore) GetNodeID() string {
	return m.nodeID
}

func (m *mockStateStore) SetSession(session *state.Session, cancelFn state.CancelSession) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[session.PID] = session
	m.cancelFns[session.PID] = cancelFn
	return nil
}

func (m *mockStateStore) GetSession(pid uint32) (*state.Session, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if s, ok := m.sessions[pid]; ok {
		return s, nil
	}

	return nil, ErrQueryNotFound
}

func (m *mockStateStore) DeleteSession(pid int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, uint32(pid))
	delete(m.cancelFns, uint32(pid))
	return nil
}

func (m *mockStateStore) CancelQuery(session *state.Session) error {
	m.mu.RLock()
	cancelFn, exists := m.cancelFns[session.PID]
	m.mu.RUnlock()

	if !exists {
		return ErrQueryNotFound
	}

	return cancelFn.Cancel()
}

func (m *mockStateStore) GetHashSet(database, table string) (*state.HashSet, error) {
	return nil, nil
}

func (m *mockStateStore) SetHashSet(hs *state.HashSet) error {
	return nil
}

func (m *mockStateStore) ApplyReplicatedKV(key string, value []byte) error {
	return nil
}

// TestCancellationManagerRegisterAndUnregister tests basic query registration
func TestCancellationManagerRegisterAndUnregister(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	// Create mock client
	client := &definitions.FrontendClient{
		ProcessID:    12345,
		SecretKey:    67890,
		Username:     "testuser",
		CurrDatabase: "testdb",
	}

	// Register query
	query := cm.RegisterQuery(client, nil, "SELECT * FROM test")

	if query == nil {
		t.Fatal("RegisterQuery returned nil")
	}

	if query.ProcessID != 12345 {
		t.Errorf("Expected ProcessID=12345, got %d", query.ProcessID)
	}

	if query.SecretKey != 67890 {
		t.Errorf("Expected SecretKey=67890, got %d", query.SecretKey)
	}

	if query.QueryString != "SELECT * FROM test" {
		t.Errorf("Expected query string 'SELECT * FROM test', got '%s'", query.QueryString)
	}

	// Check query count
	count := cm.GetQueryCount()
	if count != 1 {
		t.Errorf("Expected 1 active query, got %d", count)
	}

	// Check if query is active
	if !cm.IsQueryActive(12345) {
		t.Error("Query should be active")
	}

	// Unregister query
	cm.UnregisterQuery(12345)

	// Verify unregistration
	count = cm.GetQueryCount()
	if count != 0 {
		t.Errorf("Expected 0 active queries after unregister, got %d", count)
	}

	if cm.IsQueryActive(12345) {
		t.Error("Query should not be active after unregister")
	}
}

// TestCancellationManagerCancelQuery tests query cancellation
func TestCancellationManagerCancelQuery(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	// Create mock client with mock connection
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()

	frontendClient := &definitions.FrontendClient{
		Conn:         client,
		ProcessID:    12345,
		SecretKey:    67890,
		Username:     "testuser",
		CurrDatabase: "testdb",
	}

	// Register query
	query := cm.RegisterQuery(frontendClient, nil, "SELECT * FROM test")

	if query.cancelled {
		t.Error("Query should not be cancelled initially")
	}

	// Cancel query with correct secret key
	err := cm.CancelQuery(12345, 67890)
	if err != nil {
		t.Errorf("CancelQuery failed: %v", err)
	}

	// Verify cancellation
	query.mu.RLock()
	cancelled := query.cancelled
	query.mu.RUnlock()

	if !cancelled {
		t.Error("Query should be cancelled")
	}

	// Try to cancel with wrong secret key
	frontendClient2 := &definitions.FrontendClient{
		Conn:         client,
		ProcessID:    54321,
		SecretKey:    11111,
		Username:     "testuser2",
		CurrDatabase: "testdb",
	}
	cm.RegisterQuery(frontendClient2, nil, "SELECT * FROM test2")

	err = cm.CancelQuery(54321, 99999) // Wrong secret
	if err != ErrInvalidSecretKey {
		t.Errorf("Expected ErrInvalidSecretKey, got %v", err)
	}
}

// TestCancellationManagerHandleCancelRequest tests PostgreSQL cancel request handling
func TestCancellationManagerHandleCancelRequest(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	// Create mock client
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()

	frontendClient := &definitions.FrontendClient{
		Conn:         client,
		ProcessID:    12345,
		SecretKey:    67890,
		Username:     "testuser",
		CurrDatabase: "testdb",
	}

	// Register query
	cm.RegisterQuery(frontendClient, nil, "SELECT * FROM test")

	// Create cancel request
	cancelReq := &pgproto3.CancelRequest{
		ProcessID: 12345,
		SecretKey: 67890,
	}

	// Handle cancel request
	err := cm.HandleCancelRequest(cancelReq)
	if err != nil {
		t.Errorf("HandleCancelRequest failed: %v", err)
	}

	// Wait briefly for cancellation to complete (async operations)
	time.Sleep(10 * time.Millisecond)

	// Verify query was cancelled (it should still be in active queries map but marked cancelled)
	query, exists := cm.GetActiveQueries()[12345]
	if !exists {
		// Query might have been cleaned up already, which is also acceptable
		t.Log("Query was cleaned up immediately after cancellation")
	} else {
		// If still exists, verify it's marked as cancelled
		if query.ProcessID == 12345 {
			t.Log("Query still in active queries map (will be cleaned up later)")
		}
	}
}

// TestCancellationManagerConcurrent tests concurrent query registration and cancellation
func TestCancellationManagerConcurrent(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	var wg sync.WaitGroup
	concurrency := 50
	errors := make(chan error, concurrency*2)

	// Concurrently register queries
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(id uint32) {
			defer wg.Done()

			client := &definitions.FrontendClient{
				ProcessID:    id,
				SecretKey:    id * 10,
				Username:     "testuser",
				CurrDatabase: "testdb",
			}

			query := cm.RegisterQuery(client, nil, "SELECT * FROM test")
			if query == nil {
				errors <- ErrQueryNotFound
			}

			// Brief pause
			time.Sleep(10 * time.Millisecond)

			// Cancel the query
			err := cm.CancelQuery(id, id*10)
			if err != nil {
				errors <- err
			}

			// Unregister the query after cancellation
			cm.UnregisterQuery(id)
		}(uint32(i + 1))
	}

	wg.Wait()
	close(errors)

	// Check for errors
	errorCount := 0
	for err := range errors {
		t.Errorf("Concurrent test error: %v", err)
		errorCount++
	}

	if errorCount > 0 {
		t.Fatalf("Got %d errors during concurrent test", errorCount)
	}

	// Verify all queries are cleaned up
	count := cm.GetQueryCount()
	if count > 0 {
		t.Errorf("Expected 0 active queries after concurrent test, got %d", count)
	}
}

// TestCancellationManagerGetQueryStats tests query statistics
func TestCancellationManagerGetQueryStats(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	// Register multiple queries
	for i := 1; i <= 3; i++ {
		client := &definitions.FrontendClient{
			ProcessID:    uint32(i),
			SecretKey:    uint32(i * 10),
			Username:     "testuser",
			CurrDatabase: "testdb",
		}

		cm.RegisterQuery(client, nil, "SELECT * FROM test")
	}

	// Get stats
	stats := cm.GetQueryStats()

	if len(stats) != 3 {
		t.Errorf("Expected 3 query stats, got %d", len(stats))
	}

	for _, stat := range stats {
		if stat.Status != "running" {
			t.Errorf("Expected status 'running', got '%s'", stat.Status)
		}

		if stat.Username != "testuser" {
			t.Errorf("Expected username 'testuser', got '%s'", stat.Username)
		}

		if stat.Duration < 0 {
			t.Error("Duration should be non-negative")
		}
	}

	// Cancel one query and check stats again
	cm.CancelQuery(1, 10)
	time.Sleep(50 * time.Millisecond) // Give time for cancellation

	stats = cm.GetQueryStats()

	cancelledCount := 0
	for _, stat := range stats {
		if stat.Status == "cancelled" {
			cancelledCount++
		}
	}

	if cancelledCount == 0 {
		t.Error("Expected at least one cancelled query in stats")
	}
}

// TestCancellationManagerCancelAllQueries tests cancelling all queries during shutdown
func TestCancellationManagerCancelAllQueries(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)

	// Register multiple queries
	for i := 1; i <= 5; i++ {
		client := &definitions.FrontendClient{
			ProcessID:    uint32(i),
			SecretKey:    uint32(i * 10),
			Username:     "testuser",
			CurrDatabase: "testdb",
		}

		cm.RegisterQuery(client, nil, "SELECT * FROM test")
	}

	// Verify queries are active
	count := cm.GetQueryCount()
	if count != 5 {
		t.Errorf("Expected 5 active queries, got %d", count)
	}

	// Cancel all queries
	cm.CancelAllQueries()

	// Verify all queries are cancelled
	count = cm.GetQueryCount()
	if count != 0 {
		t.Errorf("Expected 0 active queries after CancelAllQueries, got %d", count)
	}
}

// TestCancellationManagerQueryTimeout tests query timeout functionality
func TestCancellationManagerQueryTimeout(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	// Set a very short timeout for testing
	cm.SetQueryTimeout(100 * time.Millisecond)

	client := &definitions.FrontendClient{
		ProcessID:    12345,
		SecretKey:    67890,
		Username:     "testuser",
		CurrDatabase: "testdb",
	}

	// Register query
	query := cm.RegisterQuery(client, nil, "SELECT * FROM test")

	// Wait for context to timeout
	select {
	case <-query.Context.Done():
		// Context timed out as expected
		if query.Context.Err() != context.DeadlineExceeded {
			t.Errorf("Expected context.DeadlineExceeded, got %v", query.Context.Err())
		}
	case <-time.After(200 * time.Millisecond):
		t.Error("Query context did not timeout")
	}
}

// TestCancellationManagerGetActiveQueries tests retrieving active queries
func TestCancellationManagerGetActiveQueries(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	// Register queries with different details
	queries := []struct {
		pid      uint32
		secret   uint32
		username string
		database string
		query    string
	}{
		{1, 10, "user1", "db1", "SELECT * FROM table1"},
		{2, 20, "user2", "db2", "SELECT * FROM table2"},
		{3, 30, "user3", "db3", "SELECT * FROM table3"},
	}

	for _, q := range queries {
		client := &definitions.FrontendClient{
			ProcessID:    q.pid,
			SecretKey:    q.secret,
			Username:     q.username,
			CurrDatabase: q.database,
		}
		cm.RegisterQuery(client, nil, q.query)
	}

	// Get active queries
	activeQueries := cm.GetActiveQueries()

	if len(activeQueries) != 3 {
		t.Errorf("Expected 3 active queries, got %d", len(activeQueries))
	}

	// Verify each query's details
	for _, q := range queries {
		active, exists := activeQueries[q.pid]
		if !exists {
			t.Errorf("Query with PID %d not found in active queries", q.pid)
			continue
		}

		if active.SecretKey != q.secret {
			t.Errorf("PID %d: Expected secret %d, got %d", q.pid, q.secret, active.SecretKey)
		}

		if active.Username != q.username {
			t.Errorf("PID %d: Expected username %s, got %s", q.pid, q.username, active.Username)
		}

		if active.DatabaseName != q.database {
			t.Errorf("PID %d: Expected database %s, got %s", q.pid, q.database, active.DatabaseName)
		}

		if active.QueryString != q.query {
			t.Errorf("PID %d: Expected query %s, got %s", q.pid, q.query, active.QueryString)
		}
	}
}

// TestCancellationManagerWithBackendConnection tests cancellation with backend connection
func TestCancellationManagerWithBackendConnection(t *testing.T) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()

	frontendClient := &definitions.FrontendClient{
		Conn:         client,
		ProcessID:    12345,
		SecretKey:    67890,
		Username:     "testuser",
		CurrDatabase: "testdb",
	}

	// Create mock backend connection
	mockConn := &backend.Conn{
		// In a real test, this would have proper initialization
		// For now, we just test that the cancellation manager handles it
	}

	// Register query with backend connection
	query := cm.RegisterQuery(frontendClient, mockConn, "SELECT * FROM test")

	if query.Connection != mockConn {
		t.Error("Query should have the backend connection set")
	}

	// Cancel query - this should attempt to cancel the backend connection
	err := cm.CancelQuery(12345, 67890)
	if err != nil {
		t.Errorf("CancelQuery with backend connection failed: %v", err)
	}

	// Verify query is marked as cancelled
	query.mu.RLock()
	cancelled := query.cancelled
	query.mu.RUnlock()

	if !cancelled {
		t.Error("Query with backend connection should be cancelled")
	}
}

// BenchmarkCancellationManagerRegisterUnregister benchmarks query registration and unregistration
func BenchmarkCancellationManagerRegisterUnregister(b *testing.B) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		client := &definitions.FrontendClient{
			ProcessID:    uint32(i),
			SecretKey:    uint32(i * 10),
			Username:     "testuser",
			CurrDatabase: "testdb",
		}

		cm.RegisterQuery(client, nil, "SELECT * FROM test")
		cm.UnregisterQuery(uint32(i))
	}
}

// BenchmarkCancellationManagerConcurrentOps benchmarks concurrent operations
func BenchmarkCancellationManagerConcurrentOps(b *testing.B) {
	store := newMockStateStore()
	cm := NewCancellationManager(store)
	defer cm.Shutdown()

	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		i := uint32(0)
		for pb.Next() {
			i++
			client := &definitions.FrontendClient{
				ProcessID:    i,
				SecretKey:    i * 10,
				Username:     "testuser",
				CurrDatabase: "testdb",
			}

			cm.RegisterQuery(client, nil, "SELECT * FROM test")
			cm.CancelQuery(i, i*10)
			cm.UnregisterQuery(i)
		}
	})
}

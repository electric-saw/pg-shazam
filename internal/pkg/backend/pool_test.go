package backend

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/config"
)

// TestMain sets up test environment
func TestMain(m *testing.M) {
	code := m.Run()
	os.Exit(code)
}

// getTestDatabaseURL returns a test database URL
func getTestDatabaseURL(t *testing.T) string {
	dbURL := os.Getenv("TEST_DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"
	}
	return dbURL
}

// helperCreateClient creates a test client or skips the test
func helperCreateClient(t *testing.T, maxConns int32) *Client {
	t.Helper()

	server := config.Server(getTestDatabaseURL(t))
	poolConfig := &config.Pool{
		MaxConns:          maxConns,
		MaxConnLifetime:   "30m",
		MaxConnIdleTime:   "5m",
		HealthCheckPeriod: "1m",
		LazyConnect:       false,
	}

	client, err := NewClient(&server, poolConfig)
	if err != nil {
		t.Skipf("Skipping test: no test database available: %v", err)
	}

	return client
}

func TestPoolAcquireAndRelease(t *testing.T) {
	client := helperCreateClient(t, 5)
	defer client.Close()

	ctx := context.Background()

	// Test acquire
	conn, err := client.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("Failed to acquire connection: %v", err)
	}

	if conn == nil {
		t.Fatal("Acquired connection is nil")
	}

	// Test that we can use the connection
	_, err = conn.Exec(ctx, "SELECT 1")
	if err != nil {
		t.Fatalf("Failed to execute query: %v", err)
	}

	// Test release
	conn.Release()

	// Verify pool stats
	stats := client.pool.Stat()
	if stats == nil {
		t.Fatal("Pool stats are nil")
	}

	t.Logf("Pool stats: Acquired=%d, Idle=%d, Total=%d, Max=%d",
		stats.AcquiredConns(), stats.IdleConns(), stats.TotalConns(), stats.MaxConns())
}

func TestPoolConcurrentAcquire(t *testing.T) {
	client := helperCreateClient(t, 10)
	defer client.Close()

	ctx := context.Background()
	concurrency := 50
	var wg sync.WaitGroup
	errors := make(chan error, concurrency)

	// Launch concurrent acquire requests
	for i := 0; i < concurrency; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()

			conn, err := client.pool.Acquire(ctx)
			if err != nil {
				errors <- fmt.Errorf("goroutine %d: acquire failed: %w", id, err)
				return
			}

			// Hold connection briefly and execute a query
			_, err = conn.Exec(ctx, "SELECT $1::int", id)
			if err != nil {
				errors <- fmt.Errorf("goroutine %d: exec failed: %w", id, err)
				conn.Release()
				return
			}

			// Simulate some work
			time.Sleep(10 * time.Millisecond)

			conn.Release()
		}(i)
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
		t.Fatalf("Got %d errors during concurrent acquire", errorCount)
	}

	// Verify final pool state
	stats := client.pool.Stat()
	t.Logf("Final pool stats: Acquired=%d, Idle=%d, Total=%d",
		stats.AcquiredConns(), stats.IdleConns(), stats.TotalConns())

	if stats.AcquiredConns() != 0 {
		t.Errorf("Expected 0 acquired connections, got %d", stats.AcquiredConns())
	}
}

func TestPoolExhaustion(t *testing.T) {
	client := helperCreateClient(t, 3) // Small pool for testing exhaustion
	defer client.Close()

	ctx := context.Background()

	// Acquire all connections
	conns := make([]*Conn, 0, 3)
	for i := 0; i < 3; i++ {
		conn, err := client.pool.Acquire(ctx)
		if err != nil {
			t.Fatalf("Failed to acquire connection %d: %v", i, err)
		}
		conns = append(conns, conn)
	}

	// Try to acquire one more - should timeout or block
	ctxTimeout, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()

	_, err := client.pool.Acquire(ctxTimeout)
	if err == nil {
		t.Error("Expected error when pool exhausted, got nil")
	}

	// Release connections
	for _, conn := range conns {
		conn.Release()
	}

	// Now acquire should work
	conn, err := client.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("Failed to acquire after release: %v", err)
	}
	conn.Release()
}

func TestPoolContextCancellation(t *testing.T) {
	client := helperCreateClient(t, 2)
	defer client.Close()

	ctx := context.Background()

	// Acquire all connections
	conn1, err := client.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("Failed to acquire first connection: %v", err)
	}

	conn2, err := client.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("Failed to acquire second connection: %v", err)
	}

	// Create context that we'll cancel
	ctxCancel, cancel := context.WithCancel(ctx)

	// Try to acquire with cancellable context in goroutine
	done := make(chan error, 1)
	go func() {
		_, err := client.pool.Acquire(ctxCancel)
		done <- err
	}()

	// Cancel context after brief delay
	time.Sleep(50 * time.Millisecond)
	cancel()

	// Should get context cancelled error
	err = <-done
	if err == nil {
		t.Error("Expected context cancellation error, got nil")
	}

	if err != context.Canceled {
		t.Errorf("Expected context.Canceled, got: %v", err)
	}

	// Cleanup
	conn1.Release()
	conn2.Release()
}

func TestPoolStats(t *testing.T) {
	client := helperCreateClient(t, 10)
	defer client.Close()

	ctx := context.Background()

	// Get initial stats
	stats := client.pool.Stat()
	initialTotal := stats.TotalConns()

	t.Logf("Initial stats: Total=%d, Idle=%d, Max=%d",
		initialTotal, stats.IdleConns(), stats.MaxConns())

	// Acquire some connections
	conns := make([]*Conn, 3)
	for i := 0; i < 3; i++ {
		conn, err := client.pool.Acquire(ctx)
		if err != nil {
			t.Fatalf("Failed to acquire connection %d: %v", i, err)
		}
		conns[i] = conn
	}

	// Check stats with acquired connections
	stats = client.pool.Stat()
	if stats.AcquiredConns() != 3 {
		t.Errorf("Expected 3 acquired connections, got %d", stats.AcquiredConns())
	}

	t.Logf("After acquire: Acquired=%d, Idle=%d, Total=%d",
		stats.AcquiredConns(), stats.IdleConns(), stats.TotalConns())

	// Release connections
	for _, conn := range conns {
		conn.Release()
	}

	// Check final stats
	stats = client.pool.Stat()
	if stats.AcquiredConns() != 0 {
		t.Errorf("Expected 0 acquired connections after release, got %d", stats.AcquiredConns())
	}

	t.Logf("After release: Acquired=%d, Idle=%d, Total=%d",
		stats.AcquiredConns(), stats.IdleConns(), stats.TotalConns())
}

func TestPoolQuery(t *testing.T) {
	client := helperCreateClient(t, 5)
	defer client.Close()

	ctx := context.Background()

	// Test Query (multiple rows)
	rows, err := client.pool.Query(ctx, "SELECT generate_series(1, 5)")
	if err != nil {
		t.Fatalf("Query failed: %v", err)
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		var num int
		if err := rows.Scan(&num); err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		count++
	}

	if count != 5 {
		t.Errorf("Expected 5 rows, got %d", count)
	}

	// Test QueryRow (single row)
	var result int
	err = client.pool.QueryRow(ctx, "SELECT 42").Scan(&result)
	if err != nil {
		t.Fatalf("QueryRow failed: %v", err)
	}

	if result != 42 {
		t.Errorf("Expected result=42, got %d", result)
	}
}

func TestPoolExec(t *testing.T) {
	client := helperCreateClient(t, 5)
	defer client.Close()

	ctx := context.Background()

	// Create a temporary table
	tableName := fmt.Sprintf("test_pool_%d", time.Now().Unix())
	_, err := client.pool.Exec(ctx, fmt.Sprintf("CREATE TEMP TABLE %s (id int, value text)", tableName))
	if err != nil {
		t.Fatalf("Failed to create temp table: %v", err)
	}

	// Insert data
	tag, err := client.pool.Exec(ctx, fmt.Sprintf("INSERT INTO %s (id, value) VALUES ($1, $2)", tableName), 1, "test")
	if err != nil {
		t.Fatalf("Failed to insert: %v", err)
	}

	if tag.RowsAffected() != 1 {
		t.Errorf("Expected 1 row affected, got %d", tag.RowsAffected())
	}

	// Query back
	var id int
	var value string
	err = client.pool.QueryRow(ctx, fmt.Sprintf("SELECT id, value FROM %s WHERE id = $1", tableName), 1).Scan(&id, &value)
	if err != nil {
		t.Fatalf("Failed to query: %v", err)
	}

	if id != 1 || value != "test" {
		t.Errorf("Expected id=1, value='test', got id=%d, value='%s'", id, value)
	}
}

// BenchmarkPoolAcquireRelease benchmarks connection acquisition and release
func BenchmarkPoolAcquireRelease(b *testing.B) {
	server := config.Server(getTestDatabaseURL(&testing.T{}))
	poolConfig := &config.Pool{
		MaxConns:          10,
		MaxConnLifetime:   "30m",
		MaxConnIdleTime:   "5m",
		HealthCheckPeriod: "1m",
		LazyConnect:       false,
	}

	client, err := NewClient(&server, poolConfig)
	if err != nil {
		b.Skipf("Skipping benchmark: no test database: %v", err)
	}
	defer client.Close()

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conn, err := client.pool.Acquire(ctx)
		if err != nil {
			b.Fatalf("Failed to acquire: %v", err)
		}
		conn.Release()
	}
}

// BenchmarkPoolQuery benchmarks simple queries
func BenchmarkPoolQuery(b *testing.B) {
	server := config.Server(getTestDatabaseURL(&testing.T{}))
	poolConfig := &config.Pool{
		MaxConns:          10,
		MaxConnLifetime:   "30m",
		MaxConnIdleTime:   "5m",
		HealthCheckPeriod: "1m",
		LazyConnect:       false,
	}

	client, err := NewClient(&server, poolConfig)
	if err != nil {
		b.Skipf("Skipping benchmark: no test database: %v", err)
	}
	defer client.Close()

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var result int
		err := client.pool.QueryRow(ctx, "SELECT 1").Scan(&result)
		if err != nil {
			b.Fatalf("Query failed: %v", err)
		}
	}
}

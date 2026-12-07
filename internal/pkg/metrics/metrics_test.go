package metrics

import (
	"errors"
	"testing"
	"time"
)

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected string
	}{
		{
			name:     "nil error",
			err:      nil,
			expected: "none",
		},
		{
			name:     "connection refused",
			err:      errors.New("connection refused"),
			expected: "connection_refused",
		},
		{
			name:     "timeout",
			err:      errors.New("context deadline exceeded"),
			expected: "timeout",
		},
		{
			name:     "syntax error",
			err:      errors.New("syntax error at position 10"),
			expected: "syntax_error",
		},
		{
			name:     "permission denied",
			err:      errors.New("permission denied for table users"),
			expected: "permission_denied",
		},
		{
			name:     "deadlock",
			err:      errors.New("deadlock detected"),
			expected: "deadlock",
		},
		{
			name:     "connection reset",
			err:      errors.New("connection reset by peer"),
			expected: "connection_reset",
		},
		{
			name:     "invalid object",
			err:      errors.New("no such table: users"),
			expected: "invalid_object",
		},
		{
			name:     "constraint violation",
			err:      errors.New("duplicate key value violates unique constraint"),
			expected: "constraint_violation",
		},
		{
			name:     "context canceled",
			err:      errors.New("context canceled"),
			expected: "canceled",
		},
		{
			name:     "unknown error",
			err:      errors.New("some random error"),
			expected: "other",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ClassifyError(tt.err)
			if result != tt.expected {
				t.Errorf("ClassifyError(%v) = %v, want %v", tt.err, result, tt.expected)
			}
		})
	}
}

func TestQueryTimer(t *testing.T) {
	// Test successful query
	t.Run("successful query", func(t *testing.T) {
		timer := NewQueryTimer("SELECT", "users", 0)
		time.Sleep(10 * time.Millisecond) // Simulate query execution
		timer.Done(nil)

		// Metrics are recorded but we can't easily verify prometheus metrics in unit tests
		// In real tests, you'd use prometheus testutil
	})

	// Test failed query
	t.Run("failed query", func(t *testing.T) {
		timer := NewQueryTimer("INSERT", "orders", 1)
		time.Sleep(5 * time.Millisecond)
		timer.Done(errors.New("connection refused"))
	})
}

func TestRecordPoolAcquire(t *testing.T) {
	RecordPoolAcquire(0, "rw", 10*time.Millisecond)
	RecordPoolAcquire(1, "ro", 5*time.Millisecond)
	// Metrics are recorded
}

func TestUpdatePoolMetrics(t *testing.T) {
	UpdatePoolMetrics(0, "rw", 50, 10, 100)
	UpdatePoolMetrics(1, "ro", 30, 20, 50)
	// Metrics are updated
}

func TestActiveConnections(t *testing.T) {
	// Test increment
	IncrementActiveConnections()
	IncrementActiveConnections()

	// Test decrement
	DecrementActiveConnections()
}

func TestRecordRoutingDuration(t *testing.T) {
	RecordRoutingDuration(100 * time.Microsecond)
	RecordRoutingDuration(500 * time.Microsecond)
}

func TestRecordClusterQuery(t *testing.T) {
	RecordClusterQuery(0)
	RecordClusterQuery(1)
	RecordClusterQuery(0)
}

func TestRecordShardKeyMiss(t *testing.T) {
	RecordShardKeyMiss()
	RecordShardKeyMiss()
}

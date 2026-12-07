package reliability

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestNewCircuitBreaker(t *testing.T) {
	cb := NewCircuitBreaker("test", nil)

	if cb == nil {
		t.Fatal("NewCircuitBreaker returned nil")
	}

	if cb.State() != StateClosed {
		t.Errorf("New circuit breaker state = %v, want %v", cb.State(), StateClosed)
	}

	if cb.name != "test" {
		t.Errorf("Circuit breaker name = %v, want test", cb.name)
	}
}

func TestCircuitBreakerSuccess(t *testing.T) {
	cb := NewCircuitBreaker("test", DefaultCircuitBreakerConfig())
	ctx := context.Background()

	// Successful calls should keep circuit closed
	for i := 0; i < 10; i++ {
		err := cb.Call(ctx, func(ctx context.Context) error {
			return nil
		})

		if err != nil {
			t.Errorf("Call %d failed: %v", i, err)
		}

		if cb.State() != StateClosed {
			t.Errorf("After success %d, state = %v, want %v", i, cb.State(), StateClosed)
		}
	}
}

func TestCircuitBreakerTrip(t *testing.T) {
	config := &CircuitBreakerConfig{
		MaxFailures:  3,
		Timeout:      1 * time.Second,
		MaxSuccesses: 2,
	}

	cb := NewCircuitBreaker("test", config)
	ctx := context.Background()
	testErr := errors.New("test error")

	// First 2 failures should keep circuit closed
	for i := 0; i < 2; i++ {
		err := cb.Call(ctx, func(ctx context.Context) error {
			return testErr
		})

		if err != testErr {
			t.Errorf("Call %d error = %v, want %v", i, err, testErr)
		}

		if cb.State() != StateClosed {
			t.Errorf("After failure %d, state = %v, want %v", i, cb.State(), StateClosed)
		}
	}

	// Third failure should trip the circuit
	err := cb.Call(ctx, func(ctx context.Context) error {
		return testErr
	})

	if err != testErr {
		t.Errorf("Call error = %v, want %v", err, testErr)
	}

	if cb.State() != StateOpen {
		t.Errorf("After %d failures, state = %v, want %v", config.MaxFailures, cb.State(), StateOpen)
	}

	// Subsequent calls should fail immediately with ErrCircuitOpen
	err = cb.Call(ctx, func(ctx context.Context) error {
		t.Error("Function should not be called when circuit is open")
		return nil
	})

	if err != ErrCircuitOpen {
		t.Errorf("Call with open circuit error = %v, want %v", err, ErrCircuitOpen)
	}
}

func TestCircuitBreakerHalfOpen(t *testing.T) {
	config := &CircuitBreakerConfig{
		MaxFailures:  2,
		Timeout:      100 * time.Millisecond,
		MaxSuccesses: 2,
	}

	cb := NewCircuitBreaker("test", config)
	ctx := context.Background()
	testErr := errors.New("test error")

	// Trip the circuit
	for i := 0; i < 2; i++ {
		cb.Call(ctx, func(ctx context.Context) error {
			return testErr
		})
	}

	if cb.State() != StateOpen {
		t.Fatalf("Circuit should be open, got %v", cb.State())
	}

	// Wait for timeout
	time.Sleep(150 * time.Millisecond)

	// Next call should transition to half-open
	callMade := false
	err := cb.Call(ctx, func(ctx context.Context) error {
		callMade = true
		return nil
	})

	if err != nil {
		t.Errorf("Call in half-open state failed: %v", err)
	}

	if !callMade {
		t.Error("Function was not called in half-open state")
	}

	if cb.State() != StateHalfOpen {
		t.Errorf("After timeout, state = %v, want %v", cb.State(), StateHalfOpen)
	}
}

func TestCircuitBreakerRecovery(t *testing.T) {
	config := &CircuitBreakerConfig{
		MaxFailures:  2,
		Timeout:      100 * time.Millisecond,
		MaxSuccesses: 2,
	}

	cb := NewCircuitBreaker("test", config)
	ctx := context.Background()
	testErr := errors.New("test error")

	// Trip the circuit
	for i := 0; i < 2; i++ {
		cb.Call(ctx, func(ctx context.Context) error {
			return testErr
		})
	}

	if cb.State() != StateOpen {
		t.Fatalf("Circuit should be open, got %v", cb.State())
	}

	// Wait for timeout
	time.Sleep(150 * time.Millisecond)

	// Make 2 successful calls to close the circuit
	for i := 0; i < 2; i++ {
		err := cb.Call(ctx, func(ctx context.Context) error {
			return nil
		})

		if err != nil {
			t.Errorf("Success call %d failed: %v", i, err)
		}
	}

	if cb.State() != StateClosed {
		t.Errorf("After %d successes, state = %v, want %v", config.MaxSuccesses, cb.State(), StateClosed)
	}

	// Circuit should now be working normally
	err := cb.Call(ctx, func(ctx context.Context) error {
		return nil
	})

	if err != nil {
		t.Errorf("Call after recovery failed: %v", err)
	}
}

func TestCircuitBreakerHalfOpenFailure(t *testing.T) {
	config := &CircuitBreakerConfig{
		MaxFailures:  2,
		Timeout:      100 * time.Millisecond,
		MaxSuccesses: 2,
	}

	cb := NewCircuitBreaker("test", config)
	ctx := context.Background()
	testErr := errors.New("test error")

	// Trip the circuit
	for i := 0; i < 2; i++ {
		cb.Call(ctx, func(ctx context.Context) error {
			return testErr
		})
	}

	// Wait for timeout to enter half-open
	time.Sleep(150 * time.Millisecond)

	// Fail in half-open state - should go back to open
	err := cb.Call(ctx, func(ctx context.Context) error {
		return testErr
	})

	if err != testErr {
		t.Errorf("Call error = %v, want %v", err, testErr)
	}

	if cb.State() != StateOpen {
		t.Errorf("After failure in half-open, state = %v, want %v", cb.State(), StateOpen)
	}

	// Should reject calls immediately
	err = cb.Call(ctx, func(ctx context.Context) error {
		t.Error("Function should not be called")
		return nil
	})

	if err != ErrCircuitOpen {
		t.Errorf("Call error = %v, want %v", err, ErrCircuitOpen)
	}
}

func TestCircuitBreakerReset(t *testing.T) {
	config := &CircuitBreakerConfig{
		MaxFailures:  2,
		Timeout:      1 * time.Second,
		MaxSuccesses: 2,
	}

	cb := NewCircuitBreaker("test", config)
	ctx := context.Background()
	testErr := errors.New("test error")

	// Trip the circuit
	for i := 0; i < 2; i++ {
		cb.Call(ctx, func(ctx context.Context) error {
			return testErr
		})
	}

	if cb.State() != StateOpen {
		t.Fatalf("Circuit should be open, got %v", cb.State())
	}

	// Manually reset
	cb.Reset()

	if cb.State() != StateClosed {
		t.Errorf("After reset, state = %v, want %v", cb.State(), StateClosed)
	}

	if cb.Failures() != 0 {
		t.Errorf("After reset, failures = %d, want 0", cb.Failures())
	}

	// Should work normally now
	err := cb.Call(ctx, func(ctx context.Context) error {
		return nil
	})

	if err != nil {
		t.Errorf("Call after reset failed: %v", err)
	}
}

func TestCircuitBreakerConcurrency(t *testing.T) {
	config := &CircuitBreakerConfig{
		MaxFailures:  10,
		Timeout:      100 * time.Millisecond,
		MaxSuccesses: 2,
	}

	cb := NewCircuitBreaker("test", config)
	ctx := context.Background()

	var wg sync.WaitGroup
	successCount := 0
	errorCount := 0
	var mu sync.Mutex

	// Run 100 concurrent calls
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()

			err := cb.Call(ctx, func(ctx context.Context) error {
				// Simulate some work
				time.Sleep(1 * time.Millisecond)
				// Fail every 5th call
				if id%5 == 0 {
					return errors.New("simulated error")
				}
				return nil
			})

			mu.Lock()
			if err != nil {
				errorCount++
			} else {
				successCount++
			}
			mu.Unlock()
		}(i)
	}

	wg.Wait()

	t.Logf("Success: %d, Errors: %d, Final state: %v", successCount, errorCount, cb.State())

	if successCount+errorCount != 100 {
		t.Errorf("Total calls = %d, want 100", successCount+errorCount)
	}
}

func TestCircuitBreakerStateChangeCallback(t *testing.T) {
	stateChanges := make([]struct{ from, to CircuitState }, 0)
	var mu sync.Mutex

	config := &CircuitBreakerConfig{
		MaxFailures:  2,
		Timeout:      100 * time.Millisecond,
		MaxSuccesses: 2,
		OnStateChange: func(from, to CircuitState) {
			mu.Lock()
			stateChanges = append(stateChanges, struct{ from, to CircuitState }{from, to})
			mu.Unlock()
		},
	}

	cb := NewCircuitBreaker("test", config)
	ctx := context.Background()
	testErr := errors.New("test error")

	// Trip the circuit (closed -> open)
	for i := 0; i < 2; i++ {
		cb.Call(ctx, func(ctx context.Context) error {
			return testErr
		})
	}

	// Wait for callback to be called
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	if len(stateChanges) != 1 {
		t.Errorf("Expected 1 state change, got %d", len(stateChanges))
	} else if stateChanges[0].from != StateClosed || stateChanges[0].to != StateOpen {
		t.Errorf("Expected transition from Closed to Open, got %v -> %v",
			stateChanges[0].from, stateChanges[0].to)
	}
	mu.Unlock()
}

func TestCircuitBreakerGetStats(t *testing.T) {
	cb := NewCircuitBreaker("test-stats", DefaultCircuitBreakerConfig())
	ctx := context.Background()
	testErr := errors.New("test error")

	// Make some calls
	cb.Call(ctx, func(ctx context.Context) error { return nil })
	cb.Call(ctx, func(ctx context.Context) error { return testErr })

	stats := cb.GetStats()

	if stats.Name != "test-stats" {
		t.Errorf("Stats name = %v, want test-stats", stats.Name)
	}

	if stats.State != StateClosed {
		t.Errorf("Stats state = %v, want %v", stats.State, StateClosed)
	}

	if stats.Failures != 1 {
		t.Errorf("Stats failures = %d, want 1", stats.Failures)
	}

	if stats.TimeInState <= 0 {
		t.Error("Stats TimeInState should be positive")
	}
}

func TestCircuitStateString(t *testing.T) {
	tests := []struct {
		state CircuitState
		want  string
	}{
		{StateClosed, "closed"},
		{StateOpen, "open"},
		{StateHalfOpen, "half-open"},
		{CircuitState(99), "unknown"},
	}

	for _, tt := range tests {
		got := tt.state.String()
		if got != tt.want {
			t.Errorf("CircuitState(%d).String() = %v, want %v", tt.state, got, tt.want)
		}
	}
}

// Benchmark tests
func BenchmarkCircuitBreakerSuccess(b *testing.B) {
	cb := NewCircuitBreaker("bench", DefaultCircuitBreakerConfig())
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cb.Call(ctx, func(ctx context.Context) error {
			return nil
		})
	}
}

func BenchmarkCircuitBreakerOpen(b *testing.B) {
	config := &CircuitBreakerConfig{
		MaxFailures:  1,
		Timeout:      1 * time.Hour, // Keep it open
		MaxSuccesses: 2,
	}
	cb := NewCircuitBreaker("bench", config)
	ctx := context.Background()

	// Trip the circuit
	cb.Call(ctx, func(ctx context.Context) error {
		return errors.New("error")
	})

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cb.Call(ctx, func(ctx context.Context) error {
			return nil
		})
	}
}

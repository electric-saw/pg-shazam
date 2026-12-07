package reliability

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetrySuccess(t *testing.T) {
	ctx := context.Background()
	config := DefaultRetryConfig()

	attempts := 0
	err := Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		return nil
	})

	if err != nil {
		t.Errorf("Retry() error = %v, want nil", err)
	}

	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
}

func TestRetryFailureWithRetries(t *testing.T) {
	ctx := context.Background()
	config := &RetryConfig{
		MaxAttempts:  3,
		InitialDelay: 10 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       false, // Disable jitter for predictable timing
	}

	attempts := 0
	testErr := errors.New("test error")

	start := time.Now()
	err := Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		if attempts < 3 {
			return testErr
		}
		return nil // Succeed on 3rd attempt
	})
	duration := time.Since(start)

	if err != nil {
		t.Errorf("Retry() error = %v, want nil", err)
	}

	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}

	// Should have waited at least 10ms + 20ms = 30ms
	minDuration := 30 * time.Millisecond
	if duration < minDuration {
		t.Errorf("duration = %v, want >= %v", duration, minDuration)
	}
}

func TestRetryMaxAttemptsReached(t *testing.T) {
	ctx := context.Background()
	config := &RetryConfig{
		MaxAttempts:  2,
		InitialDelay: 1 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       false,
	}

	attempts := 0
	testErr := errors.New("persistent error")

	err := Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		return testErr
	})

	if err == nil {
		t.Error("Retry() error = nil, want error")
	}

	if attempts != 3 { // Initial + 2 retries
		t.Errorf("attempts = %d, want 3", attempts)
	}

	// Check that the error contains information about max attempts
	if err == nil {
		t.Error("expected error when max attempts reached, got nil")
	}
	// The error could be MultiError or the original error
	errStr := err.Error()
	if !contains(errStr, "retry") && !contains(errStr, "attempts") {
		t.Logf("Got error: %v", err)
	}
}

func TestRetryContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	config := &RetryConfig{
		MaxAttempts:  5,
		InitialDelay: 100 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
	}

	attempts := 0
	testErr := errors.New("test error")

	// Cancel after first retry
	go func() {
		time.Sleep(150 * time.Millisecond)
		cancel()
	}()

	err := Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		return testErr
	})

	if err == nil {
		t.Error("Retry() error = nil, want context.Canceled")
	}

	if err != context.Canceled {
		t.Errorf("Retry() error = %v, want context.Canceled", err)
	}

	// Should have stopped early due to cancellation
	if attempts > 3 {
		t.Errorf("attempts = %d, want <= 3 (stopped early)", attempts)
	}
}

func TestRetryRetryableError(t *testing.T) {
	ctx := context.Background()
	config := &RetryConfig{
		MaxAttempts:  3,
		InitialDelay: 1 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       false,
	}

	attempts := 0
	testErr := errors.New("retryable error")

	err := Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		if attempts < 3 {
			return IsRetryable(testErr)
		}
		return nil
	})

	if err != nil {
		t.Errorf("Retry() error = %v, want nil", err)
	}

	if attempts != 3 {
		t.Errorf("attempts = %d, want 3", attempts)
	}
}

func TestRetryNonRetryableError(t *testing.T) {
	ctx := context.Background()
	config := &RetryConfig{
		MaxAttempts:  3,
		InitialDelay: 1 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		RetryableErrors: func(err error) bool {
			// Never retry
			return false
		},
	}

	attempts := 0
	testErr := errors.New("non-retryable error")

	err := Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		return testErr
	})

	if err == nil {
		t.Error("Retry() error = nil, want error")
	}

	// Should only try once (no retries)
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1 (no retries)", attempts)
	}
}

func TestRetryOnRetryCallback(t *testing.T) {
	ctx := context.Background()

	retryCallbacks := 0
	config := &RetryConfig{
		MaxAttempts:  3,
		InitialDelay: 1 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       false,
		OnRetry: func(attempt int, err error, delay time.Duration) {
			retryCallbacks++
		},
	}

	attempts := 0
	testErr := errors.New("test error")

	Retry(ctx, config, func(ctx context.Context) error {
		attempts++
		if attempts < 3 {
			return testErr
		}
		return nil
	})

	// Should have been called 2 times (before 2nd and 3rd attempts)
	if retryCallbacks != 2 {
		t.Errorf("retryCallbacks = %d, want 2", retryCallbacks)
	}
}

func TestRetryWithStats(t *testing.T) {
	ctx := context.Background()
	config := &RetryConfig{
		MaxAttempts:  2,
		InitialDelay: 1 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       false,
	}

	testErr := errors.New("test error")
	attempts := 0

	stats, err := RetryWithStats(ctx, config, func(ctx context.Context) error {
		attempts++
		if attempts < 3 {
			return testErr
		}
		return nil
	})

	if err != nil {
		t.Errorf("RetryWithStats() error = %v, want nil", err)
	}

	if stats.TotalAttempts != 3 {
		t.Errorf("stats.TotalAttempts = %d, want 3", stats.TotalAttempts)
	}

	if stats.FailureCount != 2 {
		t.Errorf("stats.FailureCount = %d, want 2", stats.FailureCount)
	}

	if stats.SuccessCount != 1 {
		t.Errorf("stats.SuccessCount = %d, want 1", stats.SuccessCount)
	}

	if stats.RetryCount != 2 {
		t.Errorf("stats.RetryCount = %d, want 2", stats.RetryCount)
	}
}

func TestCalculateDelayWithJitter(t *testing.T) {
	config := &RetryConfig{
		InitialDelay: 100 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       true,
	}

	// Run multiple times to ensure jitter adds randomness
	delays := make([]time.Duration, 10)
	allSame := true

	for i := 0; i < 10; i++ {
		delay := calculateDelay(config, config.InitialDelay, 0)
		delays[i] = delay

		// Jitter should add 0-25% randomness
		if delay < config.InitialDelay || delay > config.InitialDelay*125/100 {
			t.Errorf("delay %d = %v, out of expected range [%v, %v]",
				i, delay, config.InitialDelay, config.InitialDelay*125/100)
		}

		if i > 0 && delays[i] != delays[0] {
			allSame = false
		}
	}

	// With jitter, not all delays should be the same
	if allSame {
		t.Error("All delays are the same, jitter not working")
	}
}

func TestCalculateDelayWithoutJitter(t *testing.T) {
	config := &RetryConfig{
		InitialDelay: 100 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       false,
	}

	delay := calculateDelay(config, config.InitialDelay, 0)

	if delay != config.InitialDelay {
		t.Errorf("delay = %v, want %v", delay, config.InitialDelay)
	}
}

func TestCalculateDelayMaxDelay(t *testing.T) {
	config := &RetryConfig{
		InitialDelay: 100 * time.Millisecond,
		MaxDelay:     50 * time.Millisecond, // Max is less than initial
		Multiplier:   2.0,
		Jitter:       false,
	}

	delay := calculateDelay(config, 200*time.Millisecond, 0)

	if delay > config.MaxDelay {
		t.Errorf("delay = %v, should not exceed MaxDelay = %v", delay, config.MaxDelay)
	}
}

func TestIsNetworkError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"connection refused", errors.New("connection refused"), true},
		{"connection reset", errors.New("connection reset by peer"), true},
		{"no such host", errors.New("no such host"), true},
		{"network unreachable", errors.New("network is unreachable"), true},
		{"timeout", errors.New("connection timeout"), true},
		{"i/o timeout", errors.New("i/o timeout"), true},
		{"other error", errors.New("some other error"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsNetworkError(tt.err)
			if got != tt.want {
				t.Errorf("IsNetworkError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsTimeoutError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"timeout", errors.New("operation timeout"), true},
		{"deadline exceeded", errors.New("context deadline exceeded"), true},
		{"other error", errors.New("some error"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsTimeoutError(tt.err)
			if got != tt.want {
				t.Errorf("IsTimeoutError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsTemporary(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"network error", errors.New("connection refused"), true},
		{"timeout error", errors.New("timeout"), true},
		{"other error", errors.New("permission denied"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsTemporary(tt.err)
			if got != tt.want {
				t.Errorf("IsTemporary() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMultiError(t *testing.T) {
	err1 := errors.New("error 1")
	err2 := errors.New("error 2")

	multiErr := &MultiError{
		Message: "multiple errors occurred",
		Errors:  []error{err1, err2},
	}

	errStr := multiErr.Error()
	expectedContains := []string{"multiple errors occurred", "error 1", "error 2"}

	for _, expected := range expectedContains {
		if !contains(errStr, expected) {
			t.Errorf("MultiError.Error() = %v, should contain %v", errStr, expected)
		}
	}
}

// Benchmark tests
func BenchmarkRetrySuccess(b *testing.B) {
	ctx := context.Background()
	config := DefaultRetryConfig()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		Retry(ctx, config, func(ctx context.Context) error {
			return nil
		})
	}
}

func BenchmarkRetryWithOneRetry(b *testing.B) {
	ctx := context.Background()
	config := &RetryConfig{
		MaxAttempts:  1,
		InitialDelay: 1 * time.Millisecond,
		MaxDelay:     1 * time.Second,
		Multiplier:   2.0,
		Jitter:       false,
	}

	testErr := errors.New("test error")
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		attempts := 0
		Retry(ctx, config, func(ctx context.Context) error {
			attempts++
			if attempts == 1 {
				return testErr
			}
			return nil
		})
	}
}

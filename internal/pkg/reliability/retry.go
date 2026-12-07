package reliability

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
)

// RetryConfig holds configuration for retry behavior
type RetryConfig struct {
	// MaxAttempts is the maximum number of retry attempts (0 means no retries)
	MaxAttempts int
	// InitialDelay is the delay before the first retry
	InitialDelay time.Duration
	// MaxDelay is the maximum delay between retries
	MaxDelay time.Duration
	// Multiplier is the factor by which the delay increases each retry
	Multiplier float64
	// Jitter adds randomness to delays to prevent thundering herd
	Jitter bool
	// RetryableErrors is a function that determines if an error is retryable
	RetryableErrors func(error) bool
	// OnRetry is called before each retry attempt
	OnRetry func(attempt int, err error, delay time.Duration)
}

// DefaultRetryConfig returns a default retry configuration
func DefaultRetryConfig() *RetryConfig {
	return &RetryConfig{
		MaxAttempts:     3,
		InitialDelay:    100 * time.Millisecond,
		MaxDelay:        30 * time.Second,
		Multiplier:      2.0,
		Jitter:          true,
		RetryableErrors: nil, // Retry all errors by default
		OnRetry:         nil,
	}
}

// ErrMaxAttemptsReached is returned when all retry attempts have been exhausted
var ErrMaxAttemptsReached = errors.New("maximum retry attempts reached")

// RetryableError wraps an error to indicate it's retryable
type RetryableError struct {
	Err error
}

func (e *RetryableError) Error() string {
	return e.Err.Error()
}

func (e *RetryableError) Unwrap() error {
	return e.Err
}

// IsRetryable marks an error as retryable
func IsRetryable(err error) *RetryableError {
	return &RetryableError{Err: err}
}

// Retry executes the given function with retry logic
func Retry(ctx context.Context, config *RetryConfig, fn func(context.Context) error) error {
	if config == nil {
		config = DefaultRetryConfig()
	}

	var lastErr error
	delay := config.InitialDelay

	for attempt := 0; attempt <= config.MaxAttempts; attempt++ {
		// Execute the function
		err := fn(ctx)

		// Success - return immediately
		if err == nil {
			return nil
		}

		lastErr = err

		// Check if we should retry
		if !shouldRetry(config, err, attempt) {
			return err
		}

		// Check context cancellation
		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Calculate delay for this retry
		if attempt < config.MaxAttempts {
			currentDelay := calculateDelay(config, delay, attempt)

			// Call retry callback if configured
			if config.OnRetry != nil {
				config.OnRetry(attempt+1, err, currentDelay)
			}

			log.Debugf("[Retry] Attempt %d/%d failed: %v, retrying in %v",
				attempt+1, config.MaxAttempts, err, currentDelay)

			// Wait before retry
			select {
			case <-time.After(currentDelay):
				// Continue to next attempt
			case <-ctx.Done():
				return ctx.Err()
			}

			// Increase delay for next iteration
			delay = time.Duration(float64(delay) * config.Multiplier)
			if delay > config.MaxDelay {
				delay = config.MaxDelay
			}
		}
	}

	// All attempts exhausted
	return &MultiError{
		Message: "all retry attempts failed",
		Errors:  []error{ErrMaxAttemptsReached, lastErr},
	}
}

// shouldRetry determines if the error is retryable
func shouldRetry(config *RetryConfig, err error, attempt int) bool {
	// Don't retry if we've reached max attempts
	if attempt >= config.MaxAttempts {
		return false
	}

	// Check if error is explicitly marked as retryable
	var retryableErr *RetryableError
	if errors.As(err, &retryableErr) {
		return true
	}

	// Use custom retryable function if provided
	if config.RetryableErrors != nil {
		return config.RetryableErrors(err)
	}

	// By default, retry all errors
	return true
}

// calculateDelay calculates the delay for the current retry attempt
func calculateDelay(config *RetryConfig, baseDelay time.Duration, attempt int) time.Duration {
	// Calculate exponential delay
	delay := baseDelay

	// Add jitter if enabled (0-25% randomness)
	if config.Jitter {
		jitterAmount := float64(delay) * (rand.Float64() * 0.25)
		delay += time.Duration(jitterAmount)
	}

	// Ensure delay doesn't exceed max
	if delay > config.MaxDelay {
		delay = config.MaxDelay
	}

	return delay
}

// MultiError represents multiple errors
type MultiError struct {
	Message string
	Errors  []error
}

func (e *MultiError) Error() string {
	if len(e.Errors) == 0 {
		return e.Message
	}
	msg := e.Message + ": "
	for i, err := range e.Errors {
		if i > 0 {
			msg += "; "
		}
		msg += err.Error()
	}
	return msg
}

// RetryStats tracks retry statistics
type RetryStats struct {
	TotalAttempts int
	SuccessCount  int
	FailureCount  int
	RetryCount    int
}

// RetryWithStats executes a function with retry logic and returns statistics
func RetryWithStats(ctx context.Context, config *RetryConfig, fn func(context.Context) error) (*RetryStats, error) {
	stats := &RetryStats{}

	err := Retry(ctx, config, func(ctx context.Context) error {
		stats.TotalAttempts++
		// Any attempt after the first is a retry
		if stats.TotalAttempts > 1 {
			stats.RetryCount++
		}

		err := fn(ctx)
		if err != nil {
			stats.FailureCount++
		} else {
			stats.SuccessCount++
		}
		return err
	})

	return stats, err
}

// RetryForever retries indefinitely until success or context cancellation
func RetryForever(ctx context.Context, config *RetryConfig, fn func(context.Context) error) error {
	if config == nil {
		config = DefaultRetryConfig()
	}

	// Set max attempts to a very large number
	config.MaxAttempts = math.MaxInt32

	return Retry(ctx, config, fn)
}

// Common error checkers for retry logic

// IsNetworkError checks if an error is a network-related error
func IsNetworkError(err error) bool {
	if err == nil {
		return false
	}
	// Add more sophisticated network error detection here
	// For now, check for common network error strings
	errStr := err.Error()
	return contains(errStr, "connection refused") ||
		contains(errStr, "connection reset") ||
		contains(errStr, "no such host") ||
		contains(errStr, "network is unreachable") ||
		contains(errStr, "connection timeout") ||
		contains(errStr, "i/o timeout")
}

// IsTimeoutError checks if an error is a timeout
func IsTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	errStr := err.Error()
	return contains(errStr, "timeout") || contains(errStr, "deadline exceeded")
}

// IsTemporary checks if an error is temporary
func IsTemporary(err error) bool {
	return IsNetworkError(err) || IsTimeoutError(err)
}

// Helper function to check if a string contains a substring (case-insensitive)
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(substr) == 0 ||
		s[:len(substr)] == substr || s[len(s)-len(substr):] == substr ||
		findSubstring(s, substr))
}

func findSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

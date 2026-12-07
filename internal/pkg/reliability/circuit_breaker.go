package reliability

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/metrics"
)

// CircuitState represents the current state of the circuit breaker
type CircuitState int

const (
	// StateClosed means the circuit is closed and requests are allowed
	StateClosed CircuitState = iota
	// StateOpen means the circuit is open and requests are rejected
	StateOpen
	// StateHalfOpen means the circuit is testing if the backend has recovered
	StateHalfOpen
)

// String returns the string representation of the circuit state
func (s CircuitState) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateOpen:
		return "open"
	case StateHalfOpen:
		return "half-open"
	default:
		return "unknown"
	}
}

// CircuitBreakerConfig holds configuration for the circuit breaker
type CircuitBreakerConfig struct {
	// MaxFailures is the number of consecutive failures before opening the circuit
	MaxFailures uint32
	// Timeout is how long to wait before transitioning from Open to Half-Open
	Timeout time.Duration
	// MaxSuccesses is the number of consecutive successes in Half-Open state before closing
	MaxSuccesses uint32
	// OnStateChange is called when the circuit state changes
	OnStateChange func(from, to CircuitState)
}

// DefaultCircuitBreakerConfig returns a default configuration
func DefaultCircuitBreakerConfig() *CircuitBreakerConfig {
	return &CircuitBreakerConfig{
		MaxFailures:   5,
		Timeout:       60 * time.Second,
		MaxSuccesses:  2,
		OnStateChange: nil,
	}
}

// CircuitBreaker implements the circuit breaker pattern
type CircuitBreaker struct {
	config         *CircuitBreakerConfig
	state          CircuitState
	failures       uint32
	successes      uint32
	lastFailTime   time.Time
	lastStateChange time.Time
	mu             sync.RWMutex
	name           string // For logging and metrics
}

// NewCircuitBreaker creates a new circuit breaker with the given configuration
func NewCircuitBreaker(name string, config *CircuitBreakerConfig) *CircuitBreaker {
	if config == nil {
		config = DefaultCircuitBreakerConfig()
	}

	return &CircuitBreaker{
		name:            name,
		config:          config,
		state:           StateClosed,
		lastStateChange: time.Now(),
	}
}

// ErrCircuitOpen is returned when the circuit breaker is open
var ErrCircuitOpen = errors.New("circuit breaker is open")

// Call executes the given function if the circuit breaker allows it
func (cb *CircuitBreaker) Call(ctx context.Context, fn func(context.Context) error) error {
	// Check if we can proceed
	if err := cb.beforeCall(); err != nil {
		return err
	}

	// Execute the function
	err := fn(ctx)

	// Record the result
	cb.afterCall(err)

	return err
}

// beforeCall checks if the call should be allowed
func (cb *CircuitBreaker) beforeCall() error {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case StateClosed:
		// Circuit is closed, allow the call
		return nil

	case StateOpen:
		// Check if we should transition to half-open
		if time.Since(cb.lastFailTime) > cb.config.Timeout {
			cb.setState(StateHalfOpen)
			return nil
		}
		// Circuit is still open, reject the call
		metrics.RecordCircuitBreakerReject(cb.name)
		return ErrCircuitOpen

	case StateHalfOpen:
		// Allow the call to test if the backend has recovered
		return nil

	default:
		metrics.RecordCircuitBreakerReject(cb.name)
		return ErrCircuitOpen
	}
}

// afterCall records the result of the call and updates the circuit state
func (cb *CircuitBreaker) afterCall(err error) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if err != nil {
		cb.onFailure()
	} else {
		cb.onSuccess()
	}
}

// onFailure handles a failed call
func (cb *CircuitBreaker) onFailure() {
	cb.failures++
	cb.successes = 0
	cb.lastFailTime = time.Now()

	switch cb.state {
	case StateClosed:
		if cb.failures >= cb.config.MaxFailures {
			cb.setState(StateOpen)
		}

	case StateHalfOpen:
		// Failed during testing, go back to open
		cb.setState(StateOpen)
	}
}

// onSuccess handles a successful call
func (cb *CircuitBreaker) onSuccess() {
	cb.successes++

	switch cb.state {
	case StateClosed:
		// Reset failure count on success
		cb.failures = 0

	case StateHalfOpen:
		// Check if we should close the circuit
		if cb.successes >= cb.config.MaxSuccesses {
			cb.failures = 0
			cb.setState(StateClosed)
		}
	}
}

// setState changes the circuit state and triggers the callback
func (cb *CircuitBreaker) setState(newState CircuitState) {
	oldState := cb.state
	if oldState == newState {
		return
	}

	cb.state = newState
	cb.lastStateChange = time.Now()

	log.Infof("[CircuitBreaker:%s] State changed: %s -> %s (failures: %d, successes: %d)",
		cb.name, oldState.String(), newState.String(), cb.failures, cb.successes)

	// Update metrics
	metrics.UpdateCircuitBreakerState(cb.name, int(newState))
	metrics.UpdateCircuitBreakerFailures(cb.name, cb.failures)
	metrics.UpdateCircuitBreakerSuccesses(cb.name, cb.successes)

	// Call the state change callback if configured
	if cb.config.OnStateChange != nil {
		// Call in a goroutine to avoid blocking
		go cb.config.OnStateChange(oldState, newState)
	}
}

// State returns the current state of the circuit breaker
func (cb *CircuitBreaker) State() CircuitState {
	cb.mu.RLock()
	defer cb.mu.RUnlock()
	return cb.state
}

// Failures returns the current failure count
func (cb *CircuitBreaker) Failures() uint32 {
	cb.mu.RLock()
	defer cb.mu.RUnlock()
	return cb.failures
}

// Successes returns the current success count (relevant in half-open state)
func (cb *CircuitBreaker) Successes() uint32 {
	cb.mu.RLock()
	defer cb.mu.RUnlock()
	return cb.successes
}

// Reset manually resets the circuit breaker to closed state
func (cb *CircuitBreaker) Reset() {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	oldState := cb.state
	cb.state = StateClosed
	cb.failures = 0
	cb.successes = 0
	cb.lastStateChange = time.Now()

	if oldState != StateClosed {
		log.Infof("[CircuitBreaker:%s] Manually reset to closed state", cb.name)
	}
}

// Stats returns statistics about the circuit breaker
type CircuitBreakerStats struct {
	Name            string
	State           CircuitState
	Failures        uint32
	Successes       uint32
	LastFailTime    time.Time
	LastStateChange time.Time
	TimeInState     time.Duration
}

// GetStats returns current statistics
func (cb *CircuitBreaker) GetStats() CircuitBreakerStats {
	cb.mu.RLock()
	defer cb.mu.RUnlock()

	return CircuitBreakerStats{
		Name:            cb.name,
		State:           cb.state,
		Failures:        cb.failures,
		Successes:       cb.successes,
		LastFailTime:    cb.lastFailTime,
		LastStateChange: cb.lastStateChange,
		TimeInState:     time.Since(cb.lastStateChange),
	}
}

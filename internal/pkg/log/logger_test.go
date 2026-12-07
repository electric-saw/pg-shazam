package log

import (
	"context"
	"testing"

	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/sdk/trace"
)

func TestWithContext(t *testing.T) {
	// Initialize a tracer provider for testing
	tp := trace.NewTracerProvider()
	otel.SetTracerProvider(tp)
	defer tp.Shutdown(context.Background())

	// Create a span
	tracer := otel.Tracer("test")
	ctx, span := tracer.Start(context.Background(), "test-span")
	defer span.End()

	// Get logger with context
	entry := WithContext(ctx)

	if entry == nil {
		t.Error("WithContext() returned nil")
	}

	// Check that trace_id and span_id fields are present
	if _, ok := entry.Data["trace_id"]; !ok {
		t.Error("WithContext() entry missing trace_id field")
	}

	if _, ok := entry.Data["span_id"]; !ok {
		t.Error("WithContext() entry missing span_id field")
	}
}

func TestWithContextNoSpan(t *testing.T) {
	// Test with context that has no span
	ctx := context.Background()
	entry := WithContext(ctx)

	if entry == nil {
		t.Error("WithContext() returned nil for context without span")
	}

	// Should not have trace fields
	if _, ok := entry.Data["trace_id"]; ok {
		t.Error("WithContext() should not have trace_id for context without span")
	}
}

func TestWithQuery(t *testing.T) {
	entry := logrus.NewEntry(logrus.StandardLogger())
	entry = WithQuery(entry, "SELECT", "users", 1)

	expectedFields := map[string]interface{}{
		"operation":  "SELECT",
		"table":      "users",
		"cluster_id": 1,
	}

	for key, expectedValue := range expectedFields {
		actualValue, ok := entry.Data[key]
		if !ok {
			t.Errorf("WithQuery() missing field: %s", key)
			continue
		}

		if actualValue != expectedValue {
			t.Errorf("WithQuery() field %s = %v, want %v", key, actualValue, expectedValue)
		}
	}
}

func TestWithError(t *testing.T) {
	entry := logrus.NewEntry(logrus.StandardLogger())
	testErr := &testError{msg: "test error"}
	entry = WithError(entry, testErr)

	if _, ok := entry.Data["error"]; !ok {
		t.Error("WithError() missing error field")
	}

	errorMsg, ok := entry.Data["error"].(string)
	if !ok {
		t.Error("WithError() error field is not a string")
	}

	if errorMsg != "test error" {
		t.Errorf("WithError() error = %v, want %v", errorMsg, "test error")
	}
}

func TestWithErrorNil(t *testing.T) {
	entry := logrus.NewEntry(logrus.StandardLogger())
	entry = WithError(entry, nil)

	// Should not add error field if error is nil
	if _, ok := entry.Data["error"]; ok {
		t.Error("WithError(nil) should not add error field")
	}
}

func TestWithPool(t *testing.T) {
	entry := logrus.NewEntry(logrus.StandardLogger())
	entry = WithPool(entry, 0, "rw", 10, 20)

	expectedFields := map[string]interface{}{
		"cluster_id":   0,
		"pool_type":    "rw",
		"active_conns": int32(10),
		"max_conns":    int32(20),
		"utilization":  50.0,
	}

	for key, expectedValue := range expectedFields {
		actualValue, ok := entry.Data[key]
		if !ok {
			t.Errorf("WithPool() missing field: %s", key)
			continue
		}

		if actualValue != expectedValue {
			t.Errorf("WithPool() field %s = %v, want %v", key, actualValue, expectedValue)
		}
	}
}

func TestWithClient(t *testing.T) {
	entry := logrus.NewEntry(logrus.StandardLogger())
	entry = WithClient(entry, "192.168.1.100:54321", "testuser", "testdb")

	expectedFields := map[string]interface{}{
		"client_addr": "192.168.1.100:54321",
		"username":    "testuser",
		"database":    "testdb",
	}

	for key, expectedValue := range expectedFields {
		actualValue, ok := entry.Data[key]
		if !ok {
			t.Errorf("WithClient() missing field: %s", key)
			continue
		}

		if actualValue != expectedValue {
			t.Errorf("WithClient() field %s = %v, want %v", key, actualValue, expectedValue)
		}
	}
}

func TestContextInfof(t *testing.T) {
	// Test that ContextInfof doesn't panic
	ctx := context.Background()
	ContextInfof(ctx, "test message %s", "arg")
}

func TestContextWarnf(t *testing.T) {
	// Test that ContextWarnf doesn't panic
	ctx := context.Background()
	ContextWarnf(ctx, "test message %s", "arg")
}

func TestContextErrorf(t *testing.T) {
	// Test that ContextErrorf doesn't panic
	ctx := context.Background()
	ContextErrorf(ctx, "test message %s", "arg")
}

func TestContextDebugf(t *testing.T) {
	// Test that ContextDebugf doesn't panic
	ctx := context.Background()
	ContextDebugf(ctx, "test message %s", "arg")
}

func TestSetJSONFormat(t *testing.T) {
	// Save current formatter
	oldFormatter := logrus.StandardLogger().Formatter

	// Set JSON format
	SetJSONFormat()

	// Check that formatter is JSONFormatter
	if _, ok := logrus.StandardLogger().Formatter.(*logrus.JSONFormatter); !ok {
		t.Error("SetJSONFormat() did not set JSONFormatter")
	}

	// Restore old formatter
	logrus.StandardLogger().Formatter = oldFormatter
}

func TestChainedHelpers(t *testing.T) {
	// Test chaining multiple helper functions
	entry := logrus.NewEntry(logrus.StandardLogger())
	entry = WithQuery(entry, "SELECT", "users", 1)
	entry = WithClient(entry, "192.168.1.100:54321", "testuser", "testdb")
	entry = WithError(entry, &testError{msg: "test error"})

	// Check all fields are present
	expectedFields := []string{"operation", "table", "cluster_id", "client_addr", "username", "database", "error"}
	for _, field := range expectedFields {
		if _, ok := entry.Data[field]; !ok {
			t.Errorf("Chained helpers missing field: %s", field)
		}
	}
}

// Helper types for testing
type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

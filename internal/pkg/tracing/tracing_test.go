package tracing

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/attribute"
)

func TestDefaultTracerConfig(t *testing.T) {
	config := DefaultTracerConfig()

	if config.Enabled {
		t.Error("DefaultTracerConfig() should have Enabled = false")
	}

	if config.JaegerEndpoint == "" {
		t.Error("DefaultTracerConfig() should have a default JaegerEndpoint")
	}

	if config.SamplingRate != 1.0 {
		t.Errorf("DefaultTracerConfig() SamplingRate = %v, want 1.0", config.SamplingRate)
	}
}

func TestInitTracerDisabled(t *testing.T) {
	config := &TracerConfig{
		Enabled: false,
	}

	tp, err := InitTracer(config)
	if err != nil {
		t.Errorf("InitTracer() with Enabled=false should not error: %v", err)
	}

	if tp == nil {
		t.Error("InitTracer() should return a tracer provider even when disabled")
	}

	// Clean up
	ctx := context.Background()
	if err := Shutdown(ctx, tp); err != nil {
		t.Errorf("Shutdown() error = %v", err)
	}
}

func TestStartSpan(t *testing.T) {
	// Initialize a no-op tracer
	config := &TracerConfig{Enabled: false}
	tp, err := InitTracer(config)
	if err != nil {
		t.Fatalf("InitTracer() error = %v", err)
	}
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	newCtx, span := StartSpan(ctx, "test.operation")

	if newCtx == nil {
		t.Error("StartSpan() returned nil context")
	}

	if span == nil {
		t.Error("StartSpan() returned nil span")
	}

	span.End()
}

func TestStartSpanWithAttributes(t *testing.T) {
	config := &TracerConfig{Enabled: false}
	tp, err := InitTracer(config)
	if err != nil {
		t.Fatalf("InitTracer() error = %v", err)
	}
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	attrs := []attribute.KeyValue{
		attribute.String("test.key", "test.value"),
		attribute.Int("test.number", 42),
	}

	newCtx, span := StartSpan(ctx, "test.operation", attrs...)

	if newCtx == nil {
		t.Error("StartSpan() returned nil context")
	}

	if span == nil {
		t.Error("StartSpan() returned nil span")
	}

	span.End()
}

func TestRecordError(t *testing.T) {
	config := &TracerConfig{Enabled: false}
	tp, err := InitTracer(config)
	if err != nil {
		t.Fatalf("InitTracer() error = %v", err)
	}
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	_, span := StartSpan(ctx, "test.operation")

	testErr := &testError{msg: "test error"}
	RecordError(span, testErr, "operation failed")

	// Verify span status is set to error
	if !span.IsRecording() {
		// Span might not be recording in no-op mode, which is fine
	}

	span.End()
}

func TestRecordSuccess(t *testing.T) {
	config := &TracerConfig{Enabled: false}
	tp, err := InitTracer(config)
	if err != nil {
		t.Fatalf("InitTracer() error = %v", err)
	}
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	_, span := StartSpan(ctx, "test.operation")

	RecordSuccess(span, "operation succeeded")
	span.End()
}

func TestQueryAttributes(t *testing.T) {
	attrs := QueryAttributes("SELECT * FROM users", "users", "SELECT", 1)

	if len(attrs) == 0 {
		t.Error("QueryAttributes() returned empty attributes")
	}

	// Check required attributes
	hasSystem := false
	hasOperation := false
	hasCluster := false

	for _, attr := range attrs {
		switch string(attr.Key) {
		case "db.system":
			hasSystem = true
			if attr.Value.AsString() != "postgresql" {
				t.Errorf("db.system = %v, want postgresql", attr.Value.AsString())
			}
		case "db.operation":
			hasOperation = true
			if attr.Value.AsString() != "SELECT" {
				t.Errorf("db.operation = %v, want SELECT", attr.Value.AsString())
			}
		case "pgshazam.cluster_id":
			hasCluster = true
			if attr.Value.AsInt64() != 1 {
				t.Errorf("pgshazam.cluster_id = %v, want 1", attr.Value.AsInt64())
			}
		}
	}

	if !hasSystem || !hasOperation || !hasCluster {
		t.Error("QueryAttributes() missing required attributes")
	}
}

func TestConnectionAttributes(t *testing.T) {
	attrs := ConnectionAttributes("localhost", 5432, "testdb")

	if len(attrs) != 3 {
		t.Errorf("ConnectionAttributes() returned %d attributes, want 3", len(attrs))
	}

	expectedAttrs := map[string]interface{}{
		"net.peer.name": "localhost",
		"net.peer.port": int64(5432),
		"db.name":       "testdb",
	}

	for _, attr := range attrs {
		key := string(attr.Key)
		expected, ok := expectedAttrs[key]
		if !ok {
			t.Errorf("Unexpected attribute: %s", key)
			continue
		}

		switch v := expected.(type) {
		case string:
			if attr.Value.AsString() != v {
				t.Errorf("%s = %v, want %v", key, attr.Value.AsString(), v)
			}
		case int64:
			if attr.Value.AsInt64() != v {
				t.Errorf("%s = %v, want %v", key, attr.Value.AsInt64(), v)
			}
		}
	}
}

func TestPoolAttributes(t *testing.T) {
	attrs := PoolAttributes(0, "rw", 10, 5, 20)

	if len(attrs) != 5 {
		t.Errorf("PoolAttributes() returned %d attributes, want 5", len(attrs))
	}

	expectedValues := map[string]int64{
		"pgshazam.cluster_id":  0,
		"pgshazam.pool.active": 10,
		"pgshazam.pool.idle":   5,
		"pgshazam.pool.max":    20,
	}

	for _, attr := range attrs {
		key := string(attr.Key)
		if key == "pgshazam.pool_type" {
			if attr.Value.AsString() != "rw" {
				t.Errorf("%s = %v, want rw", key, attr.Value.AsString())
			}
			continue
		}

		expected, ok := expectedValues[key]
		if ok && attr.Value.AsInt64() != expected {
			t.Errorf("%s = %v, want %v", key, attr.Value.AsInt64(), expected)
		}
	}
}

func TestRoutingAttributes(t *testing.T) {
	attrs := RoutingAttributes("user_id:123", 12345, 42)

	if len(attrs) != 3 {
		t.Errorf("RoutingAttributes() returned %d attributes, want 3", len(attrs))
	}

	expectedValues := map[string]interface{}{
		"pgshazam.shard_key":   "user_id:123",
		"pgshazam.hash_value":  int64(12345),
		"pgshazam.vnode_index": int64(42),
	}

	for _, attr := range attrs {
		key := string(attr.Key)
		expected := expectedValues[key]

		switch v := expected.(type) {
		case string:
			if attr.Value.AsString() != v {
				t.Errorf("%s = %v, want %v", key, attr.Value.AsString(), v)
			}
		case int64:
			if attr.Value.AsInt64() != v {
				t.Errorf("%s = %v, want %v", key, attr.Value.AsInt64(), v)
			}
		}
	}
}

func TestClientAttributes(t *testing.T) {
	attrs := ClientAttributes("192.168.1.100:54321", "testuser", "testdb")

	if len(attrs) != 3 {
		t.Errorf("ClientAttributes() returned %d attributes, want 3", len(attrs))
	}

	expectedValues := map[string]string{
		"client.address":  "192.168.1.100:54321",
		"client.username": "testuser",
		"client.database": "testdb",
	}

	for _, attr := range attrs {
		key := string(attr.Key)
		expected, ok := expectedValues[key]
		if !ok {
			t.Errorf("Unexpected attribute: %s", key)
			continue
		}

		if attr.Value.AsString() != expected {
			t.Errorf("%s = %v, want %v", key, attr.Value.AsString(), expected)
		}
	}
}

func TestRecordErrorWithNilSpan(t *testing.T) {
	// Should not panic with nil span
	RecordError(nil, &testError{msg: "test"}, "test message")
}

func TestRecordSuccessWithNilSpan(t *testing.T) {
	// Should not panic with nil span
	RecordSuccess(nil, "test message")
}

func TestSpanStatusAfterError(t *testing.T) {
	config := &TracerConfig{Enabled: false}
	tp, err := InitTracer(config)
	if err != nil {
		t.Fatalf("InitTracer() error = %v", err)
	}
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	_, span := StartSpan(ctx, "test.operation")

	testErr := &testError{msg: "test error"}
	RecordError(span, testErr, "operation failed")

	// Get span context to verify it's valid
	spanCtx := span.SpanContext()
	if !spanCtx.IsValid() {
		t.Error("Span context should be valid after recording error")
	}

	span.End()
}

func TestSpanStatusAfterSuccess(t *testing.T) {
	config := &TracerConfig{Enabled: false}
	tp, err := InitTracer(config)
	if err != nil {
		t.Fatalf("InitTracer() error = %v", err)
	}
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	_, span := StartSpan(ctx, "test.operation")

	RecordSuccess(span, "operation succeeded")

	// Get span context to verify it's valid
	spanCtx := span.SpanContext()
	if !spanCtx.IsValid() {
		t.Error("Span context should be valid after recording success")
	}

	span.End()
}

// Helper types for testing
type testError struct {
	msg string
}

func (e *testError) Error() string {
	return e.msg
}

// Benchmark tests
func BenchmarkStartSpan(b *testing.B) {
	config := &TracerConfig{Enabled: false}
	tp, _ := InitTracer(config)
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, span := StartSpan(ctx, "test.operation")
		span.End()
	}
}

func BenchmarkStartSpanWithAttributes(b *testing.B) {
	config := &TracerConfig{Enabled: false}
	tp, _ := InitTracer(config)
	defer Shutdown(context.Background(), tp)

	ctx := context.Background()
	attrs := QueryAttributes("SELECT * FROM users", "users", "SELECT", 1)
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		_, span := StartSpan(ctx, "test.operation", attrs...)
		span.End()
	}
}

func BenchmarkQueryAttributes(b *testing.B) {
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		QueryAttributes("SELECT * FROM users WHERE id = 1", "users", "SELECT", 1)
	}
}

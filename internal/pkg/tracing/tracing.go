package tracing

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/jaeger"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.4.0"
	"go.opentelemetry.io/otel/trace"
)

const serviceName = "pg-shazam"

// TracerConfig holds configuration for the tracer
type TracerConfig struct {
	Enabled         bool
	JaegerEndpoint  string
	SamplingRate    float64 // 0.0 to 1.0
	Environment     string
}

// DefaultTracerConfig returns a default tracer configuration
func DefaultTracerConfig() *TracerConfig {
	return &TracerConfig{
		Enabled:        false,
		JaegerEndpoint: "http://localhost:14268/api/traces",
		SamplingRate:   1.0, // 100% sampling by default
		Environment:    "development",
	}
}

// InitTracer initializes the OpenTelemetry tracer with Jaeger exporter
func InitTracer(config *TracerConfig) (*sdktrace.TracerProvider, error) {
	if !config.Enabled {
		// Return a no-op tracer provider if tracing is disabled
		tp := sdktrace.NewTracerProvider()
		otel.SetTracerProvider(tp)
		return tp, nil
	}

	exporter, err := jaeger.New(jaeger.WithCollectorEndpoint(
		jaeger.WithEndpoint(config.JaegerEndpoint),
	))
	if err != nil {
		return nil, fmt.Errorf("failed to create Jaeger exporter: %w", err)
	}

	// Configure sampling
	var sampler sdktrace.Sampler
	if config.SamplingRate >= 1.0 {
		sampler = sdktrace.AlwaysSample()
	} else if config.SamplingRate <= 0.0 {
		sampler = sdktrace.NeverSample()
	} else {
		sampler = sdktrace.TraceIDRatioBased(config.SamplingRate)
	}

	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(resource.NewWithAttributes(
			semconv.SchemaURL,
			semconv.ServiceNameKey.String(serviceName),
			attribute.String("environment", config.Environment),
		)),
		sdktrace.WithSampler(sampler),
	)

	otel.SetTracerProvider(tp)
	return tp, nil
}

// Shutdown gracefully shuts down the tracer provider
func Shutdown(ctx context.Context, tp *sdktrace.TracerProvider) error {
	if tp == nil {
		return nil
	}
	return tp.Shutdown(ctx)
}

// StartSpan starts a new span with common attributes
func StartSpan(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	ctx, span := otel.Tracer(serviceName).Start(ctx, name)
	span.SetAttributes(attrs...)
	return ctx, span
}

// RecordError records an error on the span and sets the status
func RecordError(span trace.Span, err error, message string) {
	if span != nil && err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, message)
	}
}

// RecordSuccess marks the span as successful
func RecordSuccess(span trace.Span, message string) {
	if span != nil {
		span.SetStatus(codes.Ok, message)
	}
}

// QueryAttributes returns common attributes for database queries
func QueryAttributes(query, table, operation string, clusterID int) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String("db.system", "postgresql"),
		attribute.String("db.operation", operation),
		attribute.Int("pgshazam.cluster_id", clusterID),
	}

	if table != "" {
		attrs = append(attrs, attribute.String("db.sql.table", table))
	}

	// Note: We don't include the full query statement by default to avoid
	// leaking sensitive data. Enable only in development if needed.
	// attrs = append(attrs, attribute.String("db.statement", sanitizeQuery(query)))

	return attrs
}

// ConnectionAttributes returns attributes for database connections
func ConnectionAttributes(host string, port int, database string) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("net.peer.name", host),
		attribute.Int("net.peer.port", port),
		attribute.String("db.name", database),
	}
}

// PoolAttributes returns attributes for connection pool operations
func PoolAttributes(clusterID int, poolType string, activeConns, idleConns, maxConns int32) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.Int("pgshazam.cluster_id", clusterID),
		attribute.String("pgshazam.pool_type", poolType),
		attribute.Int("pgshazam.pool.active", int(activeConns)),
		attribute.Int("pgshazam.pool.idle", int(idleConns)),
		attribute.Int("pgshazam.pool.max", int(maxConns)),
	}
}

// RoutingAttributes returns attributes for query routing
func RoutingAttributes(shardKey string, hashValue uint32, vnodeIndex int) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("pgshazam.shard_key", shardKey),
		attribute.Int64("pgshazam.hash_value", int64(hashValue)),
		attribute.Int("pgshazam.vnode_index", vnodeIndex),
	}
}

// ClientAttributes returns attributes for client connections
func ClientAttributes(remoteAddr, username, database string) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("client.address", remoteAddr),
		attribute.String("client.username", username),
		attribute.String("client.database", database),
	}
}

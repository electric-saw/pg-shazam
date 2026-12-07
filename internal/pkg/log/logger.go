package log

import (
	"context"
	"os"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	prefixed "github.com/x-cray/logrus-prefixed-formatter"
	"go.opentelemetry.io/otel/trace"
)

type LogWriter interface {
	Write(buf []byte) error
}

type StackTracer interface {
	StackTrace() errors.StackTrace
}

const (
	PanicLevel logrus.Level = iota
	FatalLevel
	ErrorLevel
	WarnLevel
	InfoLevel
	DebugLevel
	TraceLevel
)

func IsLevel(lvl logrus.Level) bool {
	return logrus.GetLevel() >= lvl
}

func Infof(format string, args ...interface{}) {
	logrus.Infof(format, args...)
}

func Warnf(format string, args ...interface{}) {
	logrus.Warnf(format, args...)
}
func Errorf(format string, args ...interface{}) {
	logrus.Errorf(format, args...)
}

func Panicf(format string, args ...interface{}) {
	logrus.Panicf(format, args...)
}

func Fatalf(format string, args ...interface{}) {
	logrus.Fatalf(format, args...)
}

func Tracef(format string, args ...interface{}) {
	logrus.Tracef(format, args...)
}

func Debugf(format string, args ...interface{}) {
	logrus.Debugf(format, args...)
}

// WithContext extracts trace information from context and returns a logger entry
func WithContext(ctx context.Context) *logrus.Entry {
	span := trace.SpanFromContext(ctx)
	if span != nil && span.SpanContext().IsValid() {
		spanCtx := span.SpanContext()
		return logrus.WithFields(logrus.Fields{
			"trace_id": spanCtx.TraceID().String(),
			"span_id":  spanCtx.SpanID().String(),
		})
	}
	return logrus.NewEntry(logrus.StandardLogger())
}

// WithQuery adds query-related fields to a log entry
func WithQuery(entry *logrus.Entry, operation, table string, clusterID int) *logrus.Entry {
	return entry.WithFields(logrus.Fields{
		"operation":  operation,
		"table":      table,
		"cluster_id": clusterID,
	})
}

// WithError adds error information to a log entry
func WithError(entry *logrus.Entry, err error) *logrus.Entry {
	if err != nil {
		return entry.WithField("error", err.Error())
	}
	return entry
}

// WithPool adds pool-related fields to a log entry
func WithPool(entry *logrus.Entry, clusterID int, poolType string, activeConns, maxConns int32) *logrus.Entry {
	return entry.WithFields(logrus.Fields{
		"cluster_id":   clusterID,
		"pool_type":    poolType,
		"active_conns": activeConns,
		"max_conns":    maxConns,
		"utilization":  float64(activeConns) / float64(maxConns) * 100,
	})
}

// WithClient adds client-related fields to a log entry
func WithClient(entry *logrus.Entry, remoteAddr, username, database string) *logrus.Entry {
	return entry.WithFields(logrus.Fields{
		"client_addr": remoteAddr,
		"username":    username,
		"database":    database,
	})
}

// ContextInfof logs an info message with trace context
func ContextInfof(ctx context.Context, format string, args ...interface{}) {
	WithContext(ctx).Infof(format, args...)
}

// ContextWarnf logs a warn message with trace context
func ContextWarnf(ctx context.Context, format string, args ...interface{}) {
	WithContext(ctx).Warnf(format, args...)
}

// ContextErrorf logs an error message with trace context
func ContextErrorf(ctx context.Context, format string, args ...interface{}) {
	WithContext(ctx).Errorf(format, args...)
}

// ContextDebugf logs a debug message with trace context
func ContextDebugf(ctx context.Context, format string, args ...interface{}) {
	WithContext(ctx).Debugf(format, args...)
}

// SetJSONFormat switches the logger to JSON format for structured logging
func SetJSONFormat() {
	logrus.SetFormatter(&logrus.JSONFormatter{
		TimestampFormat: "2006-01-02T15:04:05.000Z07:00",
		FieldMap: logrus.FieldMap{
			logrus.FieldKeyTime:  "timestamp",
			logrus.FieldKeyLevel: "level",
			logrus.FieldKeyMsg:   "message",
		},
	})
}

func init() {
	lvl, err := logrus.ParseLevel(os.Getenv("LOG_LEVEL"))
	if err != nil {
		logrus.SetLevel(InfoLevel)
	} else {
		logrus.SetLevel(lvl)
	}

	// Use JSON format if LOG_FORMAT=json, otherwise use prefixed text format
	if os.Getenv("LOG_FORMAT") == "json" {
		SetJSONFormat()
	} else {
		logrus.SetFormatter(&prefixed.TextFormatter{})
	}
}

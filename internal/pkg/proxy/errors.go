package proxy

import (
	"context"
	"errors"

	"github.com/electric-saw/pg-shazam/internal/pkg/definitions"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// queryError marks errors that only affect the current query. The proxy
// reports them to the frontend as a proto3 ErrorResponse and keeps the
// connection alive. Any other error returned from message handling is
// treated as fatal and closes the connection.
type queryError struct{ err error }

func (e queryError) Error() string { return e.err.Error() }
func (e queryError) Unwrap() error { return e.err }

// QueryError wraps an error that must not kill the client connection.
func QueryError(err error) error {
	if err == nil {
		return nil
	}
	return queryError{err: err}
}

// isFatal reports whether err means the connection can no longer be served.
func isFatal(err error) bool {
	if err == nil {
		return false
	}
	var qe queryError
	return !errors.As(err, &qe)
}

// sendQueryError reports a non-fatal error to the frontend as a proto3
// ErrorResponse. Backend errors (pgconn.PgError) are forwarded with their
// original code; timeouts use the standard PostgreSQL code 57014.
func sendQueryError(client *definitions.FrontendClient, err error) {
	severity, code, message := "ERROR", "XX000", err.Error()

	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr):
		severity, code, message = pgErr.Severity, pgErr.Code, pgErr.Message
	case errors.Is(err, context.DeadlineExceeded):
		code, message = "57014", "canceling statement due to statement timeout"
	}

	resp := &pgproto3.ErrorResponse{Severity: severity, Code: code, Message: message}
	client.Backend.Send(resp)
	if flushErr := client.Backend.Flush(); flushErr != nil {
		log.Warnf("Failed to flush ErrorResponse to %s: %v", client.Conn.RemoteAddr(), flushErr)
	}
}
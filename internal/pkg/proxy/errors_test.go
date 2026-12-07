package proxy

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/electric-saw/pg-shazam/internal/pkg/definitions"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQueryErrorClassification(t *testing.T) {
	assert.Nil(t, QueryError(nil))

	qErr := QueryError(errors.New("boom"))
	require.Error(t, qErr)
	assert.False(t, isFatal(qErr), "QueryError-wrapped errors must not be fatal")

	assert.True(t, isFatal(errors.New("boom")), "plain errors are fatal")
	assert.False(t, isFatal(nil))
}

// newTestClient returns a FrontendClient whose Backend writes into a pipe;
// the returned function decodes one proto3 message from the peer side.
// A goroutine drains the pipe because net.Pipe writes block until read.
func newTestClient(t *testing.T) (*definitions.FrontendClient, func() pgproto3.BackendMessage) {
	t.Helper()
	front, back := net.Pipe()
	client := &definitions.FrontendClient{
		Backend: pgproto3.NewBackend(front, front),
		Conn:    front,
	}
	receiver := pgproto3.NewFrontend(back, back)
	msgs := make(chan pgproto3.BackendMessage, 8)
	failures := make(chan error, 1)
	go func() {
		for {
			msg, err := receiver.Receive()
			if err != nil {
				select {
				case failures <- err:
				default:
				}
				return
			}
			msgs <- msg
		}
	}()
	return client, func() pgproto3.BackendMessage {
		t.Helper()
		select {
		case err := <-failures:
			require.NoError(t, err)
		case msg := <-msgs:
			return msg
		}
		return nil
	}
}

func TestSendQueryErrorMapsTimeout(t *testing.T) {
	client, receive := newTestClient(t)

	sendQueryError(client, context.DeadlineExceeded)

	errResp, ok := receive().(*pgproto3.ErrorResponse)
	require.True(t, ok)
	assert.Equal(t, "ERROR", errResp.Severity)
	assert.Equal(t, "57014", errResp.Code)
	assert.Equal(t, "canceling statement due to statement timeout", errResp.Message)
}

func TestSendQueryErrorForwardsPgError(t *testing.T) {
	client, receive := newTestClient(t)

	pgErr := &pgconn.PgError{Severity: "FATAL", Code: "28P01", Message: "password authentication failed"}
	sendQueryError(client, pgErr)

	errResp, ok := receive().(*pgproto3.ErrorResponse)
	require.True(t, ok)
	assert.Equal(t, "FATAL", errResp.Severity)
	assert.Equal(t, "28P01", errResp.Code)
	assert.Equal(t, "password authentication failed", errResp.Message)
}

func TestSendQueryErrorGeneric(t *testing.T) {
	client, receive := newTestClient(t)

	sendQueryError(client, errors.New("something broke"))

	errResp, ok := receive().(*pgproto3.ErrorResponse)
	require.True(t, ok)
	assert.Equal(t, "XX000", errResp.Code)
	assert.Equal(t, "something broke", errResp.Message)
}
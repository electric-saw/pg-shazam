package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/electric-saw/pg-shazam/internal/pkg/auth"
	"github.com/electric-saw/pg-shazam/internal/pkg/definitions"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/internal/pkg/state"
	"github.com/jackc/pgx/v5/pgproto3"
)

func (p *Proxy) startup(client *definitions.FrontendClient) (bool, error) {
	for {
		startupMessage, err := client.Backend.ReceiveStartupMessage()
		if err != nil {
			return false, fmt.Errorf("error receiving startup message: %s", err.Error())
		}

		switch msg := startupMessage.(type) {
		case *pgproto3.StartupMessage:
			return p.handlePass(client, msg)

		case *pgproto3.SSLRequest:
			err := p.handleSSLReq(client)
			if err != nil {
				return false, err
			}
		case *pgproto3.CancelRequest:
			return true, p.handleCancelRequest(client, msg)
		default:
			return false, fmt.Errorf("unknown startup message: %#v", startupMessage)
		}
	}
}

func (p *Proxy) handleSSLReq(client *definitions.FrontendClient) error {
	_, err := client.Conn.Write([]byte("N"))
	if err != nil {
		return fmt.Errorf("error sending deny SSL request: %w", err)
	} else {
		return nil
	}
}

func (p *Proxy) handleCancelRequest(client *definitions.FrontendClient, req *pgproto3.CancelRequest) error {
	if log.IsLevel(log.TraceLevel) {
		buf, err := json.Marshal(req)
		if err != nil {
			return err
		}
		log.Tracef("F -> %s", string(buf))
	}

	// Use cancellation manager to handle the cancel request
	err := p.cancellationMgr.HandleCancelRequest(req)
	if err != nil {
		log.Warnf("Failed to cancel query: %v", err)
		// Send error response but don't fail the connection
		buf := GetBuffer(SmallBufferSize)
		buf = buf[:0]

		buf, encErr := (&pgproto3.ErrorResponse{
			Severity: "WARNING",
			Code:     "57014",
			Message:  fmt.Sprintf("Failed to cancel query: %v", err),
		}).Encode(buf)
		if encErr != nil {
			PutBuffer(buf)
			return nil // Don't fail connection on encoding error
		}
		_, writeErr := client.Conn.Write(buf)
		PutBuffer(buf)

		if writeErr != nil {
			return writeErr
		}
		return nil
	}

	// Send success response
	buf := GetBuffer(SmallBufferSize)
	buf = buf[:0]

	buf, err = (&pgproto3.NoticeResponse{Message: "Query cancelled successfully"}).Encode(buf)
	if err != nil {
		PutBuffer(buf)
		return err
	}
	_, err = client.Conn.Write(buf)
	PutBuffer(buf)

	return err
}

func (p *Proxy) handlePass(client *definitions.FrontendClient, startupMsg *pgproto3.StartupMessage) (bool, error) {
	if user, ok := startupMsg.Parameters["user"]; !ok {
		buf := GetBuffer(SmallBufferSize)
		buf = buf[:0]

		buf, err := (&pgproto3.ErrorResponse{Message: "User not found!"}).Encode(buf)
		if err == nil {
			_, _ = client.Conn.Write(buf)
		}
		PutBuffer(buf)

		return false, fmt.Errorf("User not found")
	} else {
		buf := GetBuffer(SmallBufferSize)
		buf = buf[:0]

		buf, err := (&pgproto3.AuthenticationCleartextPassword{}).Encode(buf)
		if err != nil {
			PutBuffer(buf)
			return false, err
		}

		_, err = client.Conn.Write(buf)
		PutBuffer(buf)

		if err != nil {
			return false, fmt.Errorf("error sending pass request: %s", err)
		}

		msgFront, err := client.Backend.Receive()
		if err != nil {
			if strings.Contains(err.Error(), "EOF") {
				return true, nil
			}
			return false, fmt.Errorf("error receiving password message: %s", err)
		}

		switch passMsg := msgFront.(type) {
		case *pgproto3.PasswordMessage:

			// Get buffer from pool for authentication response
			buf := GetBuffer(SmallBufferSize)
			buf = buf[:0]

			pgconn, err := p.shazam.GetROConnection(context.Background())
			if err != nil {
				PutBuffer(buf)
				return false, err
			}

			defer pgconn.Release()

			if ok, errorMsg := auth.ValidateUser(pgconn, user, passMsg.Password); ok {
				buf, err = (&pgproto3.AuthenticationOk{}).Encode(buf)
				if err != nil {
					PutBuffer(buf)
					return false, err
				}
				pid, secretKey := state.NewBackendKey(client.Conn)

				err = p.stateStore.SetSession(&state.Session{
					PID:    pid,
					Secret: secretKey,
				}, p)
				if err != nil {
					return false, err
				}

				client.ProcessID = pid
				client.SecretKey = secretKey
				client.Username = user
				if db, ok := startupMsg.Parameters["database"]; ok {
					client.CurrDatabase = db
				}

				buf, err = (&pgproto3.BackendKeyData{
					ProcessID: pid,
					SecretKey: secretKey,
				}).Encode(buf)
				if err != nil {
					PutBuffer(buf)
					return false, err
				}

				buf, err = (&pgproto3.ReadyForQuery{TxStatus: 'I'}).Encode(buf)
				if err != nil {
					PutBuffer(buf)
					return false, err
				}
			} else {
				buf, err = (&pgproto3.ErrorResponse{Message: errorMsg}).Encode(buf)
				if err != nil {
					PutBuffer(buf)
					return false, err
				}
				buf, err = (&pgproto3.Close{}).Encode(buf)
				if err != nil {
					PutBuffer(buf)
					return false, err
				}

			}
			_, err = client.Conn.Write(buf)
			PutBuffer(buf)

			return false, err

		default:
			return false, fmt.Errorf("unknown pass message: %#v", passMsg)
		}
	}
}

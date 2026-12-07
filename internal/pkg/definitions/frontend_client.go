package definitions

import (
	"context"
	"encoding/json"
	"net"
	"os"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/jackc/pgx/v5/pgproto3"
)

type FrontendClient struct {
	ProcessID    uint32
	SecretKey    uint32
	Username     string
	SetCommands  []string
	CurrDatabase string //TODO: feed this
	Backend      *pgproto3.Backend
	Conn         net.Conn
	MsgChan      chan pgproto3.FrontendMessage
	NextChan     chan struct{}
	CancelQry    chan struct{}
}

func NewFrontendClient(conn net.Conn) *FrontendClient {
	client := &FrontendClient{
		Backend:  pgproto3.NewBackend(conn, conn),
		Conn:     conn,
		MsgChan:  make(chan pgproto3.FrontendMessage),
		NextChan: make(chan struct{}),
	}

	client.Backend.Trace(os.Stdout, pgproto3.TracerOptions{
		SuppressTimestamps: false,
		RegressMode:        false,
	})

	return client

}

func (f *FrontendClient) ReadClient(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.NextChan:
			msg, err := f.Backend.Receive()
			if err != nil {
				f.MsgChan <- &Error{err}
				return
			}
			f.logMessage(msg)
			f.MsgChan <- msg
		}
	}
}

func (f *FrontendClient) logMessage(msg pgproto3.Message) {
	if log.IsLevel(log.TraceLevel) {
		buf, err := json.Marshal(msg)
		if err != nil {
			return
		}
		log.Tracef("F-> %s", string(buf))
	}
}

func (f *FrontendClient) ReadNext() {
	f.NextChan <- struct{}{}
}

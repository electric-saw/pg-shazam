package state

import (
	"context"
	"fmt"

	"github.com/dgraph-io/badger/v2"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
)

type CancelSession interface {
	Cancel() error
}

// ShazamDB represents the interface needed to query PostgreSQL
// We import the actual types to avoid interface mismatch
type ShazamDB interface {
	GetROConnection(ctx context.Context) (ShazamConn, error)
}

// ShazamConn represents a database connection with query capabilities
type ShazamConn interface {
	Query(ctx context.Context, sql string, args ...interface{}) (interface{}, error)
	Release()
}

type stateStore struct {
	client        *badger.DB
	activeSession map[uint32]CancelSession
	shazam        ShazamDB // For DB access
}

func (s *stateStore) GetHashSet(database, table string) (*HashSet, error) {
	key := []byte(fmt.Sprintf("%s:%s", database, table))

	hs := &HashSet{}
	txn := s.client.NewTransaction(false)
	defer txn.Discard()

	item, err := txn.Get(key)
	if err == nil {
		// Found in cache
		err = item.Value(func(val []byte) error {
			return hs.Decode(val)
		})
		return hs, err
	}

	// Not in cache - try to load from PostgreSQL
	if s.shazam != nil {
		log.Debugf("HashSet not in cache, loading from database for table %s", table)
		hs, err = s.loadHashSetFromDB(database, table)
		if err != nil {
			log.Debugf("Failed to load from database: %v", err)
			return nil, err
		}

		// Cache it for next time
		_ = s.SetHashSet(hs)
		log.Infof("Loaded shard definition from database for table %s: %v", table, hs.Fields)
		return hs, nil
	}

	return nil, err
}

func (s *stateStore) loadHashSetFromDB(database, table string) (*HashSet, error) {
	// Query: SELECT column_name FROM _shazam_shard_definition WHERE table_name = $1
	conn, err := s.shazam.GetROConnection(context.Background())
	if err != nil {
		return nil, fmt.Errorf("failed to get DB connection: %w", err)
	}
	defer conn.Release()

	// Use type assertion to get pgx.Rows since the interface returns interface{}
	rowsInterface, err := conn.Query(context.Background(),
		"SELECT column_name FROM _shazam_shard_definition WHERE table_name = $1",
		table)
	if err != nil {
		return nil, fmt.Errorf("failed to query shard definition: %w", err)
	}

	// Type assert to pgx.Rows - this is safe because we know conn is a backend.Conn
	rows, ok := rowsInterface.(interface {
		Next() bool
		Scan(...interface{}) error
		Close()
	})
	if !ok {
		return nil, fmt.Errorf("unexpected rows type")
	}
	defer rows.Close()

	var columns []string
	for rows.Next() {
		var col string
		if err := rows.Scan(&col); err != nil {
			return nil, fmt.Errorf("failed to scan column: %w", err)
		}
		columns = append(columns, col)
	}

	if len(columns) == 0 {
		return nil, fmt.Errorf("no shard definition found for table %s", table)
	}

	return &HashSet{
		Database: database,
		Table:    table,
		Fields:   columns,
	}, nil
}

func (s *stateStore) SetHashSet(hash *HashSet) error {
	key := []byte(fmt.Sprintf("%s:%s", hash.Database, hash.Table))

	txn := s.client.NewTransaction(true)
	defer txn.Discard()

	err := txn.Set(key, hash.Encode())
	if err != nil {
		return err
	}

	if err := txn.Commit(); err != nil {
		return err
	}

	return nil
}

func (s *stateStore) GetSession(pid uint32) (*Session, error) {
	key := []byte(fmt.Sprintf("session:%d", pid))

	session := &Session{}
	txn := s.client.NewTransaction(false)
	defer txn.Discard()

	item, err := txn.Get(key)
	if err != nil {
		return nil, err
	}

	err = item.Value(func(val []byte) error {
		return session.Decode(val)
	})

	return session, err
}

func (s *stateStore) SetSession(session *Session, cancel CancelSession) error {
	session.NodeId = ID
	key := []byte(fmt.Sprintf("session:%d", session.PID))

	txn := s.client.NewTransaction(true)
	defer txn.Discard()

	err := txn.Set(key, session.Encode())
	if err != nil {
		return err
	}

	s.activeSession[session.PID] = cancel

	if err := txn.Commit(); err != nil {
		return err
	}

	return nil
}

func (s *stateStore) DeleteSession(pid int64) error {
	key := []byte(fmt.Sprintf("session:%d", pid))

	txn := s.client.NewTransaction(true)
	defer txn.Discard()

	if err := txn.Delete(key); err != nil {
		return err
	}

	if err := txn.Commit(); err != nil {
		return err
	}

	return nil
}

func (s *stateStore) CancelQuery(session *Session) error {
	if s, ok := s.activeSession[session.PID]; ok {
		return s.Cancel()
	}
	return fmt.Errorf("Session not found")
}

func (s *stateStore) GetNodeID() string {
	// TODO:
	return ID
}

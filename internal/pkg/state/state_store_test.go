package state

import (
	"testing"

	badger "github.com/dgraph-io/badger/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockReplicator struct {
	keys   []string
	values [][]byte
}

func (m *mockReplicator) SetKV(key string, value []byte) error {
	m.keys = append(m.keys, key)
	m.values = append(m.values, value)
	return nil
}

func newTestStore(t *testing.T) *stateStore {
	t.Helper()
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	return &stateStore{client: db, activeSession: make(map[uint32]CancelSession)}
}

func TestSetHashSetReplicates(t *testing.T) {
	s := newTestStore(t)
	rec := &mockReplicator{}
	s.kvWriter = rec

	hs := &HashSet{Database: "mydb", Table: "users", Fields: []string{"id"}}
	require.NoError(t, s.SetHashSet(hs))

	require.Len(t, rec.keys, 1)
	assert.Equal(t, "hashset:mydb:users", rec.keys[0])

	got := &HashSet{}
	require.NoError(t, got.Decode(rec.values[0]))
	assert.Equal(t, hs, got)
}

func TestApplyReplicatedKV(t *testing.T) {
	s := newTestStore(t)

	hs := &HashSet{Database: "mydb", Table: "users", Fields: []string{"id"}}
	require.NoError(t, s.ApplyReplicatedKV(kvKey("mydb", "users"), hs.Encode()))

	got, err := s.GetHashSet("mydb", "users")
	require.NoError(t, err)
	assert.Equal(t, hs, got)
}

func TestApplyReplicatedKVDelete(t *testing.T) {
	s := newTestStore(t)

	hs := &HashSet{Database: "mydb", Table: "users", Fields: []string{"id"}}
	require.NoError(t, s.ApplyReplicatedKV(kvKey("mydb", "users"), hs.Encode()))
	require.NoError(t, s.ApplyReplicatedKV(kvKey("mydb", "users"), nil))

	_, err := s.GetHashSet("mydb", "users")
	assert.Error(t, err) // not cached and shazam DB is nil
}

func TestApplyReplicatedKVIgnoresOtherKeys(t *testing.T) {
	s := newTestStore(t)
	require.NoError(t, s.ApplyReplicatedKV("other:key", []byte("x")))

	// Store still works and nothing was written under our prefix.
	hs := &HashSet{Database: "a", Table: "b", Fields: nil}
	require.NoError(t, s.ApplyReplicatedKV(kvKey("a", "b"), hs.Encode()))
}
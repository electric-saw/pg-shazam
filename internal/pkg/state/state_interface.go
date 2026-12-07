package state

// KVReplicator sends a KV write to the distributed store (implemented by
// raft.ProxyCoordinator). Used to replicate shard definitions across proxies.
type KVReplicator interface {
	SetKV(key string, value []byte) error
}

type StateServer interface {
	GetClient(shazam ShazamDB) StateStore
	// EnableKVReplication makes every client created afterwards replicate
	// HashSet writes through w.
	EnableKVReplication(w KVReplicator)
	Close()
}

type StateStore interface {
	GetHashSet(database, table string) (*HashSet, error)
	SetHashSet(hash *HashSet) error
	// ApplyReplicatedKV mirrors a KV entry replicated from another proxy
	// into the local store. A nil value means delete.
	ApplyReplicatedKV(key string, value []byte) error
	GetSession(pid uint32) (*Session, error)
	SetSession(session *Session, CancelQry CancelSession) error
	DeleteSession(pid int64) error
	CancelQuery(session *Session) error
	GetNodeID() string
}

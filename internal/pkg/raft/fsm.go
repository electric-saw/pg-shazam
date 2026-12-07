package raft

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/hashicorp/raft"
)

// ProxyFSM implements the Raft FSM interface for proxy coordination
type ProxyFSM struct {
	mu           sync.RWMutex
	coordinator  *ProxyCoordinator
	proxies      map[string]*ProxyPeer
	ddlLocks     map[string]*DDLLock
	clusterState map[string]interface{}
	lastApplied  uint64
}

// DDLLock represents a distributed lock for DDL operations
type DDLLock struct {
	Operation string        `json:"operation"`
	LockedBy  string        `json:"locked_by"`
	Timestamp time.Time     `json:"timestamp"`
	Timeout   time.Duration `json:"timeout"`
}

// Command represents a command that can be applied to the FSM
type Command struct {
	Type string      `json:"type"`
	Data interface{} `json:"data"`
}

// NewProxyFSM creates a new ProxyFSM instance
func NewProxyFSM(coordinator *ProxyCoordinator) *ProxyFSM {
	return &ProxyFSM{
		coordinator:  coordinator,
		proxies:      make(map[string]*ProxyPeer),
		ddlLocks:     make(map[string]*DDLLock),
		clusterState: make(map[string]interface{}),
	}
}

// Apply applies a Raft log entry to the FSM
func (f *ProxyFSM) Apply(logEntry *raft.Log) interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()

	// Parse the command
	var cmd Command
	if err := json.Unmarshal(logEntry.Data, &cmd); err != nil {
		log.Errorf("Failed to unmarshal command: %v", err)
		return fmt.Errorf("failed to unmarshal command: %w", err)
	}

	f.lastApplied = logEntry.Index

	// Apply the command based on its type
	switch cmd.Type {
	case CommandRegisterProxy:
		return f.applyRegisterProxy(cmd.Data)
	case CommandUnregisterProxy:
		return f.applyUnregisterProxy(cmd.Data)
	case CommandUpdateLoad:
		return f.applyUpdateLoad(cmd.Data)
	case CommandUpdateStatus:
		return f.applyUpdateStatus(cmd.Data)
	case CommandLockDDL:
		return f.applyLockDDL(cmd.Data)
	case CommandUnlockDDL:
		return f.applyUnlockDDL(cmd.Data)
	default:
		log.Warnf("Unknown command type: %s", cmd.Type)
		return fmt.Errorf("unknown command type: %s", cmd.Type)
	}
}

// applyRegisterProxy registers a new proxy in the cluster
func (f *ProxyFSM) applyRegisterProxy(data interface{}) interface{} {
	proxyData, err := f.parseProxyPeer(data)
	if err != nil {
		return err
	}

	// Check if proxy already exists
	if existingProxy, exists := f.proxies[proxyData.ID]; exists {
		log.Warnf("Proxy %s already registered, updating", proxyData.ID)
		existingProxy.Address = proxyData.Address
		existingProxy.Status = "active"
		existingProxy.LastSeen = time.Now()
	} else {
		log.Infof("Registering new proxy: %s at %s", proxyData.ID, proxyData.Address)
		proxyData.LastSeen = time.Now()
		f.proxies[proxyData.ID] = proxyData
	}

	// Update coordinator's peer list
	f.updateCoordinatorPeers()

	// Send event
	if f.coordinator != nil {
		select {
		case f.coordinator.eventCh <- ProxyEvent{
			Type:      EventProxyJoined,
			Source:    proxyData.ID,
			Data:      proxyData,
			Timestamp: time.Now(),
		}:
		default:
			// Event channel is full, skip
		}
	}

	return nil
}

// applyUnregisterProxy removes a proxy from the cluster
func (f *ProxyFSM) applyUnregisterProxy(data interface{}) interface{} {
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return fmt.Errorf("invalid data format for unregister proxy")
	}

	proxyID, ok := dataMap["id"].(string)
	if !ok {
		return fmt.Errorf("invalid proxy ID format")
	}

	if _, exists := f.proxies[proxyID]; exists {
		log.Infof("Unregistering proxy: %s", proxyID)
		delete(f.proxies, proxyID)

		// Update coordinator's peer list
		f.updateCoordinatorPeers()

		// Send event
		if f.coordinator != nil {
			select {
			case f.coordinator.eventCh <- ProxyEvent{
				Type:      EventProxyLeft,
				Source:    proxyID,
				Timestamp: time.Now(),
			}:
			default:
				// Event channel is full, skip
			}
		}
	} else {
		log.Warnf("Attempted to unregister non-existent proxy: %s", proxyID)
	}

	return nil
}

// applyUpdateLoad updates the load information for a proxy
func (f *ProxyFSM) applyUpdateLoad(data interface{}) interface{} {
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return fmt.Errorf("invalid data format for update load")
	}

	proxyID, ok := dataMap["id"].(string)
	if !ok {
		return fmt.Errorf("invalid proxy ID format")
	}

	load, ok := dataMap["load"].(float64)
	if !ok {
		// Try int conversion
		if loadInt, ok := dataMap["load"].(int); ok {
			load = float64(loadInt)
		} else {
			return fmt.Errorf("invalid load format")
		}
	}

	if proxy, exists := f.proxies[proxyID]; exists {
		proxy.Load = int(load)
		proxy.LastSeen = time.Now()
		log.Debugf("Updated load for proxy %s: %d", proxyID, proxy.Load)

		// Update coordinator's peer list
		f.updateCoordinatorPeers()
	} else {
		log.Warnf("Attempted to update load for non-existent proxy: %s", proxyID)
	}

	return nil
}

// applyUpdateStatus updates the status of a proxy
func (f *ProxyFSM) applyUpdateStatus(data interface{}) interface{} {
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return fmt.Errorf("invalid data format for update status")
	}

	proxyID, ok := dataMap["id"].(string)
	if !ok {
		return fmt.Errorf("invalid proxy ID format")
	}

	status, ok := dataMap["status"].(string)
	if !ok {
		return fmt.Errorf("invalid status format")
	}

	if proxy, exists := f.proxies[proxyID]; exists {
		oldStatus := proxy.Status
		proxy.Status = status
		proxy.LastSeen = time.Now()
		log.Infof("Updated status for proxy %s: %s -> %s", proxyID, oldStatus, status)

		// Update coordinator's peer list
		f.updateCoordinatorPeers()
	} else {
		log.Warnf("Attempted to update status for non-existent proxy: %s", proxyID)
	}

	return nil
}

// applyLockDDL acquires a distributed lock for DDL operations
func (f *ProxyFSM) applyLockDDL(data interface{}) interface{} {
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return fmt.Errorf("invalid data format for lock DDL")
	}

	operation, ok := dataMap["operation"].(string)
	if !ok {
		return fmt.Errorf("invalid operation format")
	}

	lockedBy, ok := dataMap["locked_by"].(string)
	if !ok {
		return fmt.Errorf("invalid locked_by format")
	}

	timeout, ok := dataMap["timeout"].(time.Duration)
	if !ok {
		// Try parsing as string duration
		if timeoutStr, ok := dataMap["timeout"].(string); ok {
			var err error
			timeout, err = time.ParseDuration(timeoutStr)
			if err != nil {
				return fmt.Errorf("invalid timeout format: %w", err)
			}
		} else {
			timeout = 30 * time.Second // Default timeout
		}
	}

	// Check if operation is already locked
	if existingLock, exists := f.ddlLocks[operation]; exists {
		// Check if lock has expired
		if time.Since(existingLock.Timestamp) < existingLock.Timeout {
			return fmt.Errorf("operation %s is already locked by %s", operation, existingLock.LockedBy)
		}
		// Lock has expired, we can acquire it
		log.Warnf("Expired lock for operation %s (locked by %s), acquiring new lock", operation, existingLock.LockedBy)
	}

	// Acquire the lock
	lock := &DDLLock{
		Operation: operation,
		LockedBy:  lockedBy,
		Timestamp: time.Now(),
		Timeout:   timeout,
	}

	f.ddlLocks[operation] = lock
	log.Infof("DDL lock acquired for operation %s by %s (timeout: %v)", operation, lockedBy, timeout)

	// Send event
	if f.coordinator != nil {
		select {
		case f.coordinator.eventCh <- ProxyEvent{
			Type:      EventDDLLocked,
			Source:    lockedBy,
			Data:      lock,
			Timestamp: time.Now(),
		}:
		default:
			// Event channel is full, skip
		}
	}

	return nil
}

// applyUnlockDDL releases a distributed lock for DDL operations
func (f *ProxyFSM) applyUnlockDDL(data interface{}) interface{} {
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return fmt.Errorf("invalid data format for unlock DDL")
	}

	operation, ok := dataMap["operation"].(string)
	if !ok {
		return fmt.Errorf("invalid operation format")
	}

	lockedBy, ok := dataMap["locked_by"].(string)
	if !ok {
		return fmt.Errorf("invalid locked_by format")
	}

	// Check if lock exists and is owned by the requester
	if existingLock, exists := f.ddlLocks[operation]; exists {
		if existingLock.LockedBy != lockedBy {
			return fmt.Errorf("operation %s is locked by %s, cannot unlock by %s", operation, existingLock.LockedBy, lockedBy)
		}

		delete(f.ddlLocks, operation)
		log.Infof("DDL lock released for operation %s by %s", operation, lockedBy)

		// Send event
		if f.coordinator != nil {
			select {
			case f.coordinator.eventCh <- ProxyEvent{
				Type:      EventDDLUnlocked,
				Source:    lockedBy,
				Data:      existingLock,
				Timestamp: time.Now(),
			}:
			default:
				// Event channel is full, skip
			}
		}
	} else {
		log.Warnf("Attempted to unlock non-existent DDL lock for operation %s", operation)
	}

	return nil
}

// Snapshot returns a snapshot of the current FSM state
func (f *ProxyFSM) Snapshot() (raft.FSMSnapshot, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	// Create a snapshot of the current state
	snapshot := &ProxyFSMSnapshot{
		proxies:      make(map[string]*ProxyPeer),
		ddlLocks:     make(map[string]*DDLLock),
		clusterState: make(map[string]interface{}),
		lastApplied:  f.lastApplied,
	}

	// Deep copy proxies
	for k, v := range f.proxies {
		snapshot.proxies[k] = &ProxyPeer{
			ID:       v.ID,
			Address:  v.Address,
			Status:   v.Status,
			Load:     v.Load,
			LastSeen: v.LastSeen,
		}
	}

	// Deep copy DDL locks
	for k, v := range f.ddlLocks {
		snapshot.ddlLocks[k] = &DDLLock{
			Operation: v.Operation,
			LockedBy:  v.LockedBy,
			Timestamp: v.Timestamp,
			Timeout:   v.Timeout,
		}
	}

	// Copy cluster state
	for k, v := range f.clusterState {
		snapshot.clusterState[k] = v
	}

	return snapshot, nil
}

// Restore restores the FSM state from a snapshot
func (f *ProxyFSM) Restore(rc io.ReadCloser) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	defer rc.Close()

	var snapshot ProxyFSMSnapshot
	decoder := json.NewDecoder(rc)
	if err := decoder.Decode(&snapshot); err != nil {
		return fmt.Errorf("failed to decode snapshot: %w", err)
	}

	// Restore state
	f.proxies = snapshot.proxies
	f.ddlLocks = snapshot.ddlLocks
	f.clusterState = snapshot.clusterState
	f.lastApplied = snapshot.lastApplied

	log.Infof("Restored FSM state from snapshot: %d proxies, %d DDL locks", len(f.proxies), len(f.ddlLocks))

	// Update coordinator's peer list
	f.updateCoordinatorPeers()

	return nil
}

// updateCoordinatorPeers updates the coordinator's peer list from FSM state
func (f *ProxyFSM) updateCoordinatorPeers() {
	if f.coordinator == nil {
		return
	}

	f.coordinator.mu.Lock()
	defer f.coordinator.mu.Unlock()

	// Clear and rebuild peer list
	f.coordinator.peers = make(map[string]*ProxyPeer)
	for k, v := range f.proxies {
		f.coordinator.peers[k] = &ProxyPeer{
			ID:       v.ID,
			Address:  v.Address,
			Status:   v.Status,
			Load:     v.Load,
			LastSeen: v.LastSeen,
		}
	}
}

// parseProxyPeer parses proxy peer data from interface{}
func (f *ProxyFSM) parseProxyPeer(data interface{}) (*ProxyPeer, error) {
	// Try direct type assertion first
	if peer, ok := data.(*ProxyPeer); ok {
		return peer, nil
	}

	// Try map conversion
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("invalid data format for proxy peer")
	}

	peer := &ProxyPeer{}

	if id, ok := dataMap["id"].(string); ok {
		peer.ID = id
	} else {
		return nil, fmt.Errorf("invalid or missing proxy ID")
	}

	if address, ok := dataMap["address"].(string); ok {
		peer.Address = address
	} else {
		return nil, fmt.Errorf("invalid or missing proxy address")
	}

	if status, ok := dataMap["status"].(string); ok {
		peer.Status = status
	} else {
		peer.Status = "active" // Default status
	}

	if load, ok := dataMap["load"].(float64); ok {
		peer.Load = int(load)
	} else if load, ok := dataMap["load"].(int); ok {
		peer.Load = load
	} else {
		peer.Load = 0 // Default load
	}

	return peer, nil
}

// GetProxies returns all registered proxies (thread-safe)
func (f *ProxyFSM) GetProxies() map[string]*ProxyPeer {
	f.mu.RLock()
	defer f.mu.RUnlock()

	result := make(map[string]*ProxyPeer)
	for k, v := range f.proxies {
		result[k] = &ProxyPeer{
			ID:       v.ID,
			Address:  v.Address,
			Status:   v.Status,
			Load:     v.Load,
			LastSeen: v.LastSeen,
		}
	}
	return result
}

// GetDDLLocks returns all active DDL locks (thread-safe)
func (f *ProxyFSM) GetDDLLocks() map[string]*DDLLock {
	f.mu.RLock()
	defer f.mu.RUnlock()

	result := make(map[string]*DDLLock)
	for k, v := range f.ddlLocks {
		result[k] = &DDLLock{
			Operation: v.Operation,
			LockedBy:  v.LockedBy,
			Timestamp: v.Timestamp,
			Timeout:   v.Timeout,
		}
	}
	return result
}

// ProxyFSMSnapshot represents a snapshot of the FSM state
type ProxyFSMSnapshot struct {
	proxies      map[string]*ProxyPeer  `json:"proxies"`
	ddlLocks     map[string]*DDLLock    `json:"ddl_locks"`
	clusterState map[string]interface{} `json:"cluster_state"`
	lastApplied  uint64                 `json:"last_applied"`
}

// Persist writes the snapshot to the given sink
func (s *ProxyFSMSnapshot) Persist(sink raft.SnapshotSink) error {
	encoder := json.NewEncoder(sink)
	if err := encoder.Encode(s); err != nil {
		sink.Cancel()
		return fmt.Errorf("failed to encode snapshot: %w", err)
	}

	return sink.Close()
}

// Release is called when we are finished with the snapshot
func (s *ProxyFSMSnapshot) Release() {
	// Nothing to release in our implementation
}

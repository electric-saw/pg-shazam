package raft

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/electric-saw/pg-shazam/internal/pkg/config"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/hashicorp/raft"
	raftboltdb "github.com/hashicorp/raft-boltdb/v2"
)

// ProxyCoordinator manages multiple proxy instances using Raft consensus
type ProxyCoordinator struct {
	raft        *raft.Raft
	fsm         *ProxyFSM
	config      *config.Shazam
	nodeID      string
	raftAddress string
	dataDir     string
	mu          sync.RWMutex
	isLeader    bool
	leaderAddr  string
	peers       map[string]*ProxyPeer
	shutdownCh  chan struct{}
	eventCh     chan ProxyEvent
}

// ProxyPeer represents a proxy peer in the cluster
type ProxyPeer struct {
	ID         string    `json:"id"`
	Address    string    `json:"address"`
	APIAddress string    `json:"api_address,omitempty"` // HTTP API address used for proxy-to-proxy forwarding
	Status     string    `json:"status"`                // active, inactive, failed
	Load       int       `json:"load"`                  // current connection count
	LastSeen   time.Time `json:"last_seen"`
}

// ProxyEvent represents events in the proxy cluster
type ProxyEvent struct {
	Type      string      `json:"type"`
	Source    string      `json:"source"`
	Target    string      `json:"target,omitempty"`
	Data      interface{} `json:"data,omitempty"`
	Timestamp time.Time   `json:"timestamp"`
}

// Command types for Raft FSM
const (
	CommandRegisterProxy   = "register_proxy"
	CommandUnregisterProxy = "unregister_proxy"
	CommandUpdateLoad      = "update_load"
	CommandUpdateStatus    = "update_status"
	CommandLockDDL         = "lock_ddl"
	CommandUnlockDDL       = "unlock_ddl"
	CommandSetKV           = "set_kv"
	CommandDeleteKV        = "delete_kv"
)

// Event types
const (
	EventProxyJoined   = "proxy_joined"
	EventProxyLeft     = "proxy_left"
	EventProxyFailed   = "proxy_failed"
	EventLeaderChanged = "leader_changed"
	EventDDLLocked     = "ddl_locked"
	EventDDLUnlocked   = "ddl_unlocked"
)

// NewProxyCoordinator creates a new proxy coordinator
func NewProxyCoordinator(cfg *config.Shazam, nodeID, raftAddress, dataDir string) (*ProxyCoordinator, error) {
	pc := &ProxyCoordinator{
		config:      cfg,
		nodeID:      nodeID,
		raftAddress: raftAddress,
		dataDir:     dataDir,
		peers:       make(map[string]*ProxyPeer),
		shutdownCh:  make(chan struct{}),
		eventCh:     make(chan ProxyEvent, 100),
	}

	// Create FSM
	pc.fsm = NewProxyFSM(pc)

	// Setup Raft
	if err := pc.setupRaft(); err != nil {
		return nil, fmt.Errorf("failed to setup raft: %w", err)
	}

	// Start background tasks
	go pc.monitorLeadership()
	go pc.heartbeat()

	return pc, nil
}

// setupRaft initializes the Raft node
func (pc *ProxyCoordinator) setupRaft() error {
	// Raft configuration
	raftConfig := raft.DefaultConfig()
	raftConfig.LocalID = raft.ServerID(pc.nodeID)
	raftConfig.HeartbeatTimeout = 1000 * time.Millisecond
	raftConfig.ElectionTimeout = 1000 * time.Millisecond
	raftConfig.CommitTimeout = 500 * time.Millisecond
	raftConfig.LeaderLeaseTimeout = 500 * time.Millisecond

	// Create data directory
	if err := os.MkdirAll(pc.dataDir, 0755); err != nil {
		return err
	}

	// Setup Raft transport
	addr, err := net.ResolveTCPAddr("tcp", pc.raftAddress)
	if err != nil {
		return err
	}

	transport, err := raft.NewTCPTransport(pc.raftAddress, addr, 3, 10*time.Second, os.Stderr)
	if err != nil {
		return err
	}

	// Create the log store and stable store
	logStore, err := raftboltdb.NewBoltStore(filepath.Join(pc.dataDir, "raft-log.bolt"))
	if err != nil {
		return err
	}

	stableStore, err := raftboltdb.NewBoltStore(filepath.Join(pc.dataDir, "raft-stable.bolt"))
	if err != nil {
		return err
	}

	// Create the snapshot store
	snapshots, err := raft.NewFileSnapshotStore(pc.dataDir, 2, os.Stderr)
	if err != nil {
		return err
	}

	// Instantiate the Raft systems
	ra, err := raft.NewRaft(raftConfig, pc.fsm, logStore, stableStore, snapshots, transport)
	if err != nil {
		return err
	}

	pc.raft = ra

	// Bootstrap cluster if needed
	if pc.shouldBootstrap() {
		configuration := raft.Configuration{
			Servers: []raft.Server{
				{
					ID:      raft.ServerID(pc.nodeID),
					Address: transport.LocalAddr(),
				},
			},
		}
		pc.raft.BootstrapCluster(configuration)
	}

	return nil
}

// shouldBootstrap determines if this node should bootstrap the cluster
func (pc *ProxyCoordinator) shouldBootstrap() bool {
	// Check if this is a single-node cluster or if no other nodes are configured
	return len(pc.config.Clusters) == 1 // Simplified logic
}

// RegisterProxy registers a new proxy in the cluster
func (pc *ProxyCoordinator) RegisterProxy(proxyID, address, apiAddress string) error {
	if pc.raft.State() != raft.Leader {
		return fmt.Errorf("not the leader")
	}

	command := map[string]interface{}{
		"type": CommandRegisterProxy,
		"data": ProxyPeer{
			ID:         proxyID,
			Address:    address,
			APIAddress: apiAddress,
			Status:     "active",
			Load:       0,
			LastSeen:   time.Now(),
		},
	}

	data, err := json.Marshal(command)
	if err != nil {
		return err
	}

	future := pc.raft.Apply(data, 5*time.Second)
	return future.Error()
}

// UnregisterProxy removes a proxy from the cluster
func (pc *ProxyCoordinator) UnregisterProxy(proxyID string) error {
	if pc.raft.State() != raft.Leader {
		return fmt.Errorf("not the leader")
	}

	command := map[string]interface{}{
		"type": CommandUnregisterProxy,
		"data": map[string]string{"id": proxyID},
	}

	data, err := json.Marshal(command)
	if err != nil {
		return err
	}

	future := pc.raft.Apply(data, 5*time.Second)
	return future.Error()
}

// UpdateLoad updates the load information for a proxy
func (pc *ProxyCoordinator) UpdateLoad(proxyID string, load int) error {
	if pc.raft.State() != raft.Leader {
		// Forward to leader if not leader
		return pc.forwardToLeader(CommandUpdateLoad, map[string]interface{}{
			"id":   proxyID,
			"load": load,
		})
	}

	command := map[string]interface{}{
		"type": CommandUpdateLoad,
		"data": map[string]interface{}{
			"id":   proxyID,
			"load": load,
		},
	}

	data, err := json.Marshal(command)
	if err != nil {
		return err
	}

	future := pc.raft.Apply(data, 5*time.Second)
	return future.Error()
}

// LockDDL acquires a distributed lock for DDL operations
func (pc *ProxyCoordinator) LockDDL(operation string, timeout time.Duration) error {
	if pc.raft.State() != raft.Leader {
		return fmt.Errorf("not the leader")
	}

	command := map[string]interface{}{
		"type": CommandLockDDL,
		"data": map[string]interface{}{
			"operation": operation,
			"locked_by": pc.nodeID,
			"timeout":   timeout,
		},
	}

	data, err := json.Marshal(command)
	if err != nil {
		return err
	}

	future := pc.raft.Apply(data, 5*time.Second)
	return future.Error()
}

// UnlockDDL releases a distributed lock for DDL operations
func (pc *ProxyCoordinator) UnlockDDL(operation string) error {
	if pc.raft.State() != raft.Leader {
		return fmt.Errorf("not the leader")
	}

	command := map[string]interface{}{
		"type": CommandUnlockDDL,
		"data": map[string]interface{}{
			"operation": operation,
			"locked_by": pc.nodeID,
		},
	}

	data, err := json.Marshal(command)
	if err != nil {
		return err
	}

	future := pc.raft.Apply(data, 5*time.Second)
	return future.Error()
}

// SetKV replicates a KV entry to all proxies in the cluster. Only the
// leader can apply; on a follower the command is forwarded to the leader's
// HTTP API and applied through the Raft log.
func (pc *ProxyCoordinator) SetKV(key string, value []byte) error {
	if pc.raft.State() != raft.Leader {
		return pc.forwardToLeader(CommandSetKV, map[string]interface{}{
			"key":   key,
			"value": value,
		})
	}

	command := map[string]interface{}{
		"type": CommandSetKV,
		"data": map[string]interface{}{
			"key":   key,
			"value": value,
		},
	}

	data, err := json.Marshal(command)
	if err != nil {
		return err
	}

	future := pc.raft.Apply(data, 5*time.Second)
	return future.Error()
}

// DeleteKV removes a replicated KV entry from all proxies. On a follower
// the command is forwarded to the leader's HTTP API.
func (pc *ProxyCoordinator) DeleteKV(key string) error {
	if pc.raft.State() != raft.Leader {
		return pc.forwardToLeader(CommandDeleteKV, map[string]string{"key": key})
	}

	command := map[string]interface{}{
		"type": CommandDeleteKV,
		"data": map[string]string{"key": key},
	}

	data, err := json.Marshal(command)
	if err != nil {
		return err
	}

	future := pc.raft.Apply(data, 5*time.Second)
	return future.Error()
}

// GetKV returns the locally replicated value for key.
func (pc *ProxyCoordinator) GetKV(key string) ([]byte, bool) {
	return pc.fsm.GetKV(key)
}

// SetKVHook registers a callback invoked with every KV entry applied from
// the Raft log (nil value means delete), so followers can mirror the
// replicated state into their local store.
func (pc *ProxyCoordinator) SetKVHook(hook func(key string, value []byte)) {
	pc.fsm.SetKVHook(hook)
}

// GetBestProxy returns the proxy with the lowest load
func (pc *ProxyCoordinator) GetBestProxy() *ProxyPeer {
	pc.mu.RLock()
	defer pc.mu.RUnlock()

	var bestProxy *ProxyPeer
	minLoad := int(^uint(0) >> 1) // Max int

	for _, peer := range pc.peers {
		if peer.Status == "active" && peer.Load < minLoad {
			minLoad = peer.Load
			bestProxy = peer
		}
	}

	return bestProxy
}

// GetAllProxies returns all registered proxies
func (pc *ProxyCoordinator) GetAllProxies() map[string]*ProxyPeer {
	pc.mu.RLock()
	defer pc.mu.RUnlock()

	result := make(map[string]*ProxyPeer)
	for k, v := range pc.peers {
		result[k] = v
	}
	return result
}

// GetPeers returns all peer proxies
func (pc *ProxyCoordinator) GetPeers() map[string]*ProxyPeer {
	return pc.GetAllProxies()
}

// IsLeader returns true if this node is the Raft leader
func (pc *ProxyCoordinator) IsLeader() bool {
	pc.mu.RLock()
	defer pc.mu.RUnlock()
	return pc.isLeader
}

// GetLeaderAddress returns the current leader's address
func (pc *ProxyCoordinator) GetLeaderAddress() string {
	pc.mu.RLock()
	defer pc.mu.RUnlock()
	return pc.leaderAddr
}

// Join adds a node to the Raft cluster
func (pc *ProxyCoordinator) Join(nodeID, address string) error {
	if pc.raft.State() != raft.Leader {
		return fmt.Errorf("not the leader")
	}

	future := pc.raft.AddVoter(raft.ServerID(nodeID), raft.ServerAddress(address), 0, 0)
	return future.Error()
}

// Leave removes this node from the Raft cluster
func (pc *ProxyCoordinator) Leave() error {
	if pc.raft.State() == raft.Leader {
		future := pc.raft.RemoveServer(raft.ServerID(pc.nodeID), 0, 0)
		if err := future.Error(); err != nil {
			return err
		}
	}

	future := pc.raft.Shutdown()
	return future.Error()
}

// Events returns a channel for receiving cluster events
func (pc *ProxyCoordinator) Events() <-chan ProxyEvent {
	return pc.eventCh
}

// Shutdown gracefully shuts down the coordinator
func (pc *ProxyCoordinator) Shutdown() error {
	close(pc.shutdownCh)
	return pc.raft.Shutdown().Error()
}

// monitorLeadership monitors leadership changes
func (pc *ProxyCoordinator) monitorLeadership() {
	leaderCh := pc.raft.LeaderCh()
	for {
		select {
		case isLeader := <-leaderCh:
			pc.mu.Lock()
			wasLeader := pc.isLeader
			pc.isLeader = isLeader

			if isLeader && !wasLeader {
				log.Infof("Node %s became leader", pc.nodeID)
				pc.eventCh <- ProxyEvent{
					Type:      EventLeaderChanged,
					Source:    pc.nodeID,
					Timestamp: time.Now(),
				}
			} else if !isLeader && wasLeader {
				log.Infof("Node %s lost leadership", pc.nodeID)
			}

			// Update leader address
			leader := pc.raft.Leader()
			pc.leaderAddr = string(leader)
			pc.mu.Unlock()

		case <-pc.shutdownCh:
			return
		}
	}
}

// heartbeat sends periodic heartbeats and monitors peer health
func (pc *ProxyCoordinator) heartbeat() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			if pc.IsLeader() {
				pc.checkPeerHealth()
			}
			// Update our own load information
			pc.reportLoad()

		case <-pc.shutdownCh:
			return
		}
	}
}

// checkPeerHealth monitors the health of peer proxies
func (pc *ProxyCoordinator) checkPeerHealth() {
	pc.mu.Lock()
	defer pc.mu.Unlock()

	now := time.Now()
	for id, peer := range pc.peers {
		if now.Sub(peer.LastSeen) > 60*time.Second {
			// Mark as failed
			if peer.Status == "active" {
				log.Warnf("Proxy %s marked as failed due to timeout", id)
				peer.Status = "failed"
				pc.eventCh <- ProxyEvent{
					Type:      EventProxyFailed,
					Source:    pc.nodeID,
					Target:    id,
					Timestamp: now,
				}
			}
		}
	}
}

// reportLoad reports this proxy's current load to the leader
func (pc *ProxyCoordinator) reportLoad() {
	// This would be implemented to report actual connection count
	// For now, we'll use a placeholder
	if !pc.IsLeader() {
		// Report to leader via API call
		// Implementation would depend on the specific API
	}
}

// forwardToLeader forwards a Raft command to the current leader over its
// HTTP API, which applies it through the Raft log (/internal/apply).
func (pc *ProxyCoordinator) forwardToLeader(command string, data interface{}) error {
	leaderID := string(pc.raft.Leader())
	if leaderID == "" {
		return fmt.Errorf("no leader available")
	}

	pc.mu.RLock()
	peer, ok := pc.peers[leaderID]
	pc.mu.RUnlock()

	if !ok || peer.APIAddress == "" {
		return fmt.Errorf("leader %s has no API address registered", leaderID)
	}

	cmd, err := json.Marshal(Command{Type: command, Data: data})
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Post("http://"+peer.APIAddress+"/internal/apply", "application/json", bytes.NewReader(cmd))
	if err != nil {
		return fmt.Errorf("forward command %s to leader %s: %w", command, leaderID, err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("forward command %s to leader %s: %s", command, leaderID, strings.TrimSpace(string(body)))
	}

	log.Debugf("Forwarded command %s to leader %s", command, leaderID)
	return nil
}

// ApplyRawCommand applies an already-encoded Raft command on this node. It
// requires leadership and is used by the leader's HTTP API to apply commands
// forwarded from followers.
func (pc *ProxyCoordinator) ApplyRawCommand(data []byte) error {
	if pc.raft.State() != raft.Leader {
		return fmt.Errorf("not the leader")
	}
	return pc.raft.Apply(data, 5*time.Second).Error()
}

// BroadcastCancel forwards a query cancellation to every peer proxy over its
// HTTP API (/queries/cancel). It returns true when at least one peer
// cancelled the query. Used for cross-proxy cancellation when the query is
// not registered on this node.
func (pc *ProxyCoordinator) BroadcastCancel(processID, secretKey uint32) bool {
	pc.mu.RLock()
	var apiAddresses []string
	for id, peer := range pc.peers {
		if id != pc.nodeID && peer.APIAddress != "" {
			apiAddresses = append(apiAddresses, peer.APIAddress)
		}
	}
	pc.mu.RUnlock()

	if len(apiAddresses) == 0 {
		return false
	}

	body, err := json.Marshal(CancelQueryRequest{ProcessID: processID, SecretKey: secretKey})
	if err != nil {
		return false
	}

	client := &http.Client{Timeout: 3 * time.Second}
	for _, addr := range apiAddresses {
		resp, err := client.Post("http://"+addr+"/queries/cancel", "application/json", bytes.NewReader(body))
		if err != nil {
			log.Warnf("Cross-proxy cancel to %s failed: %v", addr, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			log.Infof("Query %d cancelled via peer proxy %s", processID, addr)
			return true
		}
	}

	return false
}

// Stats returns statistics about the Raft cluster
func (pc *ProxyCoordinator) Stats() map[string]interface{} {
	pc.mu.RLock()
	defer pc.mu.RUnlock()

	stats := pc.raft.Stats()
	result := make(map[string]interface{})
	for k, v := range stats {
		result[k] = v
	}
	result["node_id"] = pc.nodeID
	result["is_leader"] = pc.isLeader
	result["leader_addr"] = pc.leaderAddr
	result["peer_count"] = len(pc.peers)

	// Add proxy-specific stats
	activePeers := 0
	failedPeers := 0
	totalLoad := 0

	for _, peer := range pc.peers {
		switch peer.Status {
		case "active":
			activePeers++
		case "failed":
			failedPeers++
		}
		totalLoad += peer.Load
	}

	result["active_proxies"] = activePeers
	result["failed_proxies"] = failedPeers
	result["total_load"] = totalLoad

	return result
}

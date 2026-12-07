package backend

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"sort"
	"sync"

	"github.com/cespare/xxhash/v2"
	"github.com/electric-saw/pg-shazam/internal/pkg/log"
	"github.com/electric-saw/pg-shazam/pkg/parser"
)

// VirtualNodesPerPartition defines how many virtual nodes each physical partition gets
// Higher values provide better distribution but use more memory
const VirtualNodesPerPartition = 150

// VNode represents a virtual node in the consistent hash ring
type VNode struct {
	Hash      uint64   // Hash value on the ring
	ClusterID int      // Physical cluster ID
	Cluster   *Cluster // Pointer to actual cluster
}

// EnhancedRing provides improved consistent hashing with virtual nodes
type EnhancedRing struct {
	vnodes      []*VNode
	clusters    []*Cluster
	size        int
	mu          sync.RWMutex
	stats       *RingStats
}

// RingStats tracks ring usage statistics
type RingStats struct {
	mu                sync.RWMutex
	QueryCount        map[int]uint64  // Queries per cluster
	KeyDistribution   map[int]uint64  // Keys per cluster
	LastRebalance     int64           // Unix timestamp
	VirtualNodesCount int             //Total virtual nodes
}

// NewEnhancedRing creates a new enhanced consistent hash ring with virtual nodes
func NewEnhancedRing(clusters ...*Cluster) (*EnhancedRing, error) {
	if len(clusters) == 0 || len(clusters) > MaxPartitions {
		return nil, fmt.Errorf("invalid number of partitions: %d, must be between 1 and %d", len(clusters), MaxPartitions)
	}

	ring := &EnhancedRing{
		clusters: clusters,
		size:     len(clusters),
		stats: &RingStats{
			QueryCount:      make(map[int]uint64),
			KeyDistribution: make(map[int]uint64),
		},
	}

	// Create virtual nodes for each physical cluster
	ring.vnodes = make([]*VNode, 0, len(clusters)*VirtualNodesPerPartition)
	for clusterID, cluster := range clusters {
		for vn := 0; vn < VirtualNodesPerPartition; vn++ {
			// Create unique hash for each virtual node
			hash := ring.hashVirtualNode(clusterID, vn)
			ring.vnodes = append(ring.vnodes, &VNode{
				Hash:      hash,
				ClusterID: clusterID,
				Cluster:   cluster,
			})
		}
	}

	// Sort vnodes by hash value for binary search
	sort.Slice(ring.vnodes, func(i, j int) bool {
		return ring.vnodes[i].Hash < ring.vnodes[j].Hash
	})

	ring.stats.VirtualNodesCount = len(ring.vnodes)
	log.Infof("Enhanced ring created with %d clusters and %d virtual nodes", len(clusters), len(ring.vnodes))

	return ring, nil
}

// hashVirtualNode creates a unique hash for a virtual node
func (r *EnhancedRing) hashVirtualNode(clusterID, vnodeID int) uint64 {
	h := fnv.New64a()
	binary.Write(h, binary.LittleEndian, int64(clusterID))
	binary.Write(h, binary.LittleEndian, int64(vnodeID))
	return h.Sum64()
}

// GetPartition finds the appropriate cluster for a query using consistent hashing
func (r *EnhancedRing) GetPartition(qry *parser.Query, shardColumns []string) *Partition {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Serialize the shard key
	key := r.serializeShardKey(qry, shardColumns)

	// Hash the key
	hash := xxhash.Sum64(key)

	// Find the appropriate virtual node using binary search
	idx := r.findVNode(hash)
	vnode := r.vnodes[idx]

	// Update statistics
	r.stats.mu.Lock()
	r.stats.QueryCount[vnode.ClusterID]++
	r.stats.mu.Unlock()

	log.Tracef("GetPartition: key=%s, hash=%d, vnode=%d, cluster=%d",
		string(key), hash, idx, vnode.ClusterID)

	return &Partition{
		Id:    uint64(vnode.ClusterID),
		Value: vnode.Cluster,
	}
}

// findVNode performs binary search to find the appropriate virtual node
func (r *EnhancedRing) findVNode(hash uint64) int {
	// Binary search for the first vnode with hash >= target hash
	idx := sort.Search(len(r.vnodes), func(i int) bool {
		return r.vnodes[i].Hash >= hash
	})

	// Wrap around if we've gone past the end
	if idx >= len(r.vnodes) {
		idx = 0
	}

	return idx
}

// serializeShardKey creates a consistent byte representation of the shard key
func (r *EnhancedRing) serializeShardKey(qry *parser.Query, shardColumns []string) []byte {
	if len(shardColumns) == 0 {
		// No shard columns specified, use table name
		return []byte(qry.TableName)
	}

	// Sort shard columns for consistent ordering
	sortedColumns := make([]string, len(shardColumns))
	copy(sortedColumns, shardColumns)
	sort.Strings(sortedColumns)

	// Build key from conditions
	keyParts := make([]string, 0, len(sortedColumns))
	foundValues := make(map[string]bool)

	// Extract values for shard columns from conditions
	for _, cond := range qry.Conditions {
		for _, col := range sortedColumns {
			if cond.Field == col && !foundValues[col] {
				keyParts = append(keyParts, fmt.Sprintf("%s=%s", col, cond.Value))
				foundValues[col] = true
			}
		}
	}

	// If we didn't find all shard columns, log a warning
	if len(keyParts) < len(sortedColumns) {
		log.Warnf("Shard key incomplete: expected %d columns, found %d. Query may scatter across clusters",
			len(sortedColumns), len(keyParts))
	}

	// Create consistent serialization
	result := ""
	for i, part := range keyParts {
		if i > 0 {
			result += "|"
		}
		result += part
	}

	return []byte(result)
}

// GetStats returns current ring statistics
func (r *EnhancedRing) GetStats() *RingStats {
	r.stats.mu.RLock()
	defer r.stats.mu.RUnlock()

	// Create a copy to avoid race conditions
	stats := &RingStats{
		QueryCount:        make(map[int]uint64),
		KeyDistribution:   make(map[int]uint64),
		LastRebalance:     r.stats.LastRebalance,
		VirtualNodesCount: r.stats.VirtualNodesCount,
	}

	for k, v := range r.stats.QueryCount {
		stats.QueryCount[k] = v
	}
	for k, v := range r.stats.KeyDistribution {
		stats.KeyDistribution[k] = v
	}

	return stats
}

// GetClusterLoad returns the query load for each cluster
func (r *EnhancedRing) GetClusterLoad() map[int]uint64 {
	r.stats.mu.RLock()
	defer r.stats.mu.RUnlock()

	load := make(map[int]uint64)
	for k, v := range r.stats.QueryCount {
		load[k] = v
	}
	return load
}

// ResetStats resets all statistics
func (r *EnhancedRing) ResetStats() {
	r.stats.mu.Lock()
	defer r.stats.mu.Unlock()

	r.stats.QueryCount = make(map[int]uint64)
	r.stats.KeyDistribution = make(map[int]uint64)
}

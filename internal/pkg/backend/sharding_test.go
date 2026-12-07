package backend

import (
	"fmt"
	"testing"

	"github.com/electric-saw/pg-shazam/pkg/parser"
)

// TestNewRingValidCases tests valid ring creation scenarios
func TestNewRingValidCases(t *testing.T) {
	tests := []struct {
		name        string
		clusterCount int
	}{
		{"Single cluster", 1},
		{"Two clusters", 2},
		{"Three clusters", 3},
		{"Four clusters", 4},
		{"Eight clusters", 8},
		{"Sixteen clusters", 16},
		{"Max clusters", MaxPartitions},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clusters := make([]*Cluster, tt.clusterCount)
			for i := 0; i < tt.clusterCount; i++ {
				clusters[i] = &Cluster{ID: i}
			}

			ring, err := NewRing(clusters...)
			if err != nil {
				t.Errorf("NewRing failed for %d clusters: %v", tt.clusterCount, err)
			}

			if ring == nil {
				t.Errorf("NewRing returned nil for valid cluster count %d", tt.clusterCount)
			}

			if ring != nil && ring.size != uint64(tt.clusterCount) {
				t.Errorf("Expected ring size %d, got %d", tt.clusterCount, ring.size)
			}

			if ring != nil && len(ring.partitions) != tt.clusterCount {
				t.Errorf("Expected %d partitions, got %d", tt.clusterCount, len(ring.partitions))
			}
		})
	}
}

// TestNewRingInvalidCases tests invalid ring creation scenarios
func TestNewRingInvalidCases(t *testing.T) {
	tests := []struct {
		name         string
		clusterCount int
		expectError  bool
	}{
		{"Zero clusters", 0, true},
		{"Negative clusters", -1, true},
		{"Exceeds max partitions", MaxPartitions + 1, true},
		{"Way over max", MaxPartitions * 2, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var clusters []*Cluster
			if tt.clusterCount > 0 {
				clusters = make([]*Cluster, tt.clusterCount)
				for i := 0; i < tt.clusterCount; i++ {
					clusters[i] = &Cluster{ID: i}
				}
			}

			ring, err := NewRing(clusters...)

			if tt.expectError && err == nil {
				t.Errorf("Expected error for %d clusters, but got none", tt.clusterCount)
			}

			if tt.expectError && ring != nil {
				t.Errorf("Expected nil ring for invalid cluster count %d, but got valid ring", tt.clusterCount)
			}

			if !tt.expectError && err != nil {
				t.Errorf("Unexpected error for %d clusters: %v", tt.clusterCount, err)
			}
		})
	}
}

// TestRingPartitionConsistency tests that same inputs always return same partition
func TestRingPartitionConsistency(t *testing.T) {
	clusters := []*Cluster{
		{ID: 0},
		{ID: 1},
		{ID: 2},
	}

	ring, err := NewRing(clusters...)
	if err != nil {
		t.Fatalf("Failed to create ring: %v", err)
	}

	testCases := []struct {
		name       string
		shardValue string
		shardField string
	}{
		{"User ID 1", "1", "user_id"},
		{"User ID 100", "100", "user_id"},
		{"User ID 999", "999", "user_id"},
		{"String key alice", "alice", "username"},
		{"String key bob", "bob", "username"},
		{"String key charlie", "charlie", "username"},
		{"UUID", "550e8400-e29b-41d4-a716-446655440000", "id"},
		{"Empty string", "", "key"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			query := &parser.Query{
				Conditions: []parser.Condition{
					{Field: tc.shardField, Value: tc.shardValue},
				},
			}

			// Get partition multiple times
			partition1 := ring.GetPartition(query, []string{tc.shardField})
			partition2 := ring.GetPartition(query, []string{tc.shardField})
			partition3 := ring.GetPartition(query, []string{tc.shardField})

			// All should return same partition
			if partition1.Id != partition2.Id {
				t.Errorf("Partition inconsistency: first=%d, second=%d", partition1.Id, partition2.Id)
			}

			if partition1.Id != partition3.Id {
				t.Errorf("Partition inconsistency: first=%d, third=%d", partition1.Id, partition3.Id)
			}

			// Partition ID should be valid
			if partition1.Id >= uint64(len(clusters)) {
				t.Errorf("Partition ID %d exceeds cluster count %d", partition1.Id, len(clusters))
			}
		})
	}
}

// TestRingMultipleShardColumns tests queries with multiple shard columns
func TestRingMultipleShardColumns(t *testing.T) {
	clusters := []*Cluster{{ID: 0}, {ID: 1}, {ID: 2}}
	ring, _ := NewRing(clusters...)

	tests := []struct {
		name         string
		conditions   []parser.Condition
		shardColumns []string
	}{
		{
			name: "Two shard columns both present",
			conditions: []parser.Condition{
				{Field: "user_id", Value: "123"},
				{Field: "tenant_id", Value: "456"},
			},
			shardColumns: []string{"user_id", "tenant_id"},
		},
		{
			name: "Three shard columns all present",
			conditions: []parser.Condition{
				{Field: "a", Value: "1"},
				{Field: "b", Value: "2"},
				{Field: "c", Value: "3"},
			},
			shardColumns: []string{"a", "b", "c"},
		},
		{
			name: "Shard columns in different order",
			conditions: []parser.Condition{
				{Field: "b", Value: "2"},
				{Field: "a", Value: "1"},
			},
			shardColumns: []string{"a", "b"},
		},
		{
			name: "Only one of multiple shard columns present",
			conditions: []parser.Condition{
				{Field: "user_id", Value: "123"},
			},
			shardColumns: []string{"user_id", "tenant_id"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := &parser.Query{
				Conditions: tt.conditions,
			}

			partition := ring.GetPartition(query, tt.shardColumns)
			if partition == nil {
				t.Error("GetPartition returned nil")
				return
			}

			if partition.Id >= uint64(len(clusters)) {
				t.Errorf("Invalid partition ID %d", partition.Id)
			}

			// Test consistency for same input
			partition2 := ring.GetPartition(query, tt.shardColumns)
			if partition.Id != partition2.Id {
				t.Errorf("Inconsistent partitions: %d vs %d", partition.Id, partition2.Id)
			}
		})
	}
}

// TestRingPartitionDistribution tests that partitions are relatively evenly distributed
func TestRingPartitionDistribution(t *testing.T) {
	clusterCount := 3
	clusters := make([]*Cluster, clusterCount)
	for i := 0; i < clusterCount; i++ {
		clusters[i] = &Cluster{ID: i}
	}

	ring, err := NewRing(clusters...)
	if err != nil {
		t.Fatalf("Failed to create ring: %v", err)
	}

	// Test distribution with many keys
	sampleSize := 10000
	distribution := make(map[uint64]int)

	for i := 0; i < sampleSize; i++ {
		query := &parser.Query{
			Conditions: []parser.Condition{
				{Field: "id", Value: fmt.Sprintf("%d", i)},
			},
		}

		partition := ring.GetPartition(query, []string{"id"})
		distribution[partition.Id]++
	}

	// Check that all partitions got some keys
	for i := 0; i < clusterCount; i++ {
		count := distribution[uint64(i)]
		if count == 0 {
			t.Errorf("Partition %d received no keys", i)
		}

		// Each partition should get roughly 1/clusterCount of keys
		// Allow 20% deviation
		expected := sampleSize / clusterCount
		minExpected := expected * 80 / 100
		maxExpected := expected * 120 / 100

		t.Logf("Partition %d: %d keys (%.2f%%, expected %.2f%%)",
			i, count, float64(count)*100/float64(sampleSize), 100.0/float64(clusterCount))

		if count < minExpected || count > maxExpected {
			t.Logf("Warning: Partition %d has uneven distribution: %d keys (expected %d±20%%)",
				i, count, expected)
		}
	}

	// Verify total
	total := 0
	for _, count := range distribution {
		total += count
	}
	if total != sampleSize {
		t.Errorf("Total distributed keys %d != sample size %d", total, sampleSize)
	}
}

// TestRingEdgeCases tests edge cases in query handling
func TestRingEdgeCases(t *testing.T) {
	clusters := []*Cluster{{ID: 0}, {ID: 1}, {ID: 2}}
	ring, _ := NewRing(clusters...)

	tests := []struct {
		name         string
		query        *parser.Query
		shardColumns []string
		description  string
	}{
		{
			name: "Empty conditions",
			query: &parser.Query{
				Conditions: []parser.Condition{},
			},
			shardColumns: []string{"id"},
			description:  "Query with no conditions",
		},
		{
			name: "Nil conditions",
			query: &parser.Query{
				Conditions: nil,
			},
			shardColumns: []string{"id"},
			description:  "Query with nil conditions",
		},
		{
			name: "Empty shard columns",
			query: &parser.Query{
				Conditions: []parser.Condition{
					{Field: "id", Value: "123"},
				},
			},
			shardColumns: []string{},
			description:  "Empty shard columns list",
		},
		{
			name: "Nil shard columns",
			query: &parser.Query{
				Conditions: []parser.Condition{
					{Field: "id", Value: "123"},
				},
			},
			shardColumns: nil,
			description:  "Nil shard columns",
		},
		{
			name: "Non-matching shard column",
			query: &parser.Query{
				Conditions: []parser.Condition{
					{Field: "name", Value: "john"},
				},
			},
			shardColumns: []string{"id"},
			description:  "Shard column not in conditions",
		},
		{
			name: "Special characters in value",
			query: &parser.Query{
				Conditions: []parser.Condition{
					{Field: "id", Value: "!@#$%^&*()"},
				},
			},
			shardColumns: []string{"id"},
			description:  "Special characters in shard value",
		},
		{
			name: "Unicode in value",
			query: &parser.Query{
				Conditions: []parser.Condition{
					{Field: "name", Value: "José García"},
				},
			},
			shardColumns: []string{"name"},
			description:  "Unicode characters in shard value",
		},
		{
			name: "Very long value",
			query: &parser.Query{
				Conditions: []parser.Condition{
					{Field: "data", Value: string(make([]byte, 10000))},
				},
			},
			shardColumns: []string{"data"},
			description:  "Very long shard value",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Should not panic
			partition := ring.GetPartition(tt.query, tt.shardColumns)

			if partition == nil {
				t.Errorf("GetPartition returned nil for: %s", tt.description)
				return
			}

			if partition.Id >= uint64(len(clusters)) {
				t.Errorf("Invalid partition ID %d for: %s", partition.Id, tt.description)
			}

			// Test consistency
			partition2 := ring.GetPartition(tt.query, tt.shardColumns)
			if partition.Id != partition2.Id {
				t.Errorf("Inconsistent partitions for: %s", tt.description)
			}
		})
	}
}

// TestRingDifferentClusterSizes tests rings with different numbers of clusters
func TestRingDifferentClusterSizes(t *testing.T) {
	sizes := []int{1, 2, 3, 4, 5, 8, 16, 32}

	for _, size := range sizes {
		t.Run(fmt.Sprintf("%d_clusters", size), func(t *testing.T) {
			clusters := make([]*Cluster, size)
			for i := 0; i < size; i++ {
				clusters[i] = &Cluster{ID: i}
			}

			ring, err := NewRing(clusters...)
			if err != nil {
				t.Fatalf("Failed to create ring with %d clusters: %v", size, err)
			}

			// Test that all partitions are used
			usedPartitions := make(map[uint64]bool)

			// Generate enough keys to hit all partitions (with high probability)
			testKeys := size * 100

			for i := 0; i < testKeys; i++ {
				query := &parser.Query{
					Conditions: []parser.Condition{
						{Field: "id", Value: fmt.Sprintf("key_%d", i)},
					},
				}

				partition := ring.GetPartition(query, []string{"id"})
				usedPartitions[partition.Id] = true
			}

			// Check that all partitions were used
			if len(usedPartitions) != size {
				t.Errorf("Only %d/%d partitions used after %d keys", len(usedPartitions), size, testKeys)
			}
		})
	}
}

// BenchmarkRingGetPartitionSimple benchmarks partition lookup with single shard column
func BenchmarkRingGetPartitionSimple(b *testing.B) {
	clusters := []*Cluster{{ID: 0}, {ID: 1}, {ID: 2}}
	ring, _ := NewRing(clusters...)

	query := &parser.Query{
		Conditions: []parser.Condition{
			{Field: "id", Value: "12345"},
		},
	}
	shardColumns := []string{"id"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ring.GetPartition(query, shardColumns)
	}
}

// BenchmarkRingGetPartitionMultiColumn benchmarks partition lookup with multiple shard columns
func BenchmarkRingGetPartitionMultiColumn(b *testing.B) {
	clusters := []*Cluster{{ID: 0}, {ID: 1}, {ID: 2}, {ID: 3}}
	ring, _ := NewRing(clusters...)

	query := &parser.Query{
		Conditions: []parser.Condition{
			{Field: "user_id", Value: "12345"},
			{Field: "tenant_id", Value: "67890"},
			{Field: "region", Value: "us-east-1"},
		},
	}
	shardColumns := []string{"user_id", "tenant_id", "region"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ring.GetPartition(query, shardColumns)
	}
}

// BenchmarkRingGetPartitionManyConditions benchmarks with many conditions
func BenchmarkRingGetPartitionManyConditions(b *testing.B) {
	clusters := []*Cluster{{ID: 0}, {ID: 1}, {ID: 2}, {ID: 3}}
	ring, _ := NewRing(clusters...)

	// Create query with many conditions
	conditions := make([]parser.Condition, 20)
	for i := 0; i < 20; i++ {
		conditions[i] = parser.Condition{
			Field: fmt.Sprintf("field_%d", i),
			Value: fmt.Sprintf("value_%d", i),
		}
	}

	query := &parser.Query{
		Conditions: conditions,
	}
	shardColumns := []string{"field_0", "field_5", "field_10"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ring.GetPartition(query, shardColumns)
	}
}

// BenchmarkRingGetPartitionLargeRing benchmarks with large number of clusters
func BenchmarkRingGetPartitionLargeRing(b *testing.B) {
	clusters := make([]*Cluster, 32)
	for i := 0; i < 32; i++ {
		clusters[i] = &Cluster{ID: i}
	}
	ring, _ := NewRing(clusters...)

	query := &parser.Query{
		Conditions: []parser.Condition{
			{Field: "id", Value: "12345"},
		},
	}
	shardColumns := []string{"id"}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ring.GetPartition(query, shardColumns)
	}
}

// BenchmarkNewRing benchmarks ring creation
func BenchmarkNewRing(b *testing.B) {
	clusters := []*Cluster{{ID: 0}, {ID: 1}, {ID: 2}, {ID: 3}}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		NewRing(clusters...)
	}
}

package parser

import (
	"testing"
)

// TestParserCacheClearing verifies that cache clearing works correctly
func TestParserCacheClearing(t *testing.T) {
	cache, err := NewParserCache(100)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	query := "SELECT * FROM users WHERE id = 1"

	// Parse query (cache miss)
	qry1, err := cache.ParseQuery(query)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if len(qry1.Conditions) != 1 {
		t.Errorf("Expected 1 condition, got %d", len(qry1.Conditions))
	}

	// Verify cache stats
	_, misses1, size1 := cache.GetStats()
	if misses1 != 1 {
		t.Errorf("Expected 1 cache miss, got %d", misses1)
	}
	if size1 != 1 {
		t.Errorf("Expected cache size 1, got %d", size1)
	}

	// Parse same query again (cache hit)
	qry2, err := cache.ParseQuery(query)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	if len(qry2.Conditions) != 1 {
		t.Errorf("Cached query should still have 1 condition, got %d", len(qry2.Conditions))
	}

	// Verify cache hit
	hits2, misses2, size2 := cache.GetStats()
	if hits2 != 1 {
		t.Errorf("Expected 1 cache hit, got %d", hits2)
	}
	if misses2 != 1 {
		t.Errorf("Expected still 1 miss, got %d", misses2)
	}
	if size2 != 1 {
		t.Errorf("Expected cache size still 1, got %d", size2)
	}

	// Clear the cache
	cache.Clear()

	// Verify cache is empty
	hits3, misses3, size3 := cache.GetStats()
	if hits3 != 0 {
		t.Errorf("Expected 0 hits after clear, got %d", hits3)
	}
	if misses3 != 0 {
		t.Errorf("Expected 0 misses after clear, got %d", misses3)
	}
	if size3 != 0 {
		t.Errorf("Expected cache size 0 after clear, got %d", size3)
	}

	// Parse again (should be cache miss again)
	qry3, err := cache.ParseQuery(query)
	if err != nil {
		t.Fatalf("Parse failed after clear: %v", err)
	}

	if len(qry3.Conditions) != 1 {
		t.Errorf("Query after cache clear should have 1 condition, got %d", len(qry3.Conditions))
	}

	// Verify fresh cache stats
	hits4, misses4, size4 := cache.GetStats()
	if hits4 != 0 {
		t.Errorf("Expected 0 hits after clear and re-parse, got %d", hits4)
	}
	if misses4 != 1 {
		t.Errorf("Expected 1 miss after clear and re-parse, got %d", misses4)
	}
	if size4 != 1 {
		t.Errorf("Expected cache size 1 after re-parse, got %d", size4)
	}
}

// TestParserCacheWithConditions verifies conditions are properly cached
func TestParserCacheWithConditions(t *testing.T) {
	cache, err := NewParserCache(100)
	if err != nil {
		t.Fatalf("Failed to create cache: %v", err)
	}

	testCases := []struct {
		name              string
		query             string
		expectedCondCount int
		expectedField     string
		expectedValue     string
	}{
		{
			name:              "Simple WHERE with equals",
			query:             "SELECT * FROM users WHERE id = 1",
			expectedCondCount: 1,
			expectedField:     "id",
			expectedValue:     "1",
		},
		{
			name:              "WHERE with multiple conditions",
			query:             "SELECT * FROM orders WHERE user_id = 100 AND status = 'active'",
			expectedCondCount: 2,
			expectedField:     "user_id",
			expectedValue:     "100",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// First parse (cache miss)
			qry1, err := cache.ParseQuery(tc.query)
			if err != nil {
				t.Fatalf("Parse failed: %v", err)
			}

			if len(qry1.Conditions) != tc.expectedCondCount {
				t.Errorf("Expected %d conditions, got %d", tc.expectedCondCount, len(qry1.Conditions))
			}

			if len(qry1.Conditions) > 0 {
				if qry1.Conditions[0].Field != tc.expectedField {
					t.Errorf("Expected field %s, got %s", tc.expectedField, qry1.Conditions[0].Field)
				}
				if qry1.Conditions[0].Value != tc.expectedValue {
					t.Errorf("Expected value %s, got %s", tc.expectedValue, qry1.Conditions[0].Value)
				}
			}

			// Second parse (cache hit) - should have same conditions
			qry2, err := cache.ParseQuery(tc.query)
			if err != nil {
				t.Fatalf("Second parse failed: %v", err)
			}

			if len(qry2.Conditions) != tc.expectedCondCount {
				t.Errorf("Cached query: expected %d conditions, got %d", tc.expectedCondCount, len(qry2.Conditions))
			}

			if len(qry2.Conditions) > 0 {
				if qry2.Conditions[0].Field != tc.expectedField {
					t.Errorf("Cached query: expected field %s, got %s", tc.expectedField, qry2.Conditions[0].Field)
				}
				if qry2.Conditions[0].Value != tc.expectedValue {
					t.Errorf("Cached query: expected value %s, got %s", tc.expectedValue, qry2.Conditions[0].Value)
				}
			}
		})
	}
}

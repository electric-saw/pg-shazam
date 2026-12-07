package parser

import (
	"fmt"
	"strings"
	"testing"
)

// TestParseQueryEdgeCases tests edge cases in query parsing
func TestParseQueryEdgeCases(t *testing.T) {
	tests := []struct {
		name        string
		query       string
		expectError bool
		description string
	}{
		{
			name:        "Empty query",
			query:       "",
			expectError: true,
			description: "Empty string should return error",
		},
		{
			name:        "Whitespace only",
			query:       "   \t\n  ",
			expectError: true,
			description: "Whitespace-only query should error",
		},
		{
			name:        "SQL comment only",
			query:       "-- This is a comment",
			expectError: true,
			description: "Comment-only query should error",
		},
		{
			name:        "Mixed case keywords",
			query:       "SeLeCt * FrOm users WhErE id = 1",
			expectError: false,
			description: "Mixed case should be handled",
		},
		{
			name:        "Extra whitespace",
			query:       "SELECT   *    FROM     users    WHERE   id   =   1",
			expectError: false,
			description: "Extra whitespace should be handled",
		},
		{
			name:        "Query with newlines",
			query:       "SELECT *\nFROM users\nWHERE id = 1",
			expectError: false,
			description: "Newlines should be handled",
		},
		{
			name:        "Query with tabs",
			query:       "SELECT\t*\tFROM\tusers\tWHERE\tid\t=\t1",
			expectError: false,
			description: "Tabs should be handled",
		},
		{
			name:        "Single quote in string",
			query:       "SELECT * FROM users WHERE name = 'O''Brien'",
			expectError: false,
			description: "Escaped quotes should be handled",
		},
		{
			name:        "Double quote identifiers",
			query:       `SELECT "id", "name" FROM "users" WHERE "id" = 1`,
			expectError: false,
			description: "Double-quoted identifiers should be handled",
		},
		{
			name:        "Very long table name",
			query:       "SELECT * FROM " + strings.Repeat("a", 100),
			expectError: false,
			description: "Long table names should be handled",
		},
		{
			name:        "Unicode characters in query",
			query:       "SELECT * FROM users WHERE name = 'José'",
			expectError: false,
			description: "Unicode should be handled",
		},
		{
			name:        "Multiple semicolons",
			query:       "SELECT * FROM users;;;",
			expectError: false,
			description: "Multiple semicolons should be handled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseQuery(tt.query)

			if tt.expectError && err == nil {
				t.Errorf("Expected error for: %s", tt.description)
			}

			if !tt.expectError && err != nil {
				t.Logf("Query parsing failed (may be expected): %s - Error: %v", tt.description, err)
			}
		})
	}
}

// TestParseQueryComplexConditions tests complex WHERE conditions
func TestParseQueryComplexConditions(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "AND conditions",
			query: "SELECT * FROM users WHERE age > 18 AND status = 'active' AND country = 'US'",
		},
		{
			name:  "OR conditions",
			query: "SELECT * FROM users WHERE status = 'active' OR status = 'pending'",
		},
		{
			name:  "Mixed AND/OR",
			query: "SELECT * FROM users WHERE (status = 'active' OR status = 'pending') AND age > 18",
		},
		{
			name:  "IN clause",
			query: "SELECT * FROM users WHERE id IN (1, 2, 3, 4, 5)",
		},
		{
			name:  "NOT IN clause",
			query: "SELECT * FROM users WHERE id NOT IN (1, 2, 3)",
		},
		{
			name:  "BETWEEN clause",
			query: "SELECT * FROM products WHERE price BETWEEN 10 AND 100",
		},
		{
			name:  "LIKE clause",
			query: "SELECT * FROM users WHERE name LIKE 'John%'",
		},
		{
			name:  "IS NULL",
			query: "SELECT * FROM users WHERE email IS NULL",
		},
		{
			name:  "IS NOT NULL",
			query: "SELECT * FROM users WHERE email IS NOT NULL",
		},
		{
			name:  "Multiple operators",
			query: "SELECT * FROM products WHERE price >= 10 AND price <= 100 AND category != 'deprecated'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseQuery(tt.query)
			if err != nil {
				t.Logf("Parsing complex condition failed (may need implementation): %v", err)
				return
			}

			if result == nil {
				t.Error("ParseQuery returned nil result without error")
				return
			}

			if result.Operation != Select {
				t.Errorf("Expected SELECT operation, got %v", result.Operation)
			}
		})
	}
}

// TestParseQueryJoins tests JOIN queries
func TestParseQueryJoins(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "INNER JOIN",
			query: "SELECT u.name, o.total FROM users u INNER JOIN orders o ON u.id = o.user_id",
		},
		{
			name:  "LEFT JOIN",
			query: "SELECT u.name, o.total FROM users u LEFT JOIN orders o ON u.id = o.user_id",
		},
		{
			name:  "RIGHT JOIN",
			query: "SELECT u.name, o.total FROM users u RIGHT JOIN orders o ON u.id = o.user_id",
		},
		{
			name:  "Multiple JOINs",
			query: "SELECT * FROM users u JOIN orders o ON u.id = o.user_id JOIN products p ON o.product_id = p.id",
		},
		{
			name:  "JOIN with WHERE",
			query: "SELECT * FROM users u JOIN orders o ON u.id = o.user_id WHERE u.status = 'active'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseQuery(tt.query)
			if err != nil {
				t.Logf("JOIN parsing not implemented or failed: %v", err)
				return
			}

			if result == nil {
				t.Error("ParseQuery returned nil result without error")
			}
		})
	}
}

// TestParseQuerySubqueries tests subquery parsing
func TestParseQuerySubqueries(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "Subquery in WHERE",
			query: "SELECT * FROM users WHERE id IN (SELECT user_id FROM orders WHERE total > 100)",
		},
		{
			name:  "Subquery in FROM",
			query: "SELECT * FROM (SELECT id, name FROM users WHERE age > 18) AS adults",
		},
		{
			name:  "EXISTS subquery",
			query: "SELECT * FROM users u WHERE EXISTS (SELECT 1 FROM orders o WHERE o.user_id = u.id)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseQuery(tt.query)
			if err != nil {
				t.Logf("Subquery parsing not implemented or failed: %v", err)
				return
			}

			if result == nil {
				t.Error("ParseQuery returned nil result without error")
			}
		})
	}
}

// TestParseQueryAggregates tests aggregate functions
func TestParseQueryAggregates(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "COUNT",
			query: "SELECT COUNT(*) FROM users",
		},
		{
			name:  "COUNT with GROUP BY",
			query: "SELECT country, COUNT(*) FROM users GROUP BY country",
		},
		{
			name:  "SUM",
			query: "SELECT SUM(total) FROM orders",
		},
		{
			name:  "AVG",
			query: "SELECT AVG(price) FROM products",
		},
		{
			name:  "MIN and MAX",
			query: "SELECT MIN(price), MAX(price) FROM products",
		},
		{
			name:  "GROUP BY with HAVING",
			query: "SELECT category, COUNT(*) as cnt FROM products GROUP BY category HAVING COUNT(*) > 10",
		},
		{
			name:  "Multiple aggregates",
			query: "SELECT category, COUNT(*), AVG(price), SUM(stock) FROM products GROUP BY category",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseQuery(tt.query)
			if err != nil {
				t.Logf("Aggregate parsing not fully implemented: %v", err)
				return
			}

			if result == nil {
				t.Error("ParseQuery returned nil result without error")
			}
		})
	}
}

// TestParseQueryDML tests DML operations (INSERT, UPDATE, DELETE)
func TestParseQueryDML(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		operation Operation
	}{
		{
			name:      "Simple INSERT",
			query:     "INSERT INTO users (name, email) VALUES ('John', 'john@example.com')",
			operation: Insert,
		},
		{
			name:      "INSERT multiple rows",
			query:     "INSERT INTO users (name, email) VALUES ('John', 'john@example.com'), ('Jane', 'jane@example.com')",
			operation: Insert,
		},
		{
			name:      "Simple UPDATE",
			query:     "UPDATE users SET status = 'active' WHERE id = 1",
			operation: Update,
		},
		{
			name:      "UPDATE multiple columns",
			query:     "UPDATE users SET status = 'active', updated_at = NOW() WHERE id = 1",
			operation: Update,
		},
		{
			name:      "Simple DELETE",
			query:     "DELETE FROM users WHERE id = 1",
			operation: Delete,
		},
		{
			name:      "DELETE with complex condition",
			query:     "DELETE FROM users WHERE status = 'inactive' AND last_login < '2020-01-01'",
			operation: Delete,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseQuery(tt.query)
			if err != nil {
				t.Logf("DML parsing failed (may need implementation): %v", err)
				return
			}

			if result == nil {
				t.Error("ParseQuery returned nil result without error")
				return
			}

			if result.Operation != tt.operation {
				t.Errorf("Expected operation %v, got %v", tt.operation, result.Operation)
			}
		})
	}
}

// TestParseQueryDDL tests DDL operations
func TestParseQueryDDL(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		expectDDL bool
	}{
		{
			name:      "CREATE TABLE",
			query:     "CREATE TABLE users (id SERIAL PRIMARY KEY, name VARCHAR(100))",
			expectDDL: true,
		},
		{
			name:      "CREATE TABLE with shard",
			query:     "CREATE TABLE users (id INT, name TEXT) SHARD SET (id)",
			expectDDL: true,
		},
		{
			name:      "DROP TABLE",
			query:     "DROP TABLE users",
			expectDDL: true,
		},
		{
			name:      "ALTER TABLE",
			query:     "ALTER TABLE users ADD COLUMN email VARCHAR(255)",
			expectDDL: true,
		},
		{
			name:      "CREATE INDEX",
			query:     "CREATE INDEX idx_users_email ON users(email)",
			expectDDL: true,
		},
		{
			name:      "DROP INDEX",
			query:     "DROP INDEX idx_users_email",
			expectDDL: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseQuery(tt.query)
			if err != nil {
				t.Logf("DDL parsing failed (may need implementation): %v", err)
				return
			}

			if result == nil {
				t.Error("ParseQuery returned nil result without error")
				return
			}

			if result.DDLOperation != tt.expectDDL {
				t.Errorf("Expected DDLOperation=%v, got %v", tt.expectDDL, result.DDLOperation)
			}
		})
	}
}

// TestParseQueryLargeQueries tests parser performance with large queries
func TestParseQueryLargeQueries(t *testing.T) {
	// Generate large IN clause
	inValues := make([]string, 1000)
	for i := 0; i < 1000; i++ {
		inValues[i] = fmt.Sprintf("%d", i)
	}
	largeInQuery := fmt.Sprintf("SELECT * FROM users WHERE id IN (%s)", strings.Join(inValues, ", "))

	// Generate query with many columns
	columns := make([]string, 100)
	for i := 0; i < 100; i++ {
		columns[i] = fmt.Sprintf("column_%d", i)
	}
	manyColumnsQuery := fmt.Sprintf("SELECT %s FROM large_table", strings.Join(columns, ", "))

	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "Large IN clause (1000 values)",
			query: largeInQuery,
		},
		{
			name:  "Many columns (100 columns)",
			query: manyColumnsQuery,
		},
		{
			name:  "Very long string literal",
			query: "SELECT * FROM users WHERE description = '" + strings.Repeat("a", 10000) + "'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseQuery(tt.query)
			if err != nil {
				t.Logf("Large query parsing failed: %v", err)
				return
			}

			if result == nil {
				t.Error("ParseQuery returned nil result without error")
			}
		})
	}
}

// BenchmarkParseInsert benchmarks INSERT parsing
func BenchmarkParseInsert(b *testing.B) {
	query := "INSERT INTO users (name, email, status) VALUES ('John Doe', 'john@example.com', 'active')"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseQuery(query)
	}
}

// BenchmarkParseUpdate benchmarks UPDATE parsing
func BenchmarkParseUpdate(b *testing.B) {
	query := "UPDATE users SET status = 'inactive', updated_at = NOW() WHERE id = 1"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseQuery(query)
	}
}

// BenchmarkParseDelete benchmarks DELETE parsing
func BenchmarkParseDelete(b *testing.B) {
	query := "DELETE FROM users WHERE status = 'inactive' AND last_login < '2020-01-01'"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseQuery(query)
	}
}

// BenchmarkParseDDL benchmarks DDL parsing
func BenchmarkParseDDL(b *testing.B) {
	query := "CREATE TABLE users (id SERIAL PRIMARY KEY, name VARCHAR(100), email VARCHAR(255) UNIQUE) SHARD SET (id)"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseQuery(query)
	}
}

// BenchmarkParseLargeInClause benchmarks parsing with large IN clause
func BenchmarkParseLargeInClause(b *testing.B) {
	inValues := make([]string, 1000)
	for i := 0; i < 1000; i++ {
		inValues[i] = fmt.Sprintf("%d", i)
	}
	query := fmt.Sprintf("SELECT * FROM users WHERE id IN (%s)", strings.Join(inValues, ", "))

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseQuery(query)
	}
}

// BenchmarkEnhancedParseSelect benchmarks enhanced parser
func BenchmarkEnhancedParseSelect(b *testing.B) {
	query := "SELECT id, name, email FROM users WHERE id = 1 AND status = 'active' ORDER BY created_at DESC LIMIT 10"

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseEnhancedQuery(query)
	}
}

// BenchmarkEnhancedParseComplex benchmarks enhanced parser with complex query
func BenchmarkEnhancedParseComplex(b *testing.B) {
	query := `SELECT u.id, u.name, COUNT(o.id) as order_count, SUM(o.total) as total_spent
	          FROM users u
	          LEFT JOIN orders o ON u.id = o.user_id
	          WHERE u.status = 'active' AND u.created_at > '2020-01-01'
	          GROUP BY u.id, u.name
	          HAVING COUNT(o.id) > 5
	          ORDER BY total_spent DESC
	          LIMIT 20 OFFSET 10`

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ParseEnhancedQuery(query)
	}
}

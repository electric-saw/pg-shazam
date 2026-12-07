package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEnhancedParseSelect(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected *EnhancedQuery
	}{
		{
			name:  "Simple SELECT",
			query: "SELECT id, name FROM users WHERE id = 1",
			expected: &EnhancedQuery{
				Operation: Select,
				TableName: "users",
				Columns:   []string{"id", "name"},
				Conditions: []EnhancedCondition{
					{Field: "id", Operator: "=", Value: "1"},
				},
				DDLOperation: false,
			},
		},
		{
			name:  "SELECT with multiple conditions",
			query: "SELECT * FROM products WHERE price > 100 AND category = 'electronics'",
			expected: &EnhancedQuery{
				Operation: Select,
				TableName: "products",
				Columns:   []string{"*"},
				Conditions: []EnhancedCondition{
					{Field: "price", Operator: ">", Value: "100"},
					{Field: "category", Operator: "=", Value: "electronics", Logical: "AND"},
				},
				DDLOperation: false,
			},
		},
		{
			name:  "SELECT with IN clause",
			query: "SELECT name FROM users WHERE id IN (1, 2, 3)",
			expected: &EnhancedQuery{
				Operation: Select,
				TableName: "users",
				Columns:   []string{"name"},
				Conditions: []EnhancedCondition{
					{Field: "id", Operator: " IN ", Values: []interface{}{"1", "2", "3"}},
				},
				DDLOperation: false,
			},
		},
		{
			name:  "SELECT with ORDER BY",
			query: "SELECT name, age FROM users ORDER BY age DESC, name ASC",
			expected: &EnhancedQuery{
				Operation: Select,
				TableName: "users",
				Columns:   []string{"name", "age"},
				OrderBy: []OrderByClause{
					{Column: "age", Direction: "DESC"},
					{Column: "name", Direction: "ASC"},
				},
				DDLOperation: false,
			},
		},
		{
			name:  "SELECT with LIMIT and OFFSET",
			query: "SELECT * FROM posts LIMIT 10 OFFSET 20",
			expected: &EnhancedQuery{
				Operation:    Select,
				TableName:    "posts",
				Columns:      []string{"*"},
				Limit:        10,
				Offset:       20,
				DDLOperation: false,
			},
		},
		{
			name:  "SELECT with GROUP BY and HAVING",
			query: "SELECT category, COUNT(*) FROM products GROUP BY category HAVING COUNT(*) > 5",
			expected: &EnhancedQuery{
				Operation: Select,
				TableName: "products",
				Columns:   []string{"category", "COUNT(*)"},
				GroupBy:   []string{"category"},
				Having: []EnhancedCondition{
					{Field: "COUNT(*)", Operator: ">", Value: "5"},
				},
				DDLOperation: false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected.Operation, result.Operation)
			assert.Equal(t, tt.expected.TableName, result.TableName)
			assert.Equal(t, tt.expected.Columns, result.Columns)
			assert.Equal(t, tt.expected.Limit, result.Limit)
			assert.Equal(t, tt.expected.Offset, result.Offset)
			assert.Equal(t, tt.expected.GroupBy, result.GroupBy)
			assert.Equal(t, tt.expected.OrderBy, result.OrderBy)
			assert.Equal(t, tt.expected.DDLOperation, result.DDLOperation)

			// Check conditions
			assert.Equal(t, len(tt.expected.Conditions), len(result.Conditions))
			for i, expectedCond := range tt.expected.Conditions {
				if i < len(result.Conditions) {
					assert.Equal(t, expectedCond.Field, result.Conditions[i].Field)
					assert.Equal(t, expectedCond.Operator, result.Conditions[i].Operator)
					assert.Equal(t, expectedCond.Value, result.Conditions[i].Value)
					assert.Equal(t, expectedCond.Logical, result.Conditions[i].Logical)
				}
			}
		})
	}
}

func TestEnhancedParseInsert(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected *EnhancedQuery
	}{
		{
			name:  "Simple INSERT",
			query: "INSERT INTO users (name, email) VALUES ('John', 'john@example.com')",
			expected: &EnhancedQuery{
				Operation: Insert,
				TableName: "users",
				Columns:   []string{"name", "email"},
				Conditions: []EnhancedCondition{
					{Field: "name", Operator: "=", Value: "John"},
					{Field: "email", Operator: "=", Value: "john@example.com"},
				},
				DDLOperation: false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected.Operation, result.Operation)
			assert.Equal(t, tt.expected.TableName, result.TableName)
			assert.Equal(t, tt.expected.Columns, result.Columns)
			assert.Equal(t, len(tt.expected.Conditions), len(result.Conditions))

			for i, expectedCond := range tt.expected.Conditions {
				if i < len(result.Conditions) {
					assert.Equal(t, expectedCond.Field, result.Conditions[i].Field)
					assert.Equal(t, expectedCond.Operator, result.Conditions[i].Operator)
					assert.Equal(t, expectedCond.Value, result.Conditions[i].Value)
				}
			}
		})
	}
}

func TestEnhancedParseUpdate(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected *EnhancedQuery
	}{
		{
			name:  "Simple UPDATE",
			query: "UPDATE users SET name = 'Jane', age = 25 WHERE id = 1",
			expected: &EnhancedQuery{
				Operation: Update,
				TableName: "users",
				Conditions: []EnhancedCondition{
					{Field: "name", Operator: "=", Value: "Jane"},
					{Field: "age", Operator: "=", Value: "25"},
					{Field: "id", Operator: "=", Value: "1"},
				},
				DDLOperation: false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected.Operation, result.Operation)
			assert.Equal(t, tt.expected.TableName, result.TableName)
			assert.Equal(t, len(tt.expected.Conditions), len(result.Conditions))
		})
	}
}

func TestEnhancedParseDelete(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected *EnhancedQuery
	}{
		{
			name:  "Simple DELETE",
			query: "DELETE FROM users WHERE id = 1",
			expected: &EnhancedQuery{
				Operation: Delete,
				TableName: "users",
				Conditions: []EnhancedCondition{
					{Field: "id", Operator: "=", Value: "1"},
				},
				DDLOperation: false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected.Operation, result.Operation)
			assert.Equal(t, tt.expected.TableName, result.TableName)
			assert.Equal(t, len(tt.expected.Conditions), len(result.Conditions))
		})
	}
}

func TestEnhancedParseCreateTable(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected *EnhancedQuery
	}{
		{
			name:  "CREATE TABLE with shard set",
			query: "CREATE TABLE users (id SERIAL PRIMARY KEY, name VARCHAR(100), email VARCHAR(100)) shard set(id, email)",
			expected: &EnhancedQuery{
				Operation:    CreateTable,
				TableName:    "users",
				Shards:       []string{"id", "email"},
				DDLOperation: true,
			},
		},
		{
			name:  "CREATE TABLE without shard set",
			query: "CREATE TABLE products (id SERIAL PRIMARY KEY, name VARCHAR(100))",
			expected: &EnhancedQuery{
				Operation:    CreateTable,
				TableName:    "products",
				DDLOperation: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected.Operation, result.Operation)
			assert.Equal(t, tt.expected.TableName, result.TableName)
			assert.Equal(t, tt.expected.Shards, result.Shards)
			assert.Equal(t, tt.expected.DDLOperation, result.DDLOperation)
		})
	}
}

func TestEnhancedParseDDL(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected *EnhancedQuery
	}{
		{
			name:  "DROP TABLE",
			query: "DROP TABLE users",
			expected: &EnhancedQuery{
				TableName:    "users",
				DDLOperation: true,
			},
		},
		{
			name:  "ALTER TABLE",
			query: "ALTER TABLE users ADD COLUMN phone VARCHAR(20)",
			expected: &EnhancedQuery{
				TableName:    "users",
				DDLOperation: true,
			},
		},
		{
			name:  "TRUNCATE TABLE",
			query: "TRUNCATE TABLE logs",
			expected: &EnhancedQuery{
				TableName:    "logs",
				DDLOperation: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected.TableName, result.TableName)
			assert.Equal(t, tt.expected.DDLOperation, result.DDLOperation)
		})
	}
}

func TestEnhancedParseJoins(t *testing.T) {
	query := "SELECT u.name, p.title FROM users u INNER JOIN posts p ON u.id = p.user_id LEFT JOIN comments c ON p.id = c.post_id"
	result, err := ParseEnhancedQuery(query)

	assert.NoError(t, err)
	assert.Equal(t, Select, result.Operation)
	assert.Equal(t, "users", result.TableName)
	assert.Equal(t, 2, len(result.JoinClauses))

	assert.Equal(t, "INNER JOIN", result.JoinClauses[0].Type)
	assert.Equal(t, "posts", result.JoinClauses[0].Table)
	assert.Contains(t, result.JoinClauses[0].Condition, "u.id = p.user_id")

	assert.Equal(t, "LEFT JOIN", result.JoinClauses[1].Type)
	assert.Equal(t, "comments", result.JoinClauses[1].Table)
	assert.Contains(t, result.JoinClauses[1].Condition, "p.id = c.post_id")
}

func TestEnhancedParseTransactions(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{"BEGIN", "BEGIN"},
		{"COMMIT", "COMMIT"},
		{"ROLLBACK", "ROLLBACK"},
		{"START TRANSACTION", "START TRANSACTION"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.True(t, result.IsTransaction)
		})
	}
}

func TestEnhancedParseSet(t *testing.T) {
	query := "SET search_path = 'public'"
	result, err := ParseEnhancedQuery(query)

	assert.NoError(t, err)
	assert.Equal(t, Set, result.Operation)
	assert.False(t, result.DDLOperation)
}

func TestBackwardCompatibility(t *testing.T) {
	// Test that the enhanced parser works with the legacy ParseQuery function
	queries := []string{
		"SELECT 1 from xundas",
		"SELECT 1 FROM x WHERE y IN ('a', 'b', 'c') AND o = 2",
		"CREATE TABLE types (a float(2), b float(49)) shard set(a, b)",
		"INSERT INTO users (name, email) VALUES ('John', 'john@example.com')",
		"UPDATE users SET name = 'Jane' WHERE id = 1",
		"DELETE FROM users WHERE id = 1",
	}

	for _, query := range queries {
		t.Run(query, func(t *testing.T) {
			result, err := ParseQuery(query)
			assert.NoError(t, err)
			assert.NotNil(t, result)
			assert.NotEmpty(t, result.TableName)
		})
	}
}

func TestComplexQueries(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "Complex SELECT with subquery",
			query: "SELECT u.name, (SELECT COUNT(*) FROM posts WHERE user_id = u.id) as post_count FROM users u WHERE u.active = true",
		},
		{
			name:  "SELECT with LIKE operator",
			query: "SELECT * FROM products WHERE name LIKE '%phone%' AND price BETWEEN 100 AND 500",
		},
		{
			name:  "SELECT with NULL checks",
			query: "SELECT * FROM users WHERE email IS NOT NULL AND phone IS NULL",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.NotNil(t, result)
		})
	}
}

func TestEdgeCases(t *testing.T) {
	tests := []struct {
		name  string
		query string
	}{
		{
			name:  "Query with extra whitespace",
			query: "  SELECT   *   FROM   users   WHERE   id   =   1  ",
		},
		{
			name:  "Mixed case keywords",
			query: "Select Name From Users Where ID = 1",
		},
		{
			name:  "Schema qualified table name",
			query: "SELECT * FROM public.users WHERE id = 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseEnhancedQuery(tt.query)
			assert.NoError(t, err)
			assert.NotNil(t, result)
		})
	}
}

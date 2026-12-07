package parser

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func run(input string, t *testing.T) {
	qry, _ := ParseQuery(input)
	assert.NotEqual(t, qry.TableName, "")
}

func TestParseSelect1(t *testing.T) {
	run("SELECT 1 from xundas", t)
}

func TestParseSelect2(t *testing.T) {
	run("SELECT 1 FROM x WHERE y IN ('a', 'b', 'c') AND o = 2", t)
}

func TestParseCreateTable(t *testing.T) {
	run("CREATE TABLE types (a float(2), b float(49), c NUMERIC(2, 3), d character(4), e char(5), f varchar(6), g character varying(7)) shard set(a, b)", t)
}

func TestRemoveShardSetFromAllQueries(t *testing.T) {
	tests := []struct {
		name               string
		input              string
		shouldContainShard bool
	}{
		{
			name:               "CREATE TABLE with SHARD SET",
			input:              "CREATE TABLE users (id INT, name TEXT) SHARD SET (id)",
			shouldContainShard: false,
		},
		{
			name:               "CREATE TABLE with SHARD SET lowercase",
			input:              "create table products (id int, name text) shard set (id, name)",
			shouldContainShard: false,
		},
		{
			name:               "CREATE TABLE with SHARD SET and semicolon",
			input:              "CREATE TABLE orders (id INT, user_id INT) SHARD SET (user_id);",
			shouldContainShard: false,
		},
		{
			name:               "SELECT should not have SHARD SET",
			input:              "SELECT * FROM users",
			shouldContainShard: false,
		},
		{
			name:               "INSERT should not have SHARD SET",
			input:              "INSERT INTO users (name) VALUES ('test')",
			shouldContainShard: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry, err := ParseQuery(tt.input)
			assert.NoError(t, err)

			// Check that SHARD SET is not present in the QueryString (case-insensitive)
			lowerQuery := strings.ToLower(qry.QueryString)
			hasShardSet := strings.Contains(lowerQuery, "shard") && strings.Contains(lowerQuery, "set")

			if tt.shouldContainShard {
				assert.True(t, hasShardSet, "QueryString should contain SHARD SET")
			} else {
				assert.False(t, hasShardSet, "QueryString should NOT contain SHARD SET, got: %s", qry.QueryString)
			}

			// Verify essential keywords are still present
			if strings.Contains(strings.ToLower(tt.input), "create table") {
				assert.Contains(t, lowerQuery, "create", "Should contain CREATE keyword")
				assert.Contains(t, lowerQuery, "table", "Should contain TABLE keyword")
			}
		})
	}
}

package parser

import (
	"testing"
)

func TestParseSimpleSelect(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantOp    Operation
		wantTable string
		wantErr   bool
	}{
		{
			name:      "simple select",
			query:     "SELECT * FROM users",
			wantOp:    Select,
			wantTable: "users",
			wantErr:   false,
		},
		{
			name:      "select with where",
			query:     "SELECT id, name FROM users WHERE id = 1",
			wantOp:    Select,
			wantTable: "users",
			wantErr:   false,
		},
		{
			name:      "select with join",
			query:     "SELECT u.id, o.total FROM users u JOIN orders o ON u.id = o.user_id",
			wantOp:    Select,
			wantTable: "users",
			wantErr:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry, err := ParseQuery(tt.query)

			if (err != nil) != tt.wantErr {
				t.Errorf("ParseQuery() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if err == nil {
				if qry.Operation != tt.wantOp {
					t.Errorf("ParseQuery() operation = %v, want %v", qry.Operation, tt.wantOp)
				}
				if qry.TableName != tt.wantTable {
					t.Errorf("ParseQuery() table = %v, want %v", qry.TableName, tt.wantTable)
				}
			}
		})
	}
}

func TestParseInsert(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantOp    Operation
		wantTable string
	}{
		{
			name:      "simple insert",
			query:     "INSERT INTO users (id, name) VALUES (1, 'John')",
			wantOp:    Insert,
			wantTable: "users",
		},
		{
			name:      "insert with multiple values",
			query:     "INSERT INTO users (id, name) VALUES (1, 'John'), (2, 'Jane')",
			wantOp:    Insert,
			wantTable: "users",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry, err := ParseQuery(tt.query)
			if err != nil {
				t.Errorf("ParseQuery() error = %v", err)
				return
			}

			if qry.Operation != tt.wantOp {
				t.Errorf("ParseQuery() operation = %v, want %v", qry.Operation, tt.wantOp)
			}
			if qry.TableName != tt.wantTable {
				t.Errorf("ParseQuery() table = %v, want %v", qry.TableName, tt.wantTable)
			}
		})
	}
}

func TestParseUpdate(t *testing.T) {
	query := "UPDATE users SET name = 'John' WHERE id = 1"
	qry, err := ParseQuery(query)

	if err != nil {
		t.Errorf("ParseQuery() error = %v", err)
		return
	}

	if qry.Operation != Update {
		t.Errorf("ParseQuery() operation = %v, want %v", qry.Operation, Update)
	}
	if qry.TableName != "users" {
		t.Errorf("ParseQuery() table = %v, want %v", qry.TableName, "users")
	}
}

func TestParseDelete(t *testing.T) {
	query := "DELETE FROM users WHERE id = 1"
	qry, err := ParseQuery(query)

	if err != nil {
		t.Errorf("ParseQuery() error = %v", err)
		return
	}

	if qry.Operation != Delete {
		t.Errorf("ParseQuery() operation = %v, want %v", qry.Operation, Delete)
	}
	if qry.TableName != "users" {
		t.Errorf("ParseQuery() table = %v, want %v", qry.TableName, "users")
	}
}

func TestParseDDL(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		wantOp    Operation
		wantTable string
		wantDDL   bool
	}{
		{
			name:      "create table",
			query:     "CREATE TABLE users (id INT PRIMARY KEY, name VARCHAR(100))",
			wantOp:    CreateTable,
			wantTable: "users",
			wantDDL:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			qry, err := ParseQuery(tt.query)
			if err != nil {
				t.Errorf("ParseQuery() error = %v", err)
				return
			}

			if qry.Operation != tt.wantOp {
				t.Errorf("ParseQuery() operation = %v, want %v", qry.Operation, tt.wantOp)
			}
			if qry.TableName != tt.wantTable {
				t.Errorf("ParseQuery() table = %v, want %v", qry.TableName, tt.wantTable)
			}
			if qry.DDLOperation != tt.wantDDL {
				t.Errorf("ParseQuery() DDL = %v, want %v", qry.DDLOperation, tt.wantDDL)
			}
		})
	}
}

func TestParseWithConditions(t *testing.T) {
	query := "SELECT * FROM users WHERE id = 1 AND status = 'active'"
	qry, err := ParseQuery(query)

	if err != nil {
		t.Errorf("ParseQuery() error = %v", err)
		return
	}

	if qry.TableName != "users" {
		t.Errorf("ParseQuery() table = %v, want users", qry.TableName)
	}

	// Check that conditions are parsed
	if len(qry.Conditions) == 0 {
		t.Error("ParseQuery() expected conditions, got none")
	}
}

func BenchmarkParseSimpleSelect(b *testing.B) {
	query := "SELECT * FROM users WHERE id = 1"
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		ParseQuery(query)
	}
}

func BenchmarkParseComplexSelect(b *testing.B) {
	query := "SELECT u.id, u.name, o.total FROM users u JOIN orders o ON u.id = o.user_id WHERE u.status = 'active' AND o.total > 100 ORDER BY o.total DESC LIMIT 10"
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		ParseQuery(query)
	}
}

func BenchmarkParseEnhancedQuery(b *testing.B) {
	query := "SELECT u.id, COUNT(o.id) FROM users u LEFT JOIN orders o ON u.id = o.user_id GROUP BY u.id HAVING COUNT(o.id) > 5"
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		ParseEnhancedQuery(query)
	}
}

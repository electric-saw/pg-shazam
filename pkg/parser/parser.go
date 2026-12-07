package parser

type Operation int8

const (
	Select Operation = iota
	Insert
	Update
	Delete
	CreateTable
	Set
)

// String returns the string representation of the Operation
func (op Operation) String() string {
	switch op {
	case Select:
		return "SELECT"
	case Insert:
		return "INSERT"
	case Update:
		return "UPDATE"
	case Delete:
		return "DELETE"
	case CreateTable:
		return "CREATE"
	case Set:
		return "SET"
	default:
		return "UNKNOWN"
	}
}

type Condition struct {
	Field string
	Value string
}

type Query struct {
	Operation    Operation
	TableName    string
	Conditions   []Condition
	Shards       []string
	DDLOperation bool
	QueryString  string
}

func ParseQuery(query string) (*Query, error) {
	// Use enhanced parser (lexer-based parsing)
	enhancedQuery, err := ParseEnhancedQuery(query)
	if err != nil {
		return nil, err
	}

	// Convert enhanced query to Query format
	legacyQuery := &Query{
		Operation:    enhancedQuery.Operation,
		TableName:    enhancedQuery.TableName,
		Conditions:   enhancedQuery.GetConditionsForSharding(),
		Shards:       enhancedQuery.GetShardColumns(),
		DDLOperation: enhancedQuery.DDLOperation,
		QueryString:  enhancedQuery.QueryString,
	}

	// Always strip SHARD SET clause (it's pg-shazam-specific, never valid PostgreSQL syntax)
	// This is a defensive measure to ensure SHARD SET never reaches PostgreSQL
	legacyQuery.QueryString = removeShardInQuery(query)

	return legacyQuery, nil
}


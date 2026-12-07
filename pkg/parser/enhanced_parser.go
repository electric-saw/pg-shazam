package parser

import (
	"fmt"
	"regexp"
	"strings"
)

// EnhancedQuery represents a more detailed parsed SQL query
type EnhancedQuery struct {
	Operation     Operation
	TableName     string
	Columns       []string
	Conditions    []EnhancedCondition
	JoinClauses   []JoinClause
	OrderBy       []OrderByClause
	GroupBy       []string
	Having        []EnhancedCondition
	Limit         int
	Offset        int
	Shards        []string
	DDLOperation  bool
	QueryString   string
	Subqueries    []*EnhancedQuery
	IsTransaction bool
}

// EnhancedCondition represents a more complex condition with operators
type EnhancedCondition struct {
	Field    string
	Operator string // =, !=, <, >, <=, >=, IN, NOT IN, LIKE, NOT LIKE, IS NULL, IS NOT NULL
	Value    interface{}
	Values   []interface{} // for IN operator
	Logical  string        // AND, OR
}

// JoinClause represents a JOIN operation
type JoinClause struct {
	Type      string // INNER, LEFT, RIGHT, FULL OUTER
	Table     string
	Condition string
}

// OrderByClause represents ORDER BY clause
type OrderByClause struct {
	Column    string
	Direction string // ASC, DESC
}

// EnhancedParser provides advanced SQL parsing capabilities
type EnhancedParser struct {
	query         string
	normalizedStr string
	tokens        []string
	position      int
}

// NewEnhancedParser creates a new enhanced parser instance
func NewEnhancedParser(query string) *EnhancedParser {
	return &EnhancedParser{
		query:         query,
		normalizedStr: normalizeQuery(query),
		tokens:        tokenizeQuery(query),
		position:      0,
	}
}

// ParseEnhancedQuery parses a SQL query into an EnhancedQuery structure
func ParseEnhancedQuery(query string) (*EnhancedQuery, error) {
	parser := NewEnhancedParser(query)
	return parser.parse()
}

func (p *EnhancedParser) parse() (*EnhancedQuery, error) {
	eq := &EnhancedQuery{
		QueryString: p.query,
	}

	// Detect transaction statements
	if p.isTransactionStatement() {
		eq.IsTransaction = true
		return eq, nil
	}

	// Parse operation
	op, isDDL := p.parseOperation()
	eq.Operation = op
	eq.DDLOperation = isDDL

	// Parse based on operation type
	switch op {
	case Select:
		if isDDL {
			return p.parseDDL(eq)
		}
		return p.parseSelect(eq)
	case Insert:
		return p.parseInsert(eq)
	case Update:
		return p.parseUpdate(eq)
	case Delete:
		return p.parseDelete(eq)
	case CreateTable:
		return p.parseCreateTable(eq)
	case Set:
		return p.parseSet(eq)
	default:
		if isDDL {
			return p.parseDDL(eq)
		}
	}

	return eq, nil
}

func (p *EnhancedParser) parseOperation() (Operation, bool) {
	lowerQuery := strings.ToLower(p.normalizedStr)
	isDDL := false

	switch {
	case strings.HasPrefix(lowerQuery, "select"):
		return Select, false
	case strings.HasPrefix(lowerQuery, "insert into"), strings.HasPrefix(lowerQuery, "insert"):
		return Insert, false
	case strings.HasPrefix(lowerQuery, "update"):
		return Update, false
	case strings.HasPrefix(lowerQuery, "delete from"), strings.HasPrefix(lowerQuery, "delete"):
		return Delete, false
	case strings.HasPrefix(lowerQuery, "create table"):
		return CreateTable, true
	case strings.HasPrefix(lowerQuery, "create"):
		isDDL = true
	case strings.HasPrefix(lowerQuery, "drop"):
		isDDL = true
	case strings.HasPrefix(lowerQuery, "alter"):
		isDDL = true
	case strings.HasPrefix(lowerQuery, "truncate"):
		isDDL = true
	case strings.HasPrefix(lowerQuery, "set"):
		return Set, false
	}

	return Select, isDDL
}

func (p *EnhancedParser) parseSelect(eq *EnhancedQuery) (*EnhancedQuery, error) {
	// Parse SELECT columns
	eq.Columns = p.parseSelectColumns()

	// Parse FROM table
	tableName, err := p.parseFromClause()
	if err != nil {
		return nil, err
	}
	eq.TableName = tableName

	// Parse JOIN clauses
	eq.JoinClauses = p.parseJoinClauses()

	// Parse WHERE conditions
	eq.Conditions = p.parseWhereClause()

	// Parse GROUP BY
	eq.GroupBy = p.parseGroupBy()

	// Parse HAVING
	eq.Having = p.parseHaving()

	// Parse ORDER BY
	eq.OrderBy = p.parseOrderBy()

	// Parse LIMIT and OFFSET
	eq.Limit, eq.Offset = p.parseLimitOffset()

	// Parse subqueries
	eq.Subqueries = p.parseSubqueries()

	return eq, nil
}

func (p *EnhancedParser) parseInsert(eq *EnhancedQuery) (*EnhancedQuery, error) {
	// Parse table name
	tableName, err := p.parseTableNameAfterKeyword("into")
	if err != nil {
		return nil, err
	}
	eq.TableName = tableName

	// Parse columns and values
	eq.Columns, eq.Conditions = p.parseInsertColumnsAndValues()

	return eq, nil
}

func (p *EnhancedParser) parseUpdate(eq *EnhancedQuery) (*EnhancedQuery, error) {
	// Parse table name
	tableName, err := p.parseTableNameAfterKeyword("update")
	if err != nil {
		return nil, err
	}
	eq.TableName = tableName

	// Parse SET conditions
	eq.Conditions = p.parseSetClause()

	// Parse WHERE conditions
	whereConditions := p.parseWhereClause()
	eq.Conditions = append(eq.Conditions, whereConditions...)

	return eq, nil
}

func (p *EnhancedParser) parseDelete(eq *EnhancedQuery) (*EnhancedQuery, error) {
	// Parse table name
	tableName, err := p.parseTableNameAfterKeyword("from")
	if err != nil {
		return nil, err
	}
	eq.TableName = tableName

	// Parse WHERE conditions
	eq.Conditions = p.parseWhereClause()

	return eq, nil
}

func (p *EnhancedParser) parseCreateTable(eq *EnhancedQuery) (*EnhancedQuery, error) {
	// Parse table name
	tableName, err := p.parseTableNameAfterKeyword("table")
	if err != nil {
		return nil, err
	}
	eq.TableName = tableName

	// Parse shard columns
	eq.Shards = p.parseShardSet()

	return eq, nil
}

func (p *EnhancedParser) parseSet(eq *EnhancedQuery) (*EnhancedQuery, error) {
	// For SET statements, we don't need complex parsing
	return eq, nil
}

func (p *EnhancedParser) parseDDL(eq *EnhancedQuery) (*EnhancedQuery, error) {
	// Basic DDL parsing - extract table name if possible
	if tableName := p.extractTableNameFromDDL(); tableName != "" {
		eq.TableName = tableName
	}
	return eq, nil
}

// Helper methods

func (p *EnhancedParser) parseSelectColumns() []string {
	re := regexp.MustCompile("(?i)select\\s+(.*?)\\s+from")
	matches := re.FindStringSubmatch(p.normalizedStr)
	if len(matches) > 1 {
		columnsStr := strings.TrimSpace(matches[1])
		if columnsStr == "*" {
			return []string{"*"}
		}
		columns := strings.Split(columnsStr, ",")
		for i, col := range columns {
			columns[i] = strings.TrimSpace(col)
		}
		return columns
	}
	return []string{}
}

func (p *EnhancedParser) parseFromClause() (string, error) {
	re := regexp.MustCompile("(?i)from\\s+([a-zA-Z_][a-zA-Z0-9_]*(?:\\.[a-zA-Z_][a-zA-Z0-9_]*)?)")
	matches := re.FindStringSubmatch(p.normalizedStr)
	if len(matches) > 1 {
		return strings.TrimSpace(matches[1]), nil
	}
	return "", fmt.Errorf("table name not found")
}

func (p *EnhancedParser) parseTableNameAfterKeyword(keyword string) (string, error) {
	pattern := fmt.Sprintf(`(?i)%s\s+([a-zA-Z_][a-zA-Z0-9_]*(?:\.[a-zA-Z_][a-zA-Z0-9_]*)?)`, keyword)
	re := regexp.MustCompile(pattern)
	matches := re.FindStringSubmatch(p.normalizedStr)
	if len(matches) > 1 {
		return strings.TrimSpace(matches[1]), nil
	}
	// Try simpler pattern
	pattern2 := fmt.Sprintf(`(?i)%s\s+(\w+)`, keyword)
	re2 := regexp.MustCompile(pattern2)
	matches2 := re2.FindStringSubmatch(p.normalizedStr)
	if len(matches2) > 1 {
		return strings.TrimSpace(matches2[1]), nil
	}
	return "", fmt.Errorf("table name not found after %s", keyword)
}

func (p *EnhancedParser) parseWhereClause() []EnhancedCondition {
	re := regexp.MustCompile("(?i)where\\s+(.*?)(?:\\s+(?:group\\s+by|order\\s+by|limit)|$)")
	matches := re.FindStringSubmatch(p.normalizedStr)
	if len(matches) > 1 {
		whereClause := strings.TrimSpace(matches[1])
		return p.parseConditions(whereClause)
	}
	return nil
}

func (p *EnhancedParser) parseConditions(conditionsStr string) []EnhancedCondition {
	var conditions []EnhancedCondition

	// Split by AND/OR while preserving the logical operators
	parts := regexp.MustCompile("(?i)\\s+(and|or)\\s+").Split(conditionsStr, -1)
	logicalOps := regexp.MustCompile("(?i)\\s+(and|or)\\s+").FindAllString(conditionsStr, -1)

	for i, part := range parts {
		condition := p.parseCondition(strings.TrimSpace(part))
		// The logical operator between part[i] and part[i+1] belongs to part[i+1]
		if i > 0 && i-1 < len(logicalOps) {
			condition.Logical = strings.ToUpper(strings.TrimSpace(logicalOps[i-1]))
		}
		conditions = append(conditions, condition)
	}

	if len(conditions) == 0 {
		return nil
	}
	return conditions
}

func (p *EnhancedParser) parseCondition(conditionStr string) EnhancedCondition {
	condition := EnhancedCondition{}

	// Handle different operators in order of specificity
	operators := []string{" IS NOT NULL", " IS NULL", " NOT IN ", " NOT LIKE ", "!=", "<=", ">=", " IN ", " LIKE ", "=", "<", ">"}

	for _, op := range operators {
		opPattern := regexp.QuoteMeta(strings.TrimSpace(op))
		if strings.TrimSpace(op) != op {
			opPattern = "\\s+" + opPattern + "\\s+"
		}
		re := regexp.MustCompile("(?i)" + opPattern)
		if re.MatchString(conditionStr) {
			parts := re.Split(conditionStr, 2)
			if len(parts) == 2 {
				condition.Field = strings.TrimSpace(parts[0])
				condition.Operator = op

				if strings.Contains(strings.ToUpper(op), "IN") {
					// Handle IN operator with multiple values
					valueStr := strings.TrimSpace(parts[1])
					valueStr = strings.Trim(valueStr, "()")
					values := strings.Split(valueStr, ",")
					for _, val := range values {
						condition.Values = append(condition.Values, strings.Trim(strings.TrimSpace(val), "'\""))
					}
				} else if !strings.Contains(strings.ToUpper(op), "NULL") {
					condition.Value = strings.Trim(strings.TrimSpace(parts[1]), "'\"")
				}
				break
			}
		}
	}

	return condition
}

func (p *EnhancedParser) parseJoinClauses() []JoinClause {
	var joins []JoinClause
	// Find every JOIN ... ON ... clause in the query. We scan left to right,
	// splitting at each subsequent JOIN keyword so adjacent joins don't bleed
	// into one another's ON condition.
	re := regexp.MustCompile("(?i)(inner|left|right|full\\s+outer)?\\s*join\\s+([a-zA-Z_][a-zA-Z0-9_]*(?:\\s+[a-zA-Z_][a-zA-Z0-9_]*)?)\\s+on\\s+")
	joinLocs := re.FindAllStringIndex(p.normalizedStr, -1)
	for i, loc := range joinLocs {
		// The ON condition runs from end of this match up to the next JOIN (or end).
		condStart := loc[1]
		condEnd := len(p.normalizedStr)
		if i+1 < len(joinLocs) {
			condEnd = joinLocs[i+1][0]
		}
		condStr := strings.TrimSpace(p.normalizedStr[condStart:condEnd])

		// Match text: "inner join" or "join" etc.
		matchText := p.normalizedStr[loc[0]:loc[1]]
		parts := strings.Fields(strings.ToUpper(matchText))
		joinType := "INNER JOIN"
		if len(parts) >= 2 && (parts[0] == "INNER" || parts[0] == "LEFT" || parts[0] == "RIGHT" || parts[0] == "FULL") {
			if parts[0] == "FULL" && len(parts) >= 3 && parts[1] == "OUTER" {
				joinType = "FULL OUTER JOIN"
			} else {
				joinType = parts[0] + " JOIN"
			}
		}

		// Table name is the first token after the JOIN keyword(s).
		tableMatch := regexp.MustCompile("(?i)join\\s+([a-zA-Z_][a-zA-Z0-9_]*)").FindStringSubmatch(matchText)
		tableName := ""
		if len(tableMatch) > 1 {
			tableName = tableMatch[1]
		}

		joins = append(joins, JoinClause{
			Type:      joinType,
			Table:     tableName,
			Condition: condStr,
		})
	}

	return joins
}

func (p *EnhancedParser) parseOrderBy() []OrderByClause {
	var orderBy []OrderByClause
	re := regexp.MustCompile("(?i)order\\s+by\\s+(.*?)(?:\\s+limit|$)")
	matches := re.FindStringSubmatch(p.normalizedStr)

	if len(matches) > 1 {
		orderByStr := strings.TrimSpace(matches[1])
		columns := strings.Split(orderByStr, ",")

		for _, col := range columns {
			col = strings.TrimSpace(col)
			parts := strings.Fields(col)
			if len(parts) >= 1 {
				orderClause := OrderByClause{
					Column:    parts[0],
					Direction: "ASC", // default
				}
				if len(parts) > 1 && strings.ToUpper(parts[1]) == "DESC" {
					orderClause.Direction = "DESC"
				}
				orderBy = append(orderBy, orderClause)
			}
		}
	}

	if len(orderBy) == 0 {
		return nil
	}
	return orderBy
}

func (p *EnhancedParser) parseGroupBy() []string {
	re := regexp.MustCompile("(?i)group\\s+by\\s+(.*?)(?:\\s+(?:having|order|limit|$))")
	matches := re.FindStringSubmatch(p.normalizedStr)

	if len(matches) > 1 {
		groupByStr := strings.TrimSpace(matches[1])
		columns := strings.Split(groupByStr, ",")
		for i, col := range columns {
			columns[i] = strings.TrimSpace(col)
		}
		return columns
	}

	return nil
}

func (p *EnhancedParser) parseHaving() []EnhancedCondition {
	re := regexp.MustCompile("(?i)having\\s+(.*?)(?:\\s+(?:order\\s+by|limit)|$)")
	matches := re.FindStringSubmatch(p.normalizedStr)
	if len(matches) > 1 {
		havingClause := strings.TrimSpace(matches[1])
		return p.parseConditions(havingClause)
	}
	return []EnhancedCondition{}
}

func (p *EnhancedParser) parseLimitOffset() (int, int) {
	limit := 0
	offset := 0

	// Parse LIMIT
	limitRe := regexp.MustCompile("(?i)limit\\s+(\\d+)")
	limitMatches := limitRe.FindStringSubmatch(p.normalizedStr)
	if len(limitMatches) > 1 {
		fmt.Sscanf(limitMatches[1], "%d", &limit)
	}

	// Parse OFFSET
	offsetRe := regexp.MustCompile("(?i)offset\\s+(\\d+)")
	offsetMatches := offsetRe.FindStringSubmatch(p.normalizedStr)
	if len(offsetMatches) > 1 {
		fmt.Sscanf(offsetMatches[1], "%d", &offset)
	}

	return limit, offset
}

func (p *EnhancedParser) parseSubqueries() []*EnhancedQuery {
	// Simple subquery detection - this could be enhanced further
	var subqueries []*EnhancedQuery
	re := regexp.MustCompile("\\((select\\s+.*?)\\)")
	matches := re.FindAllStringSubmatch(strings.ToLower(p.query), -1)

	for _, match := range matches {
		if len(match) > 1 {
			subquery, err := ParseEnhancedQuery(match[1])
			if err == nil {
				subqueries = append(subqueries, subquery)
			}
		}
	}

	return subqueries
}

func (p *EnhancedParser) parseInsertColumnsAndValues() ([]string, []EnhancedCondition) {
	var columns []string
	var conditions []EnhancedCondition

	// Parse column names
	colRe := regexp.MustCompile("(?i)insert\\s+into\\s+[a-zA-Z_][a-zA-Z0-9_]*\\s*\\((.*?)\\)\\s*values")
	colMatches := colRe.FindStringSubmatch(p.normalizedStr)
	if len(colMatches) > 1 {
		colStr := strings.TrimSpace(colMatches[1])
		columns = strings.Split(colStr, ",")
		for i, col := range columns {
			columns[i] = strings.TrimSpace(col)
		}
	}

	// Parse values
	valRe := regexp.MustCompile("(?i)values\\s*\\((.*?)\\)")
	valMatches := valRe.FindStringSubmatch(p.normalizedStr)
	if len(valMatches) > 1 {
		valStr := strings.TrimSpace(valMatches[1])
		values := strings.Split(valStr, ",")

		for i, val := range values {
			if i < len(columns) {
				condition := EnhancedCondition{
					Field:    columns[i],
					Operator: "=",
					Value:    strings.Trim(strings.TrimSpace(val), "'\""),
				}
				conditions = append(conditions, condition)
			}
		}
	}

	return columns, conditions
}

func (p *EnhancedParser) parseSetClause() []EnhancedCondition {
	var conditions []EnhancedCondition
	re := regexp.MustCompile("(?i)set\\s+(.*?)(?:\\s+where|$)")
	matches := re.FindStringSubmatch(p.normalizedStr)

	if len(matches) > 1 {
		setClause := strings.TrimSpace(matches[1])
		assignments := strings.Split(setClause, ",")

		for _, assignment := range assignments {
			if strings.Contains(assignment, "=") {
				parts := strings.Split(assignment, "=")
				if len(parts) == 2 {
					condition := EnhancedCondition{
						Field:    strings.TrimSpace(parts[0]),
						Operator: "=",
						Value:    strings.Trim(strings.TrimSpace(parts[1]), "'\""),
					}
					conditions = append(conditions, condition)
				}
			}
		}
	}

	return conditions
}

func (p *EnhancedParser) parseShardSet() []string {
	re := regexp.MustCompile("(?i)shard\\s+set\\s*\\((.*?)\\)")
	matches := re.FindStringSubmatch(p.normalizedStr)
	if len(matches) > 1 {
		shardStr := strings.TrimSpace(matches[1])
		shards := strings.Split(shardStr, ",")
		for i, shard := range shards {
			shards[i] = strings.TrimSpace(shard)
		}
		return shards
	}
	return nil
}

func (p *EnhancedParser) extractTableNameFromDDL() string {
	// Try to extract table name from various DDL statements
	patterns := []string{
		"(?i)(?:drop|alter)\\s+table\\s+([a-zA-Z_][a-zA-Z0-9_.]*)",
		"(?i)truncate\\s+(?:table\\s+)?([a-zA-Z_][a-zA-Z0-9_.]*)",
		"(?i)create\\s+(?:unique\\s+)?index\\s+.*?\\s+on\\s+([a-zA-Z_][a-zA-Z0-9_.]*)",
	}

	for _, pattern := range patterns {
		re := regexp.MustCompile(pattern)
		matches := re.FindStringSubmatch(p.normalizedStr)
		if len(matches) > 1 {
			return strings.TrimSpace(matches[1])
		}
	}

	return ""
}

func (p *EnhancedParser) isTransactionStatement() bool {
	lowerQuery := strings.ToLower(strings.TrimSpace(p.normalizedStr))
	txStatements := []string{"begin", "commit", "rollback", "start transaction"}

	for _, stmt := range txStatements {
		if strings.HasPrefix(lowerQuery, stmt) {
			return true
		}
	}

	return false
}

// Utility functions

func normalizeQuery(query string) string {
	// Remove extra whitespace and normalize
	re := regexp.MustCompile("\\s+")
	normalized := re.ReplaceAllString(strings.TrimSpace(query), " ")
	return normalized
}

func tokenizeQuery(query string) []string {
	// Simple tokenization - could be enhanced
	re := regexp.MustCompile("\\w+|[^\\w\\s]")
	return re.FindAllString(query, -1)
}

// GetShardColumns extracts shard columns for backward compatibility
func (eq *EnhancedQuery) GetShardColumns() []string {
	return eq.Shards
}

// GetConditionsForSharding returns conditions that can be used for sharding
func (eq *EnhancedQuery) GetConditionsForSharding() []Condition {
	var conditions []Condition
	for _, cond := range eq.Conditions {
		// Accept any condition with a value (for shard key matching)
		// Operators: =, IN, etc. can all be used for routing
		if cond.Value != nil {
			conditions = append(conditions, Condition{
				Field: cond.Field,
				Value: fmt.Sprintf("%v", cond.Value),
			})
		} else if len(cond.Values) > 0 {
			// For IN operator, use first value for routing
			conditions = append(conditions, Condition{
				Field: cond.Field,
				Value: fmt.Sprintf("%v", cond.Values[0]),
			})
		}
	}
	return conditions
}

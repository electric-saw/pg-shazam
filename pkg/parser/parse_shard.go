package parser

import (
	"strings"

	"github.com/electric-saw/pg-shazam/pkg/parser/lexer"
)

func getColumnsShard(query string) []string {
	columns := betweenStrings(query, "shard set(", ")")
	var result []string
	for _, column := range strings.Split(columns, ",") {
		result = append(result, strings.TrimSpace(column))
	}
	return result
}

// betweenStrings extracts text between two strings
func betweenStrings(value string, a string, b string) string {
	posFirst := strings.Index(value, a)
	if posFirst == -1 {
		return ""
	}
	posLast := strings.Index(value[posFirst:], b)
	if posLast == -1 {
		return ""
	}
	posFirstAdjusted := posFirst + len(a)
	posLastAdjusted := posFirst + posLast

	return value[posFirstAdjusted:posLastAdjusted]
}

// removeShardInQuery strips the SHARD SET clause from a SQL query using lexer tokens
func removeShardInQuery(query string) string {
	// Tokenize the query using the lexer
	tokens, err := lexer.Lex(query)
	if err != nil {
		// If lexing fails, return original query (fallback)
		return query
	}

	var result []string
	skipUntilCloseParen := false
	foundShardSet := false

	for i := 0; i < len(tokens); i++ {
		token := tokens[i]

		// Check for "SHARD" keyword (can be either Keyword or Identifier, case-insensitive)
		if !skipUntilCloseParen &&
			(token.Kind == lexer.KindKeyword || token.Kind == lexer.KindIdentifier) &&
			strings.ToLower(token.Value) == "shard" {
			// Check if next token is "SET"
			if i+1 < len(tokens) &&
				(tokens[i+1].Kind == lexer.KindKeyword || tokens[i+1].Kind == lexer.KindIdentifier) &&
				strings.ToLower(tokens[i+1].Value) == "set" {
				// Found "SHARD SET", skip until we find the closing parenthesis
				skipUntilCloseParen = true
				foundShardSet = true
				continue
			}
		}

		if skipUntilCloseParen {
			// Skip tokens until we find the closing parenthesis
			if token.Kind == lexer.KindSymbol && token.Value == ")" {
				skipUntilCloseParen = false
			}
			continue
		}

		// Add token to result
		result = append(result, token.Value)
	}

	// If no SHARD SET found, return original query
	if !foundShardSet {
		return query
	}

	// Join tokens back together
	cleaned := strings.Join(result, " ")

	// Clean up extra spaces
	cleaned = strings.TrimSpace(cleaned)
	// Replace multiple spaces with single space
	for strings.Contains(cleaned, "  ") {
		cleaned = strings.ReplaceAll(cleaned, "  ", " ")
	}

	return cleaned
}

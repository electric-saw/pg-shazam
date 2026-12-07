package backend

import (
	"fmt"
	"strings"
)

// InitShazamCatalog creates the shard-definition catalog on every primary.
// It fails when any cluster cannot serve the DDL, so the proxy never starts
// with an inconsistent catalog state.
func InitShazamCatalog(shazam *Shazam) error {
	if errs := shazam.RunAllPrimaryHosts(createTableShazamShardDefinition()); len(errs) > 0 {
		return fmt.Errorf("failed to create _shazam_shard_definition on all primaries: %v", errs)
	}
	return nil
}

func InsertCatalogShardDefinition(shazam *Shazam, tableName string, columns []string) []error {
	for _, column := range columns {
		errs := shazam.RunAllPrimaryHosts(fmt.Sprintf("INSERT INTO _shazam_shard_definition (table_name, column_name) VALUES('%s', '%s');",
			escapeSQLLiteral(tableName), escapeSQLLiteral(column)))

		if len(errs) > 0 {
			return errs
		}
	}

	return nil
}

// escapeSQLLiteral doubles single quotes so identifiers cannot break out
// of the quoted literal (DDL names come from client SQL).
func escapeSQLLiteral(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func createTableShazamShardDefinition() string {
	return `
		CREATE TABLE IF NOT EXISTS _shazam_shard_definition (
			table_name text,
			column_name text,
			PRIMARY KEY (table_name, column_name)
		);
	`
}
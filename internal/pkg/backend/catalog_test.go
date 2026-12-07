package backend

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEscapeSQLLiteral(t *testing.T) {
	assert.Equal(t, "plain", escapeSQLLiteral("plain"))
	assert.Equal(t, "o''brien", escapeSQLLiteral("o'brien"))
	assert.Equal(t, "a''b''c", escapeSQLLiteral("a'b'c"))
}
package ast

import "github.com/electric-saw/pg-shazam/pkg/parser/lexer"

type AstKind uint

const (
	KindUnknown AstKind = iota
	AlterKind
	CreateKind
	DeleteKind
	InsertKind
	SelectKind
	UpdateKind
)

type Statement struct {
	Kind   AstKind
	Alter  *AlterStatement
	Create *CreateStatement
	Delete *DeleteStatement
	Insert *InsertStatement
	Select *SelectStatement
	Update *UpdateStatement
}

type InsertStatement struct {
	table  lexer.Token
	values *[]*expression
}

type UpdateStatement struct {
	table  lexer.Token
	values *[]*expression
}

type AlterStatement struct {
	table  lexer.Token
	values *[]*expression
}

type SelectStatement struct {
	values *[]*expression
}

type CreateStatement struct {
	table  lexer.Token
	values *[]*expression
}

type DeleteStatement struct {
	table  lexer.Token
	where  *[]*expression
}

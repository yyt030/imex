// Package sqlfuzz parses a MyBatis mapper XML, generates random statements
// from its dynamic-SQL skeleton, runs each generated statement on two
// databases, and compares the two outcomes. SELECT statements are compared by
// their result sets row by row in order; INSERT/UPDATE/DELETE statements are
// executed inside a transaction that is always rolled back and compared by
// their affected-row counts (with status and timing compared for both kinds).
//
// It deliberately supports a *subset* of MyBatis dynamics: the dynamic tags
// are treated as random switches, not evaluated as OGNL expressions. The goal
// is not to reproduce what a particular Java call would produce, but to explore
// the space of SQL shapes a mapper can emit and check that two engines answer
// them identically.
package sqlfuzz

import "time"

// Node is one element in the parsed mapper tree. Children keep document order
// so text and dynamic tags interleave exactly as written.
type Node struct {
	Kind     string // "text", "if", "choose", "when", "otherwise", "foreach", "where", "set", "trim", "include", "placeholder", "substitution"
	Text     string // literal SQL text (Kind=text), or the raw expression for if/when/placeholder/substitution
	Attrs    map[string]string
	Children []*Node
}

// StatementKind is the mapper statement type. SELECT is read-only (run uses
// QueryContext and compares the result set); INSERT/UPDATE/DELETE are writes
// (run executes them inside a transaction that is always rolled back, and
// compares the affected-row count).
type StatementKind string

const (
	StmtSelect StatementKind = "select"
	StmtInsert StatementKind = "insert"
	StmtUpdate StatementKind = "update"
	StmtDelete StatementKind = "delete"
)

// IsDML reports whether the statement is a write (INSERT/UPDATE/DELETE).
func (k StatementKind) IsDML() bool {
	return k == StmtInsert || k == StmtUpdate || k == StmtDelete
}

// Statement is one <select>/<insert>/<update>/<delete> body from the mapper.
// Kind records which element it came from; SELECT keeps the historical
// result-set comparison, DML statements compare affected-row counts.
type Statement struct {
	ID   string
	Kind StatementKind
	Root *Node
	Refs map[string]*Node // <sql id="..."> fragments, keyed by id
}

// Sampler supplies concrete values for #{} placeholders and ${} substitutions.
// Columns are sampled from the source database so generated predicates match
// real data types and real values, which keeps the hit rate of valid SQL high.
type Sampler struct {
	// Columns maps a lower-cased column name to a pool of sample value strings.
	Columns map[string][]string
	// ColumnNames is the pool of real column names, used for ${} in ORDER BY
	// and similar positions where a literal value would be a syntax error.
	ColumnNames []string
	// TypeFamily maps a lower-cased column name to its refined family, derived
	// from the driver's raw DatabaseTypeName (not the coarse backend ColumnKind):
	// integer/year/decimal/float/bool/date/time/timestamp/binary/string.
	// Older snapshot files may still hold coarse words (integer/string/date/time/
	// timestamp); all of those remain valid families.
	TypeFamily map[string]string
}

// Result is the outcome of running one generated SQL on one database.
type Result struct {
	SQL     string
	Columns []string
	Rows    [][]any
	Elapsed time.Duration
	Err     error
	ErrText string
}

// RowDiff describes the first mismatching cell of a comparison.
type RowDiff struct {
	Row    int
	Col    int
	Column string
	Left   string
	Right  string
}

// CaseReport is the full record of one generated statement across both sides.
type CaseReport struct {
	Index   int
	SQL     string
	Left    Result
	Right   Result
	Same    bool
	Diff    *RowDiff
	LeftMS  float64
	RightMS float64
}

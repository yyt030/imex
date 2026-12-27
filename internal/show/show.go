// Package show prints the definition text the server holds for ONE schema
// object: SHOW CREATE DATABASE (a MySQL schema is a database), TABLE, VIEW,
// TRIGGER, PROCEDURE, FUNCTION or EVENT, and the CREATE SCHEMA reconstruction
// the other dialects need because only MySQL keeps a definition for that layer.
//
// The scope rule is the one the user set: `show` looks at a single object,
// `imex list` produces the batches. Enumeration therefore stays in `list`, and
// so does everything a batch needs — ordering, dependency handling, idempotency
// are the replay side's job, not this command's.
//
// The text is copied verbatim. information_schema is deliberately not used even
// though it looks cheaper: TRIGGERS.ACTION_STATEMENT holds only the body without
// the trigger header, ROUTINES.ROUTINE_DEFINITION loses the parameter list and
// RETURNS clause, and VIEWS.VIEW_DEFINITION is the parsed normalisation rather
// than what was typed. The only bytes this package adds are one terminating
// semicolon and one newline, folded to exactly one from whatever the server
// returned, because `imex import -f sql` reads statements that end with one.
//
// One option breaks the verbatim rule on purpose: --sql-dialect naming a grammar
// the connected engine does not speak. That path prints a rebuild from the
// catalogue (internal/ddl) instead of the server's text, and it covers a table
// only, because a rebuild is the one thing a definition statement cannot do for
// another dialect. Everything else this package says about copying still holds.
package show

import (
	"context"
	"database/sql"
	"io"
	"strings"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/ddl"
)

// Kind is one object type `show` can print.
//
// It carries the CLI vocabulary only: the SHOW statement and the result column
// that carries the definition are the engine's (Backend.ShowDefinition), because
// they are server-visible SQL and a dialect that has no such statement has to be
// able to say so. Keeping them here made this package the second place a new
// engine had to be taught, and `show` the one command the dialect layer could not
// answer for.
type Kind struct {
	// Short is the stable internal key for the kind. It is passed to the engine
	// as backend.RunOptions.ShowKind for refusals, and it labels log fields and
	// error messages. It deliberately keeps its original spelling even when the
	// CLI short name changes: the dialect refusal tables match on these values
	// (gauss refuses every non-empty kind that is not table/tab), so renaming one
	// here would silently change which objects an engine refuses. It is NOT what
	// the CLI registers as an alias — use Alias for that.
	Short string

	// Alias is the CLI short name (three or four letters) registered with Cobra.
	// An empty Alias means the kind has no short name and is reachable only by
	// its Full name. It is intentionally decoupled from Short for the reason
	// above, and both `show` and `compare` register exactly this alias.
	Alias string

	// Full is the canonical command name and the key the dialect table is looked
	// up by. `show table` (canonical) and `show tab` (alias) parse to one command.
	Full string
}

// kindOrder is the registration order, and the order the parent command lists in
// its help and in its "unknown kind" message.
var kindOrder = []Kind{
	{Short: "sch", Alias: "sche", Full: "schema"},
	{Short: "tab", Alias: "tab", Full: "table"},
	{Short: "vws", Alias: "", Full: "view"},
	{Short: "trg", Alias: "trg", Full: "trigger"},
	{Short: "evt", Alias: "evt", Full: "event"},
	{Short: "prc", Alias: "proc", Full: "procedure"},
	{Short: "fcn", Alias: "func", Full: "function"},
	{Short: "otl", Alias: "otl", Full: "outline"},
}

// SingleName reports whether the reference this kind takes is one whole name with
// no schema qualifier above it. A schema is that name: there is no layer above
// it, and a quoted PostgreSQL identifier may itself contain a dot, so SplitName
// must not be applied to it.
func (k Kind) SingleName() bool {
	return k.Full == "schema"
}

// Kinds returns the accepted kinds in help order. The slice is a copy, so a
// caller cannot change the registry through Cobra.
func Kinds() []Kind {
	out := make([]Kind, len(kindOrder))
	copy(out, kindOrder)
	return out
}

// Lookup resolves a kind by its CLI alias, its full name, or its legacy
// three-letter key. Accepting the key as well as the (possibly different) CLI
// alias keeps library callers and older spellings working; a kind with no alias
// (view) is still reachable by its full name and its Short. An empty name never
// resolves: the Alias arm is guarded so a kind without one cannot match "".
func Lookup(name string) (Kind, bool) {
	for _, k := range kindOrder {
		if name == k.Short || name == k.Full || (k.Alias != "" && name == k.Alias) {
			return k, true
		}
	}
	return Kind{}, false
}

// ShortNames returns every kind's stable internal key in help order. These are
// the engine-refusal/log keys, which need not equal the CLI aliases; use
// Aliases() for the names Cobra actually registers.
func ShortNames() []string {
	out := make([]string, len(kindOrder))
	for i, k := range kindOrder {
		out[i] = k.Short
	}
	return out
}

// Aliases returns the CLI short names that actually exist, in help order. Kinds
// without a short name (view) are omitted, so this is the exact set Cobra
// registers as aliases.
func Aliases() []string {
	out := make([]string, 0, len(kindOrder))
	for _, k := range kindOrder {
		if k.Alias != "" {
			out = append(out, k.Alias)
		}
	}
	return out
}

// FullNames returns the canonical full names in help order, for the show
// parent command's usage message now that full names are canonical there.
func FullNames() []string {
	out := make([]string, len(kindOrder))
	for i, k := range kindOrder {
		out[i] = k.Full
	}
	return out
}

// SplitName separates an optional schema qualifier from the object name.
//
// A backquoted first part decides on its own, so a quoted schema keeps the dots
// inside it (`we.ir`.`obj` splits at the second dot only) and `a.b` alone stays a
// single unqualified name. Two adjacent backquotes inside a quoted name are the
// escape for one literal backquote, so the scanner must consume them as a pair;
// reading the first backquote with a plain index() would split the name in the
// middle. Without a leading backquote the FIRST dot splits, because an unquoted
// MySQL name cannot contain one. Anything the grammar cannot read — unterminated
// backquotes, or text after a closed quoted name — is handed back whole as the
// object, so the server rejects the unknown object instead of the tool guessing
// a split point.
func SplitName(raw string) (schema, object string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if strings.HasPrefix(raw, "`") {
		first, rest, ok := scanQuoted(raw)
		switch {
		case !ok, rest != "" && !strings.HasPrefix(rest, "."):
			return "", raw
		case rest == "":
			return "", first
		default:
			return first, unquoteIdent(strings.TrimPrefix(rest, "."))
		}
	}
	if i := strings.IndexByte(raw, '.'); i >= 0 {
		return unquoteIdent(raw[:i]), unquoteIdent(raw[i+1:])
	}
	return "", unquoteIdent(raw)
}

// scanQuoted reads one backquoted identifier from the front of s and returns its
// unescaped text plus everything after the closing backquote. ok is false when the
// span never closes.
func scanQuoted(s string) (name, rest string, ok bool) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		if s[i] != '`' {
			b.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '`' {
			b.WriteByte('`')
			i++
			continue
		}
		return b.String(), s[i+1:], true
	}
	return "", "", false
}

// unquoteIdent removes a pair of surrounding backquotes and folds the doubled
// backquotes an escaped name carries.
func unquoteIdent(s string) string {
	if len(s) >= 2 && strings.HasPrefix(s, "`") && strings.HasSuffix(s, "`") {
		s = s[1 : len(s)-1]
	}
	return strings.ReplaceAll(s, "``", "`")
}

// qualify renders the object reference the SHOW statement targets. An empty
// schema leaves the name unqualified, which makes the server resolve it in the
// connection's own database. The quoting is the dialect's (Backend.QuoteIdent),
// so an engine that spells identifiers another way gets its own spelling instead
// of this package's backquotes.
func qualify(be backend.Backend, schema, object string) string {
	name := be.QuoteIdent(object)
	if schema != "" {
		name = be.QuoteIdent(schema) + "." + name
	}
	return name
}

// Run prints the definition of the single object cfg names to out. It returns
// the number of bytes written.
//
// Like `list`, the statement is recorded through common.LogInteractionSQL before
// it goes out, so a default-level log shows what was asked of the server.
//
// Two ways of printing exist. With --sql-dialect left at auto, or set to the
// grammar the connected engine writes itself, the server's own definition text
// is copied — the path every released version took. A grammar the server does
// not speak is a rebuild from the catalogue instead (internal/ddl), because no
// engine returns another dialect's DDL, and rewriting one engine's reconstructed
// text loses what the first reconstruction already lost. Both ways end in the
// same two bytes this package owns: one semicolon and one newline.
func Run(ctx context.Context, db *sql.DB, be backend.Backend, kind Kind, cfg *config.ShowConfig, out io.Writer) (int, error) {
	if ddl.Asked(string(be.Engine()), config.SQLDialect(cfg.SQLDialect)) {
		return runConverted(ctx, db, be, kind, cfg, out)
	}
	if kind.Full == "outline" {
		return runOutline(ctx, db, be, cfg, out)
	}
	query, column, hasTerminator, ok := be.ShowDefinition(kind.Full, cfg.Schema, cfg.Object)
	if !ok {
		// Unreachable through the CLI: cmd asks Refusals(CmdShow) before it dials,
		// so an engine with no definition statement never gets here. The branch is
		// for a library caller and for a future dialect whose table is still empty:
		// a refusal, not a statement with no verb.
		return 0, errors.Errorf("show %s is not supported by engine %s", kind.Full, be.Engine())
	}
	common.LogInteractionSQL(query)

	rows, err := db.QueryContext(ctx, common.TagSQL(query))
	if err != nil {
		return 0, errors.Wrap(err, "definition query failed")
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return 0, errors.Wrap(err, "failed to read definition columns")
	}
	if len(columns) < 1 {
		return 0, errors.Errorf("%s returned no definition column", query)
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, errors.Wrap(err, "definition query failed")
		}
		return 0, errors.Errorf("no %s found: %s", kind.Full, qualify(be, cfg.Schema, cfg.Object))
	}

	values := make([]sql.NullString, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		return 0, errors.Wrap(err, "failed to read definition row")
	}

	definition, ok := pickDefinition(columns, values, column)
	if !ok {
		return 0, errors.Errorf("%s returned no definition column (columns: %s)", query, strings.Join(columns, ", "))
	}

	// The server's text is copied verbatim; the only bytes this package adds are
	// one terminating semicolon and one newline, because `imex import -f sql`
	// reads statements ending with `;`. Whether the server already supplied that
	// semicolon is decided from the text itself rather than solely from the
	// dialect's hasTerminator flag: DM8 single's GET_DDL('VIEW',...) was measured
	// to end in its own `;` while the Dameng table listed view as having none,
	// which printed `;;` and made the DDL fail to replay. See normalizeDefinition.
	n, err := out.Write([]byte(normalizeDefinition(definition, hasTerminator)))
	if err != nil {
		return n, errors.Wrap(err, "failed to write definition")
	}
	if err := rows.Err(); err != nil {
		return n, errors.Wrap(err, "definition query failed")
	}
	return n, nil
}

// runConverted prints one table rebuilt from the catalogue in the grammar
// --sql-dialect named.
//
// The not-found case keeps this package's own words: an object that is not in
// the catalogue is the same fact as an object the server's definition query found
// no row for, and an operator reading `no table found: "IMEXIT"."T"` should not
// have to know which of the two paths printed it.
//
// Every other error is the rebuild's refusal, returned unchanged. Its wording is
// the contract (face ③) and belongs to internal/ddl, which is the only place that
// knows the catalogue number the refusal is about.
func runConverted(ctx context.Context, db *sql.DB, be backend.Backend, kind Kind, cfg *config.ShowConfig, out io.Writer) (int, error) {
	if reason, ok := ddl.ConvertibleKind(kind.Full); !ok {
		return 0, errors.Errorf("--sql-dialect %s cannot convert show %s: %s", cfg.SQLDialect, kind.Short, reason)
	}
	schema := cfg.Schema
	if schema == "" {
		// An unqualified reference means the connection's own schema, which is
		// what the server's definition query resolves against too. The catalogue
		// has no session to ask, so the resolution happens here and nowhere else.
		schema = cfg.Database
	}
	text, err := ddl.ConvertObject(ctx, db, string(be.Engine()), schema, cfg.Object, kind.Full, config.SQLDialect(cfg.SQLDialect))
	if err != nil {
		if errors.Is(err, ddl.ErrNotFound) {
			return 0, errors.Errorf("no %s found: %s", kind.Full, qualify(be, cfg.Schema, cfg.Object))
		}
		return 0, err
	}
	return out.Write([]byte(normalizeDefinition(text, false)))
}

// normalizeDefinition returns the exact bytes show writes for one definition:
// the server's text with exactly one terminating semicolon and one newline.
//
// hasTerminator is part of Backend.ShowDefinition's dialect contract (face ⑤)
// and stays in the signature so a reader can see the question is asked, but the
// bytes the server actually returned are the authority. A per-kind flag is
// measured against one server build and can be wrong on another: DM8 single
// returns `CREATE OR REPLACE VIEW ...;` for GET_DDL('VIEW',...), and a different
// DM8 build may just as well omit it, while Gauss's pg_get_tabledef always ends
// in `;` and MySQL's SHOW CREATE never does. Folding any trailing semicolons to
// exactly one is version-proof and keeps every engine's output replayable.
//
// Internal semicolons are untouched — a PL/SQL body ends in `END;` and a
// multi-statement definition is not this command's business — because only the
// trailing span is trimmed.
func normalizeDefinition(definition string, hasTerminator bool) string {
	trimmed := strings.TrimRight(definition, " \t\r\n")
	trimmed = strings.TrimRight(trimmed, ";")
	trimmed = strings.TrimRight(trimmed, " \t\r\n")
	return trimmed + ";\n"
}

// pickDefinition finds the definition text among one result row.
//
// The column is chosen by name, because its position differs across the six
// statements; the fallback takes the first column whose value begins with CREATE
// (case-insensitive), which every server-side definition text does. Without the
// name being registered the fallback still prints the right bytes rather than a
// session attribute, and a server that renames the column cannot silently change
// what the tool writes.
func pickDefinition(columns []string, values []sql.NullString, want string) (string, bool) {
	for i, name := range columns {
		if values[i].Valid && strings.EqualFold(name, want) {
			return values[i].String, true
		}
	}
	for i := range columns {
		if values[i].Valid && strings.HasPrefix(strings.ToUpper(values[i].String), "CREATE") {
			return values[i].String, true
		}
	}
	return "", false
}

// runOutline prints the plan hint / outline text of one named outline.
//
// Unlike the other kinds, outline definitions are not returned by a SHOW CREATE
// statement: OceanBase 4.x keeps them in oceanbase.DBA_OB_OUTLINES (OUTLINE_SQL
// is the full hinted statement, OUTLINE_CONTENT is just the hint block), 3.x
// keeps them in oceanbase.gv$outline (OUTLINE_SQL only), while GaussDB(DWS)
// keeps plan-management outlines in dbms_om.sql_outline. cmd probes SELECT
// VERSION() first so a plain MySQL server never receives OceanBase SQL.
func runOutline(ctx context.Context, db *sql.DB, be backend.Backend, cfg *config.ShowConfig, out io.Writer) (int, error) {
	query, args, err := outlineQuery(be, cfg)
	if err != nil {
		return 0, err
	}
	common.LogInteractionSQL(query, args...)

	rows, err := db.QueryContext(ctx, common.TagSQL(query), args...)
	if err != nil {
		return 0, errors.Wrap(err, "definition query failed")
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return 0, errors.Wrap(err, "failed to read definition columns")
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return 0, errors.Wrap(err, "definition query failed")
		}
		return 0, errors.Errorf("no outline found: %s", qualify(be, cfg.Schema, cfg.Object))
	}
	values := make([]sql.NullString, len(columns))
	dest := make([]any, len(columns))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		return 0, errors.Wrap(err, "failed to read definition row")
	}
	var definition string
	for i, name := range columns {
		if values[i].Valid && strings.EqualFold(name, "OUTLINE_SQL") && values[i].String != "" {
			definition = values[i].String
			break
		}
		if values[i].Valid && strings.EqualFold(name, "outline") && definition == "" {
			definition = values[i].String
		}
	}
	if definition == "" {
		for i, name := range columns {
			if values[i].Valid && strings.EqualFold(name, "OUTLINE_CONTENT") {
				definition = values[i].String
				break
			}
		}
	}
	if definition == "" {
		return 0, errors.Errorf("%s returned no outline definition", query)
	}
	return out.Write([]byte(normalizeDefinition(definition, false)))
}

// outlineQuery builds the catalog lookup for one named outline. It is kept
// separate from runOutline so the SQL dialect split can be unit-tested without
// a live server.
func outlineQuery(be backend.Backend, cfg *config.ShowConfig) (string, []any, error) {
	switch {
	case be.Engine() == backend.EngineGauss:
		return "SELECT outline FROM dbms_om.sql_outline WHERE outline_name = $1",
			[]any{cfg.Object}, nil
	case be.Engine() == backend.EngineMySQL && cfg.Flavor.IsOceanBase():
		// OB 3.x's gv$outline has no OUTLINE_CONTENT column; OUTLINE_SQL is the
		// only definition text it exposes. OB 4.x prefers OUTLINE_SQL and falls
		// back to OUTLINE_CONTENT when the outline was created by SQL_ID.
		column := "OUTLINE_SQL, OUTLINE_CONTENT"
		table := "oceanbase.DBA_OB_OUTLINES"
		if cfg.Flavor == config.FlavorOceanBase3 {
			column = "OUTLINE_SQL"
			table = "oceanbase.gv$outline"
		}
		query := "SELECT " + column + " FROM " + table + " WHERE OUTLINE_NAME = ?"
		args := []any{cfg.Object}
		if cfg.Schema != "" {
			query += " AND DATABASE_NAME = ?"
			args = append(args, cfg.Schema)
		}
		return query, args, nil
	default:
		return "", nil, errors.Errorf("show outline is not supported by engine %s", be.Engine())
	}
}

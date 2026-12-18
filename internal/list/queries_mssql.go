package list

import (
	"strings"

	"github.com/pkg/errors"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/config"
)

// This file is the SQL Server side of `imex list`. It reads sys.* catalog views
// and INFORMATION_SCHEMA, using `?` placeholders (the go-mssqldb connector's
// query-text preprocessor turns them into @pN). The column names on the right
// match the MySQL contract so one `imex list <object>` line reads the same way
// across engines. `events` is refused by the backend before it reaches here —
// SQL Server has no event scheduler.
//
// A SQL Server "database" is the unit that holds schemas, so databases and
// schemas are distinct here (unlike MySQL where they are one namespace).

// mssqlSystemSchemas are the schemas SQL Server reserves for its own objects.
const mssqlSystemSchemas = "'sys','INFORMATION_SCHEMA','dbo_cdc','cdc'"

// mssqlPatternCondition uses a single-backslash LIKE escape, like PostgreSQL:
// SQL Server's ESCAPE clause takes exactly one character, so the double-backslash
// literal the MySQL builder emits would be rejected as a two-character escape.
func mssqlPatternCondition(column, pattern string) []condition {
	if pattern == "" {
		return nil
	}
	return []condition{{clause: column + ` LIKE ? ESCAPE '\'`, args: []any{pattern}}}
}

// mssqlScopedSchema mirrors pgScopedToNamespace: --database names the connected
// database (confirmed with DB_NAME()), not a schema, and objects are scoped to
// the connection's current schema (SCHEMA_NAME(), normally dbo). Filtering the
// schema column by --database, as MySQL's single namespace permits, would match
// nothing here because a SQL Server schema is a different namespace from a
// database.
func mssqlScopedSchema(column string, cfg *config.ListConfig) []condition {
	if cfg.Database != "" {
		return []condition{
			{clause: "DB_NAME() = ?", args: []any{cfg.Database}},
			{clause: column + " = SCHEMA_NAME()"},
		}
	}
	if cfg.All {
		return nil
	}
	return []condition{{clause: column + " NOT IN (" + mssqlSystemSchemas + ")"}}
}

func buildMSSQLQuery(cfg *config.ListConfig) (string, []any, []string, error) {
	switch cfg.Object {
	case ObjectDatabases:
		return mssqlDatabases(cfg)
	case ObjectSchemas:
		return mssqlSchemas(cfg)
	case ObjectTables:
		return mssqlTables(cfg)
	case ObjectViews:
		return mssqlViews(cfg)
	case ObjectColumns:
		return mssqlColumns(cfg)
	case ObjectIndexes:
		return mssqlIndexes(cfg)
	case ObjectTriggers:
		return mssqlTriggers(cfg)
	case ObjectProcedures, ObjectFunctions, ObjectRoutines:
		return mssqlRoutines(cfg)
	default:
		return "", nil, nil, errors.Errorf("unknown object %q: expected one of %s", cfg.Object, strings.Join(objectOrder, ", "))
	}
}

func mssqlDatabases(cfg *config.ListConfig) (string, []any, []string, error) {
	var conds []condition
	if cfg.Database != "" {
		conds = append(conds, condition{clause: "name = ?", args: []any{cfg.Database}})
	}
	conds = append(conds, mssqlPatternCondition("name", cfg.Pattern)...)
	where, args := whereClause(conds)
	query := "SELECT name, state_desc FROM sys.databases" + where + " ORDER BY name"
	return query, args, []string{"database", "state"}, nil
}

func mssqlSchemas(cfg *config.ListConfig) (string, []any, []string, error) {
	var conds []condition
	if cfg.Database != "" {
		// --database confirms the connected database; it is not a schema name.
		conds = append(conds, condition{clause: "DB_NAME() = ?", args: []any{cfg.Database}})
	}
	if !cfg.All && cfg.Database == "" {
		conds = append(conds, condition{clause: "name NOT IN (" + mssqlSystemSchemas + ")"})
	}
	conds = append(conds, mssqlPatternCondition("name", cfg.Pattern)...)
	where, args := whereClause(conds)
	query := "SELECT name FROM sys.schemas" + where + " ORDER BY name"
	return query, args, []string{"schema"}, nil
}

func mssqlTables(cfg *config.ListConfig) (string, []any, []string, error) {
	conds := mssqlScopedSchema("s.name", cfg)
	conds = append(conds, condition{clause: "o.type = 'U'"})
	conds = append(conds, mssqlPatternCondition("o.name", cfg.Pattern)...)
	where, args := whereClause(conds)
	query := `SELECT s.name, o.name,
       CASE o.type WHEN 'U' THEN 'BASE TABLE' ELSE 'VIEW' END,
       COALESCE((SELECT SUM(p.rows) FROM sys.partitions p WHERE p.object_id = o.object_id AND p.index_id IN (0,1)), 0)
FROM sys.objects o JOIN sys.schemas s ON s.schema_id = o.schema_id` + where + " ORDER BY s.name, o.name"
	return query, args, []string{"database", "table", "type", "rows"}, nil
}

func mssqlViews(cfg *config.ListConfig) (string, []any, []string, error) {
	conds := mssqlScopedSchema("s.name", cfg)
	conds = append(conds, condition{clause: "o.type = 'V'"})
	conds = append(conds, mssqlPatternCondition("o.name", cfg.Pattern)...)
	where, args := whereClause(conds)
	query := `SELECT s.name, o.name
FROM sys.objects o JOIN sys.schemas s ON s.schema_id = o.schema_id` + where + " ORDER BY s.name, o.name"
	return query, args, []string{"database", "view"}, nil
}

func mssqlColumns(cfg *config.ListConfig) (string, []any, []string, error) {
	if cfg.Database == "" {
		return "", nil, nil, errors.New("--database is required for list columns")
	}
	if cfg.Table == "" {
		return "", nil, nil, errors.New("--table is required for list columns")
	}
	conds := []condition{
		{clause: "t.name = ?", args: []any{cfg.Database}},
		{clause: "o.name = ?", args: []any{cfg.Table}},
	}
	conds = append(conds, mssqlPatternCondition("c.name", cfg.Pattern)...)
	where, args := whereClause(conds)
	// SQL Server has no column charset separate from its collation (the code
	// page is implied by the collation), so charset is an empty placeholder;
	// collation_name is non-NULL only for character types and folds to ''.
	query := `SELECT t.name, o.name, c.name, c.column_id, ty.name, c.is_nullable,
       COALESCE(c.is_identity, 0), COALESCE(c.is_computed, 0),
       '', COALESCE(c.collation_name, '')
FROM sys.columns c
JOIN sys.objects o ON o.object_id = c.object_id
JOIN sys.schemas s ON s.schema_id = o.schema_id
JOIN sys.databases t ON t.name = DB_NAME()
JOIN sys.types ty ON ty.user_type_id = c.user_type_id` + where + " ORDER BY c.column_id"
	return query, args, []string{"database", "table", "column", "ordinal", "type", "nullable", "identity", "computed", "charset", "collation"}, nil
}

func mssqlIndexes(cfg *config.ListConfig) (string, []any, []string, error) {
	if cfg.Database == "" {
		return "", nil, nil, errors.New("--database is required for list indexes")
	}
	if cfg.Table == "" {
		return "", nil, nil, errors.New("--table is required for list indexes")
	}
	conds := []condition{
		{clause: "DB_NAME() = ?", args: []any{cfg.Database}},
		{clause: "o.name = ?", args: []any{cfg.Table}},
	}
	conds = append(conds, mssqlPatternCondition("i.name", cfg.Pattern)...)
	where, args := whereClause(conds)
	query := `SELECT o.name, i.name,
       CASE WHEN i.is_unique = 1 THEN 0 ELSE 1 END,
       ic.key_ordinal, c.name
FROM sys.indexes i
JOIN sys.objects o ON o.object_id = i.object_id
JOIN sys.index_columns ic ON ic.object_id = i.object_id AND ic.index_id = i.index_id
JOIN sys.columns c ON c.object_id = ic.object_id AND c.column_id = ic.column_id` + where + " ORDER BY i.name, ic.key_ordinal"
	return query, args, []string{"table", "index", "non_unique", "seq", "column"}, nil
}

func mssqlTriggers(cfg *config.ListConfig) (string, []any, []string, error) {
	conds := mssqlScopedSchema("s.name", cfg)
	if cfg.Table != "" {
		conds = append(conds, condition{clause: "OBJECT_NAME(tr.parent_id) = ?", args: []any{cfg.Table}})
	}
	conds = append(conds, mssqlPatternCondition("tr.name", cfg.Pattern)...)
	where, args := whereClause(conds)
	query := `SELECT s.name, tr.name, OBJECT_NAME(tr.parent_id), tr.is_disabled
FROM sys.triggers tr JOIN sys.objects o ON o.object_id = tr.object_id
JOIN sys.schemas s ON s.schema_id = o.schema_id` + where + " ORDER BY s.name, tr.name"
	return query, args, []string{"database", "trigger", "table", "disabled"}, nil
}

func mssqlRoutines(cfg *config.ListConfig) (string, []any, []string, error) {
	conds := mssqlScopedSchema("s.name", cfg)
	switch routineType(cfg) {
	case "", "all":
		// "all" means procedures and functions, not every sys.objects row —
		// tables, constraints and queues live there too and are not routines.
		conds = append(conds, condition{clause: "o.type IN ('P','FN','IF','TF')"})
	case "procedure":
		conds = append(conds, condition{clause: "o.type = 'P'"})
	case "function":
		conds = append(conds, condition{clause: "o.type IN ('FN','IF','TF')"})
	default:
		return "", nil, nil, errors.Errorf("invalid routine type %q", routineType(cfg))
	}
	conds = append(conds, mssqlPatternCondition("o.name", cfg.Pattern)...)
	where, args := whereClause(conds)
	query := `SELECT s.name, o.name,
       CASE WHEN o.type = 'P' THEN 'PROCEDURE' ELSE 'FUNCTION' END
FROM sys.objects o JOIN sys.schemas s ON s.schema_id = o.schema_id` + where + " ORDER BY s.name, o.name"
	return query, args, []string{"database", "routine", "type"}, nil
}

func init() {
	// Registering in init keeps the builder table's construction declarative and
	// avoids a second engine-name branch in BuildQuery.
	queryBuilders[backend.EngineMSSQL] = buildMSSQLQuery
}

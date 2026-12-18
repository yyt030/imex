package config

// ListConfig holds the options of one `imex list <object>` run.
//
// The embedded Config carries the connection options. Database is the scope
// object commands look in; it is optional for databases/tables/views/triggers/
// procedures/functions/events and required for columns/indexes, whose table name
// would otherwise be ambiguous across schemas.
type ListConfig struct {
	Config

	Object  string // databases, tables, views, columns, indexes, triggers, procedures, functions, events
	Table   string // --table, used by columns/indexes/triggers
	Pattern string // --pattern, a SQL LIKE pattern on the object name
	Type    string // --type: base/view/all for tables only (procedures/functions are separate subcommands)
	All     bool   // --all: include system schemas when --database is not given

	NoColNames bool   // do not print the header row (effective --header value)
	Header     string // --header: on or off; folded into NoColNames by cmd

	Output      string // --output file path, empty when the result has no file
	NoOverwrite bool   // refuse to truncate an existing --output file
}

// NewListConfig returns a ListConfig with the shipped defaults.
func NewListConfig() *ListConfig {
	return &ListConfig{Config: defaultConfig(), Header: string(HeaderOn)}
}

package config

// CompareConfig carries the two sides of a compare run. Each side is a full
// Config because both are independent connections: they may point at different
// hosts, ports, engines or databases.
type CompareConfig struct {
	Left  Config
	Right Config

	// Table names for each side. The left table is named by --table (reusing
	// the flag other read commands use); the right by --to-table.
	LeftTable  string
	RightTable string

	// Report channel. --output names a file, stdout otherwise; --no-overwrite
	// refuses to truncate an existing one. --header folds into NoColNames.
	Output      string
	NoOverwrite bool
	Header      string
	NoColNames  bool

	// FailOnDiff turns a report with real structural diffs into exit code 3
	// (see common.DifferencesError), so CI can gate on it. Word-level spelling
	// differences never trigger it. Off by default for backward compatibility.
	FailOnDiff bool

	// ShowSame adds the matching fields to the report, which by default lists
	// differences only. It changes the view alone: counts, Same and --fail-on-diff
	// semantics are identical either way. Off by default for backward
	// compatibility. There is deliberately no IMEX_SHOW_SAME variable.
	ShowSame bool

	// IgnoreColumns drops a named column's every field, ignoring case;
	// IgnoreAttrs drops a named attribute across all objects (table and column).
	// Ignored fields leave the counts and the --fail-on-diff decision too. An
	// unknown attribute name is a usage error, not a silent no-op. Neither list
	// has an environment variable.
	IgnoreColumns []string
	IgnoreAttrs   []string

	// Data requests a full-table digest comparison on top of the structural
	// report: both sides are scanned and their canonical row digests compared.
	// Default off (structural only). There is deliberately no IMEX_DATA variable.
	Data bool
}

// NewCompareConfig seeds both sides with the same defaults every connection
// command uses, so a side's zero value never reaches a dial with empty timeouts
// or charset.
func NewCompareConfig() *CompareConfig {
	return &CompareConfig{
		Left:   defaultConfig(),
		Right:  defaultConfig(),
		Header: string(HeaderOn),
	}
}

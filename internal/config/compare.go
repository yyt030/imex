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

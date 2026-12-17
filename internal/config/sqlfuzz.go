package config

// SqlfuzzGenConfig carries the options of `imex sqlfuzz gen`: parse one
// MyBatis mapper, sample values from a database (or an offline sample file),
// and write one executable SQL file per generated shape plus a manifest.
type SqlfuzzGenConfig struct {
	// Left is the sampling source: schema/values are read from this connection
	// unless SampleFile is set, in which case the connection is not dialled.
	Left Config

	XML        string // path of the single MyBatis mapper XML (required)
	OutDir     string // directory to write <id>.<seq>.sql + manifest.jsonl (required)
	SampleFile string // offline sampler snapshot (JSON); skips the DB connection when set

	SampleTables []string // tables to sample on the left side
	SampleRows   int      // LIMIT per sample table
	DumpSample   string   // optional path to persist the sampler used (for offline replay)

	Seed            int64  // 0 = current time; fixed seed reproduces a run byte-for-byte
	IterationsPerID int    // number of random shapes per <select id>
	SelectID        string // restrict generation to one <select id>
	Dedup           bool   // drop duplicate generated SQL (by text) within each id
}

// NewSqlfuzzGenConfig seeds the gen command's defaults.
func NewSqlfuzzGenConfig() *SqlfuzzGenConfig {
	return &SqlfuzzGenConfig{
		Left:            defaultConfig(),
		SampleRows:      DefaultSqlfuzzSampleRows,
		IterationsPerID: DefaultSqlfuzzIterationsPerID,
	}
}

// SqlfuzzRunConfig carries the options of `imex sqlfuzz run`: execute one
// SQL file set against a single database and write a structured report.
type SqlfuzzRunConfig struct {
	// Config is the single database the SQL files run against. run deliberately
	// owns one connection: the same SQL set is run twice (once per database) to
	// produce the two reports cmp consumes.
	Config

	SQLDir     string // directory of SQL files + manifest.jsonl (required)
	Report     string // path of the JSONL report (required)
	Repeat     int    // timed executions per statement (avg/min/max/p95 reported)
	Warmup     int    // untimed warm-up executions per statement
	DigestOnly bool   // store a result digest instead of the full normalised rows
	FailFast   bool   // stop on the first statement error instead of recording it
}

// NewSqlfuzzRunConfig seeds the run command's defaults.
func NewSqlfuzzRunConfig() *SqlfuzzRunConfig {
	return &SqlfuzzRunConfig{
		Config: defaultConfig(),
		Repeat: DefaultSqlfuzzRepeat,
		Warmup: DefaultSqlfuzzWarmup,
	}
}

// SqlfuzzCmpConfig carries the options of `imex sqlfuzz cmp`: compare two
// run reports row by row in order and write a difference analysis.
type SqlfuzzCmpConfig struct {
	LeftReport  string // left side's JSONL report (required)
	RightReport string // right side's JSONL report (required)

	Output       string  // write the analysis here, stdout otherwise
	NoOverwrite  bool    // refuse to overwrite an existing output file
	ShowSame     bool    // list matching statements too, not just differences
	FailOnDiff   bool    // exit 3 when the reports contain differences (CI gate)
	LatencyRatio float64 // flag statements slower than this multiple as a perf note (0 = off)
}

// NewSqlfuzzCmpConfig seeds the cmp command's defaults.
func NewSqlfuzzCmpConfig() *SqlfuzzCmpConfig {
	return &SqlfuzzCmpConfig{}
}

// SqlfuzzConfig is the legacy single-command configuration, retained while
// `imex sqlfuzz` (no subcommand) is kept as a deprecated compatibility path.
// New code should use the three split configs above.
type SqlfuzzConfig struct {
	Left  Config
	Right Config

	XML string

	SampleTables []string
	SampleRows   int

	Iterations  int
	Seed        int64
	StatementID string

	Output      string
	NoOverwrite bool
}

// NewSqlfuzzConfig seeds the legacy config's defaults.
func NewSqlfuzzConfig() *SqlfuzzConfig {
	return &SqlfuzzConfig{
		Left:       defaultConfig(),
		Right:      defaultConfig(),
		SampleRows: 50,
		Iterations: 20,
	}
}

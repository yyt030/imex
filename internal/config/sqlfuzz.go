package config

// SqlfuzzGenConfig carries the options of `imex sqlfuzz generate`: parse one
// MyBatis mapper, sample values from a database (or an offline sample file),
// and write one executable SQL file per generated shape plus a manifest.
type SqlfuzzGenConfig struct {
	// Left is the sampling source: schema/values are read from this connection
	// unless SampleFile is set, in which case the connection is not dialled.
	Left Config

	XML        string // path of the single MyBatis mapper XML (required)
	OutDir     string // directory to write <id>.<seq>.sql + manifest.jsonl (required)
	SampleFile string // offline sampler snapshot (JSON); skips the DB connection when set

	SampleTables   []string // tables to sample on the left side
	SampleRows     int      // LIMIT per sample table, or per stratum
	StratifyBy     []string // columns whose distinct values define sample strata
	StratifyGroups int      // max distinct values sampled per stratify column
	StratifyOrder  string   // "asc" (default) or "random" stratum-value discovery
	SampleSeed     int64    // seed for random stratum discovery (0 = current time)
	DumpSample     string   // optional path to persist the sampler used (for offline replay)

	Seed            int64  // 0 = current time; fixed seed reproduces a run byte-for-byte
	IterationsPerID int    // number of random shapes per statement id (random mode)
	SelectID        string // restrict generation to one statement id (select/insert/update/delete)
	Dedup           bool   // drop duplicate generated SQL (by text) within each id

	GenMode   string // "random" (default) or "exhaustive"
	MaxShapes int    // exhaustive: cap on branch combinations per <select id>
}

// NewSqlfuzzGenConfig seeds the gen command's defaults.
func NewSqlfuzzGenConfig() *SqlfuzzGenConfig {
	return &SqlfuzzGenConfig{
		Left:            defaultConfig(),
		SampleRows:      DefaultSqlfuzzSampleRows,
		StratifyGroups:  DefaultSqlfuzzStratifyGroups,
		StratifyOrder:   DefaultSqlfuzzStratifyOrder,
		SampleSeed:      DefaultSqlfuzzSampleSeed,
		IterationsPerID: DefaultSqlfuzzIterationsPerID,
		GenMode:         DefaultSqlfuzzGenMode,
		MaxShapes:       DefaultSqlfuzzMaxShapes,
	}
}

// SqlfuzzSampleConfig carries the options of `imex sqlfuzz sample`: sample
// values/columns from a database and persist them as a JSON snapshot, with no
// SQL generation. The snapshot is exactly what `sqlfuzz generate --sample-file`
// consumes, so sampling can be done once and replayed offline many times.
type SqlfuzzSampleConfig struct {
	// Left is the sampling source; unlike gen there is no offline path — this
	// command's whole job is to dial the database and produce a snapshot.
	Left Config

	Out            string   // path of the sampler JSON snapshot to write (required)
	XML            string   // optional mapper to infer sample tables from
	SampleTables   []string // tables to sample on the left side
	SampleRows     int      // LIMIT per sample table, or per stratum
	StratifyBy     []string // columns whose distinct values define sample strata
	StratifyGroups int      // max distinct values sampled per stratify column
	StratifyOrder  string   // "asc" (default) or "random" stratum-value discovery
	SampleSeed     int64    // seed for random stratum discovery (0 = current time)
	NoOverwrite    bool     // refuse to overwrite an existing snapshot file
}

// NewSqlfuzzSampleConfig seeds the sample command's defaults.
func NewSqlfuzzSampleConfig() *SqlfuzzSampleConfig {
	return &SqlfuzzSampleConfig{
		Left:           defaultConfig(),
		SampleRows:     DefaultSqlfuzzSampleRows,
		StratifyGroups: DefaultSqlfuzzStratifyGroups,
		StratifyOrder:  DefaultSqlfuzzStratifyOrder,
		SampleSeed:     DefaultSqlfuzzSampleSeed,
	}
}

// SqlfuzzRunConfig carries the options of `imex sqlfuzz run`: execute one
// SQL file set against a single database and write a structured report.
type SqlfuzzRunConfig struct {
	// Config is the single database the SQL files run against. run deliberately
	// owns one connection: the same SQL set is run twice (once per database) to
	// produce the two reports cmp consumes.
	Config

	SQLDir         string // directory of SQL files + manifest.jsonl (required)
	Report         string // path of the JSONL report (required)
	Repeat         int    // timed executions per statement (avg/min/max/p95 reported)
	Warmup         int    // untimed warm-up executions per statement
	Commit         bool   // commit DML transactions instead of rolling back (DML runs once, no repeats)
	MultiStatement bool   // split each .sql file into multiple statements at line-end semicolons
	DigestOnly     bool   // store a result digest instead of the full normalised rows
	FailFast       bool   // stop on the first statement error instead of recording it
}

// NewSqlfuzzRunConfig seeds the run command's defaults.
func NewSqlfuzzRunConfig() *SqlfuzzRunConfig {
	return &SqlfuzzRunConfig{
		Config: defaultConfig(),
		Repeat: DefaultSqlfuzzRepeat,
		Warmup: DefaultSqlfuzzWarmup,
	}
}

// SqlfuzzCmpConfig carries the options of `imex sqlfuzz compare`: compare two
// run reports row by row in order and write a difference analysis.
type SqlfuzzCmpConfig struct {
	LeftReport  string // left side's JSONL report (required)
	RightReport string // right side's JSONL report (required)

	Output       string  // write the analysis here, stdout otherwise
	NoOverwrite  bool    // refuse to overwrite an existing output file
	ShowSame     bool    // list matching statements too, not just differences
	FailOnDiff   bool    // exit 3 when the reports contain differences (CI gate)
	LatencyRatio float64 // flag statements slower than this multiple as a perf note (0 = off)
	MinAbsMS     float64 // additionally require right avg latency >= N ms to flag slower (0 = off)
	PerfReport   string  // write a CSV performance comparison report here (optional)
}

// NewSqlfuzzCmpConfig seeds the cmp command's defaults.
func NewSqlfuzzCmpConfig() *SqlfuzzCmpConfig {
	return &SqlfuzzCmpConfig{}
}

// SqlfuzzReportConfig carries the options of `imex sqlfuzz report`: scan a
// directory of per-XML gen/run/cmp artifacts and render a unified report.
type SqlfuzzReportConfig struct {
	InputDir     string  // root directory containing one subdirectory per XML case (required)
	Output       string  // .xlsx output path (default: sqlfuzz_report.xlsx)
	Markdown     string  // optional .md output path (default: off)
	Title        string  // report title (default: built-in)
	SceneMeta    string  // optional JSON file mapping case name -> {scene,tags}
	EnvNote      string  // optional one-line environment note under the title
	MethodFile   string  // optional JSON/TSV file of {project,content} rows for the method sheet
	NoOverwrite  bool    // refuse to overwrite existing output files
	JSONDump     string  // optional path to dump collected data as JSON
	LatencyRatio float64 // flag statements slower than this multiple as a perf note (0 = off); mirrors cmp
	MinAbsMS     float64 // additionally require right avg latency >= N ms to flag slower (0 = off); mirrors cmp
	FailOnDiff   bool    // exit 3 when any case contains differences (CI gate); mirrors cmp
}

// NewSqlfuzzReportConfig seeds the report command's defaults.
func NewSqlfuzzReportConfig() *SqlfuzzReportConfig {
	return &SqlfuzzReportConfig{Output: "sqlfuzz_report.xlsx"}
}

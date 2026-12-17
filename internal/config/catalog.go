package config

// CatalogSnapshotConfig carries the options of `imex catalog snapshot`.
type CatalogSnapshotConfig struct {
	Config

	Kinds  []string // object classes to capture; empty means all enumerable kinds
	Source string   // advisory label written into the snapshot header

	Output      string // snapshot JSONL path; empty means stdout
	NoOverwrite bool   // refuse to truncate an existing --output file
}

// NewCatalogSnapshotConfig seeds the shipped defaults.
func NewCatalogSnapshotConfig() *CatalogSnapshotConfig {
	return &CatalogSnapshotConfig{Config: defaultConfig()}
}

// CatalogCompareConfig carries the options of `imex compare catalog`.
// Unlike every other compare subcommand this one is a pure file-to-file
// operation: it dials no database.
type CatalogCompareConfig struct {
	Left  string // left snapshot JSONL path (required)
	Right string // right snapshot JSONL path (required)

	Output      string // report path; empty means stdout
	NoOverwrite bool
	ShowSame    bool
	FailOnDiff  bool // exit 3 when any object changed
}

// NewCatalogCompareConfig seeds the shipped defaults.
func NewCatalogCompareConfig() *CatalogCompareConfig {
	return &CatalogCompareConfig{}
}

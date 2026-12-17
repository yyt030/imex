package config

// ProfileConfig carries the options of `imex profile`.
type ProfileConfig struct {
	Config

	Tables      []string // tables to profile (repeatable/comma-separated)
	DistinctCap int      // max distinct values tracked per column
	SampleRows  int      // 0 = all rows

	Output      string // profile JSONL path; empty means stdout
	NoOverwrite bool
}

// NewProfileConfig seeds the shipped defaults.
func NewProfileConfig() *ProfileConfig {
	return &ProfileConfig{Config: defaultConfig()}
}

// ProfileCompareConfig carries `imex compare profile` options: two profile
// JSONL files, compared offline.
type ProfileCompareConfig struct {
	Left  string
	Right string

	Output      string
	NoOverwrite bool
	ShowSame    bool
	FailOnDiff  bool
}

// NewProfileCompareConfig seeds the shipped defaults.
func NewProfileCompareConfig() *ProfileCompareConfig {
	return &ProfileCompareConfig{}
}

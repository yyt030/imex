package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

func TestSqlfuzzCommandRegistered(t *testing.T) {
	found := false
	for _, c := range rootCmd.Commands() {
		if c.Name() == "sqlfuzz" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("sqlfuzz command not registered on root")
	}
}

func TestSqlfuzzBareIsPureParent(t *testing.T) {
	cmd := newSqlfuzzCmd()
	// The bare command must not own any of the old single-shot flags; all work
	// moved to gen/run/cmp, so a bare invocation only dispatches.
	for _, name := range []string{"xml", "sample-table", "iterations", "seed", "to-engine", "to-database"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("bare sqlfuzz must not own --%s (single-shot path removed)", name)
		}
	}
	// Bare invocation is a usage error that never dials: RunE returns a Usagef.
	err := cmd.RunE(cmd, nil)
	if err == nil || !strings.Contains(err.Error(), "needs a subcommand") {
		t.Fatalf("bare sqlfuzz must report a missing-subcommand usage error, got %v", err)
	}
	// An unknown positional is also rejected without connecting.
	err = cmd.RunE(cmd, []string{"bogus"})
	if err == nil || !strings.Contains(err.Error(), "unknown subcommand") {
		t.Fatalf("unknown sqlfuzz subcommand must be a usage error, got %v", err)
	}
}

func TestSqlfuzzSubcommandsRegistered(t *testing.T) {
	root := newSqlfuzzCmd()
	want := map[string]bool{"sample": false, "generate": false, "run": false, "compare": false}
	for _, c := range root.Commands() {
		if _, ok := want[c.Name()]; ok {
			want[c.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Errorf("sqlfuzz subcommand %q not registered", name)
		}
	}
}

// TestSqlfuzzFullNamesAndAliases locks the canonical full names and the legacy
// short aliases: compare/cmp, generate/gen, run (no alias), sample/samp. The
// short forms must still resolve so existing scripts keep working.
func TestSqlfuzzFullNamesAndAliases(t *testing.T) {
	cases := []struct {
		full    string
		aliases []string
	}{
		{"compare", []string{"cmp"}},
		{"generate", []string{"gen"}},
		{"run", nil},
		{"sample", []string{"samp"}},
	}
	for _, tc := range cases {
		cmd, _, err := newSqlfuzzCmd().Find([]string{tc.full})
		if err != nil || cmd == nil || cmd.Name() != tc.full {
			t.Errorf("full name %q did not resolve: cmd=%v err=%v", tc.full, cmd, err)
		}
		for _, a := range tc.aliases {
			got, _, err := newSqlfuzzCmd().Find([]string{a})
			if err != nil || got == nil || got.Name() != tc.full {
				t.Errorf("alias %q did not resolve to %q: cmd=%v err=%v", a, tc.full, got, err)
			}
		}
	}
	// Legacy short forms are registered as aliases, not separate commands.
	for _, rel := range []struct{ full, short string }{{"compare", "cmp"}, {"generate", "gen"}} {
		c := newSqlfuzzCmd()
		var target *cobra.Command
		for _, sub := range c.Commands() {
			if sub.Name() == rel.full {
				target = sub
			}
		}
		if target == nil {
			t.Fatalf("%s command missing", rel.full)
		}
		found := false
		for _, a := range target.Aliases {
			if a == rel.short {
				found = true
			}
		}
		if !found {
			t.Errorf("%s missing alias %q: %v", rel.full, rel.short, target.Aliases)
		}
	}
}

func TestSqlfuzzSampleAliasAndNoSQLGeneration(t *testing.T) {
	cmd := newSqlfuzzSampleCmd()
	if cmd.Use != "sample" {
		t.Errorf("sample command Use = %q, want sample", cmd.Use)
	}
	found := false
	for _, a := range cmd.Aliases {
		if a == "samp" {
			found = true
		}
	}
	if !found {
		t.Errorf("sample command missing alias %q: %v", "samp", cmd.Aliases)
	}
	// sample owns only sampling/output flags — never any SQL-generation flag.
	for _, name := range []string{"out-dir", "seed", "iterations-per-id", "select-id", "dedup", "sql-dir", "report"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("sample must not own SQL-generation flag --%s", name)
		}
	}
	for _, name := range []string{"output", "no-overwrite", "xml", "sample-table", "sample-rows", "engine", "host", "database"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("sample missing flag --%s", name)
		}
	}
}

func TestSqlfuzzGenHelpHasRequiredFlags(t *testing.T) {
	cmd := newSqlfuzzGenCmd()
	for _, name := range []string{"xml", "out-dir", "sample-table", "sample-file", "dump-sample", "iterations-per-id", "seed", "select-id", "dedup", "gen-mode", "max-shapes", "engine", "host", "database"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("gen missing flag --%s", name)
		}
	}
}

func TestSqlfuzzRunHelpHasRequiredFlags(t *testing.T) {
	cmd := newSqlfuzzRunCmd()
	for _, name := range []string{"sql-dir", "report", "repeat", "warmup", "commit", "multi-statement", "digest-only", "fail-fast", "engine", "host", "database"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("run missing flag --%s", name)
		}
	}
}

func TestSqlfuzzCmpHelpHasRequiredFlags(t *testing.T) {
	cmd := newSqlfuzzCmpCmd()
	for _, name := range []string{"left-report", "right-report", "output", "show-same", "fail-on-diff", "latency-ratio", "min-abs-ms", "perf-report", "no-overwrite"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("cmp missing flag --%s", name)
		}
	}
}

func TestValidateSqlfuzzGenConfig(t *testing.T) {
	base := func() *config.SqlfuzzGenConfig {
		c := config.NewSqlfuzzGenConfig()
		c.Left.Engine = "mysql"
		c.Left.Host = "127.0.0.1"
		c.Left.User = "root"
		c.Left.Password = "pw"
		c.Left.Database = "db1"
		c.XML = "/tmp/m.xml"
		c.OutDir = "/tmp/out"
		c.SampleTables = []string{"users"}
		return c
	}
	tests := []struct {
		name    string
		mutate  func(*config.SqlfuzzGenConfig)
		wantErr string
	}{
		{"valid", func(*config.SqlfuzzGenConfig) {}, ""},
		{"no xml", func(c *config.SqlfuzzGenConfig) { c.XML = "" }, "--xml"},
		{"no out-dir", func(c *config.SqlfuzzGenConfig) { c.OutDir = "" }, "--out-dir"},
		// --sample-table is optional at validate time; inference happens after
		// ParseMapper in runSqlfuzzGen, so no error is expected here.
		{"no sample table allowed", func(c *config.SqlfuzzGenConfig) { c.SampleTables = nil }, ""},
		{"offline ok without db", func(c *config.SqlfuzzGenConfig) {
			c.SampleFile = "/tmp/s.json"
			c.SampleTables = nil
			c.Left.Password = ""
		}, ""},
		{"iterations zero", func(c *config.SqlfuzzGenConfig) { c.IterationsPerID = 0 }, "--iterations-per-id"},
		{"bad gen-mode", func(c *config.SqlfuzzGenConfig) { c.GenMode = "bogus" }, "--gen-mode"},
		{"max-shapes negative", func(c *config.SqlfuzzGenConfig) { c.MaxShapes = -1 }, "--max-shapes"},
		{"stratify groups zero", func(c *config.SqlfuzzGenConfig) { c.StratifyGroups = 0 }, "--stratify-groups"},
		{"stratify offline conflict", func(c *config.SqlfuzzGenConfig) {
			c.SampleFile = "/tmp/s.json"
			c.StratifyBy = []string{"account_id"}
		}, "--stratify-by"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			err := validateSqlfuzzGenConfig(cfg)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("want error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestValidateSqlfuzzSampleConfig(t *testing.T) {
	base := func() *config.SqlfuzzSampleConfig {
		c := config.NewSqlfuzzSampleConfig()
		c.Left.Engine = "mysql"
		c.Left.Host = "127.0.0.1"
		c.Left.User = "root"
		c.Left.Password = "pw"
		c.Left.Database = "db1"
		c.Out = "/tmp/sample.json"
		c.SampleTables = []string{"users"}
		return c
	}
	tests := []struct {
		name    string
		mutate  func(*config.SqlfuzzSampleConfig)
		wantErr string
	}{
		{"valid", func(*config.SqlfuzzSampleConfig) {}, ""},
		{"xml only also valid", func(c *config.SqlfuzzSampleConfig) {
			c.SampleTables = nil
			c.XML = "/tmp/m.xml"
		}, ""},
		{"no tables and no xml", func(c *config.SqlfuzzSampleConfig) {
			c.SampleTables = nil
		}, "--sample-table"},
		{"no output is fine (stdout)", func(c *config.SqlfuzzSampleConfig) {
			c.Out = ""
		}, ""},
		{"sample rows zero", func(c *config.SqlfuzzSampleConfig) { c.SampleRows = 0 }, "--sample-rows"},
		{"stratify groups zero", func(c *config.SqlfuzzSampleConfig) { c.StratifyGroups = 0 }, "--stratify-groups"},
		{"empty stratify column", func(c *config.SqlfuzzSampleConfig) { c.StratifyBy = []string{" "} }, "--stratify-by"},
		{"no password", func(c *config.SqlfuzzSampleConfig) { c.Left.Password = "" }, "--password"},
		{"no database", func(c *config.SqlfuzzSampleConfig) { c.Left.Database = "" }, "--database"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := base()
			tt.mutate(cfg)
			err := validateSqlfuzzSampleConfig(cfg)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("want error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestSqlfuzzStratifyFlagsRegistered(t *testing.T) {
	sample := newSqlfuzzSampleCmd()
	for _, name := range []string{"stratify-by", "stratify-groups"} {
		if sample.Flags().Lookup(name) == nil {
			t.Errorf("sqlfuzz sample is missing --%s", name)
		}
	}
	gen := newSqlfuzzGenCmd()
	for _, name := range []string{"stratify-by", "stratify-groups"} {
		if gen.Flags().Lookup(name) == nil {
			t.Errorf("sqlfuzz gen is missing --%s", name)
		}
	}
}

func TestValidateSqlfuzzCmpConfig(t *testing.T) {
	base := func() *config.SqlfuzzCmpConfig {
		c := config.NewSqlfuzzCmpConfig()
		c.LeftReport = "/tmp/l.jsonl"
		c.RightReport = "/tmp/r.jsonl"
		return c
	}
	if err := validateSqlfuzzCmpConfig(base()); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	c := base()
	c.LeftReport = ""
	if err := validateSqlfuzzCmpConfig(c); err == nil || !strings.Contains(err.Error(), "--left-report") {
		t.Fatalf("want --left-report error, got %v", err)
	}
	c = base()
	c.LatencyRatio = -1
	if err := validateSqlfuzzCmpConfig(c); err == nil || !strings.Contains(err.Error(), "--latency-ratio") {
		t.Fatalf("want --latency-ratio error, got %v", err)
	}
	c = base()
	c.MinAbsMS = -1
	if err := validateSqlfuzzCmpConfig(c); err == nil || !strings.Contains(err.Error(), "--min-abs-ms") {
		t.Fatalf("want --min-abs-ms error, got %v", err)
	}
	// perf-report must not collide with --output or --messages.
	c = base()
	c.Output = "/tmp/same.json"
	c.PerfReport = "/tmp/same.json"
	if err := validateSqlfuzzCmpConfig(c); err == nil || !strings.Contains(err.Error(), "--perf-report") {
		t.Fatalf("want --perf-report/--output collision error, got %v", err)
	}
	prev := messagesPath
	messagesPath = "/tmp/log.json"
	t.Cleanup(func() { messagesPath = prev })
	c = base()
	c.PerfReport = "/tmp/log.json"
	if err := validateSqlfuzzCmpConfig(c); err == nil || !strings.Contains(err.Error(), "--perf-report") {
		t.Fatalf("want --perf-report/--messages collision error, got %v", err)
	}
	// A distinct perf-report path is accepted.
	c = base()
	c.Output = "/tmp/analysis.json"
	c.PerfReport = "/tmp/perf.csv"
	if err := validateSqlfuzzCmpConfig(c); err != nil {
		t.Fatalf("valid distinct perf-report rejected: %v", err)
	}
}

func TestSqlfuzzReportCommand(t *testing.T) {
	cmd := newSqlfuzzReportCmd()
	if cmd.Use != "report" {
		t.Errorf("report Use = %q, want report", cmd.Use)
	}
	found := false
	for _, a := range cmd.Aliases {
		if a == "rpt" {
			found = true
		}
	}
	if !found {
		t.Errorf("report missing alias %q: %v", "rpt", cmd.Aliases)
	}
	for _, name := range []string{
		"input-dir", "output", "markdown", "title", "scene-meta",
		"env-note", "method-file", "json-dump", "latency-ratio", "min-abs-ms", "no-overwrite",
		"fail-on-diff",
	} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("report missing flag --%s", name)
		}
	}
	// report is a pure offline filter: no DB connection flags.
	for _, name := range []string{"engine", "host", "database", "xml", "sql-dir"} {
		if cmd.Flags().Lookup(name) != nil {
			t.Errorf("report must not own DB/pipeline flag --%s", name)
		}
	}
}

func TestValidateSqlfuzzReportConfig(t *testing.T) {
	base := func() *config.SqlfuzzReportConfig {
		return &config.SqlfuzzReportConfig{InputDir: "/tmp/in", Output: "r.xlsx"}
	}
	if err := validateSqlfuzzReportConfig(base()); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	c := base()
	c.InputDir = ""
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), "--input-dir") {
		t.Fatalf("want --input-dir error, got %v", err)
	}
	c = base()
	c.Output = ""
	c.Markdown = ""
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), "--output") {
		t.Fatalf("want --output/--markdown error, got %v", err)
	}
	c = base()
	c.Output = "report.txt"
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), ".xlsx") {
		t.Fatalf("want .xlsx extension error, got %v", err)
	}
	c = base()
	c.LatencyRatio = -1
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), "--latency-ratio") {
		t.Fatalf("want --latency-ratio error, got %v", err)
	}
	c = base()
	c.MinAbsMS = -1
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), "--min-abs-ms") {
		t.Fatalf("want --min-abs-ms error, got %v", err)
	}
	// markdown-only is valid
	c = base()
	c.Output = ""
	c.Markdown = "r.md"
	if err := validateSqlfuzzReportConfig(c); err != nil {
		t.Fatalf("markdown-only config rejected: %v", err)
	}
	// the three output files must not name the same path (later writer clobbers earlier)
	c = base()
	c.Markdown = "r.xlsx" // same as Output
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), "different files") {
		t.Fatalf("want output/markdown collision error, got %v", err)
	}
	c = base()
	c.JSONDump = "r.xlsx" // same as Output
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), "different files") {
		t.Fatalf("want output/json-dump collision error, got %v", err)
	}
	c = base()
	c.Markdown = "r.md"
	c.JSONDump = "r.md" // same as Markdown
	if err := validateSqlfuzzReportConfig(c); err == nil || !strings.Contains(err.Error(), "different files") {
		t.Fatalf("want markdown/json-dump collision error, got %v", err)
	}
	// distinct paths are fine (also exercises filepath.Abs/Clean on different names)
	c = base()
	c.Markdown = "r.md"
	c.JSONDump = "data.json"
	if err := validateSqlfuzzReportConfig(c); err != nil {
		t.Fatalf("distinct output paths rejected: %v", err)
	}
}

func TestSqlfuzzReportRegistered(t *testing.T) {
	cmd := newSqlfuzzCmd()
	found := false
	for _, sub := range cmd.Commands() {
		if sub.Name() == "report" {
			found = true
		}
	}
	if !found {
		t.Error("report subcommand not registered under sqlfuzz")
	}
}

func TestSqlfuzzReportFailOnDiff(t *testing.T) {
	// Gate off: never signals, regardless of differences.
	if err := reportExitError(0, false); err != nil {
		t.Errorf("gate off / no diff: want nil, got %v", err)
	}
	if err := reportExitError(5, false); err != nil {
		t.Errorf("gate off / 5 diffs: want nil, got %v", err)
	}
	// Gate on: signal only when there is at least one difference.
	if err := reportExitError(0, true); err != nil {
		t.Errorf("gate on / no diff: want nil, got %v", err)
	}
	err := reportExitError(7, true)
	if err == nil || !common.IsDifferencesError(err) {
		t.Fatalf("gate on / 7 diffs: want DifferencesError, got %v", err)
	}
	if !strings.Contains(err.Error(), "7") {
		t.Errorf("DifferencesError should carry diff count 7: %v", err)
	}
}

func TestSqlfuzzBaselineCommand(t *testing.T) {
	cmd := newSqlfuzzBaselineCmd()
	if cmd.Use != "baseline" {
		t.Errorf("baseline Use = %q, want baseline", cmd.Use)
	}
	found := false
	for _, a := range cmd.Aliases {
		if a == "bl" {
			found = true
		}
	}
	if !found {
		t.Errorf("baseline missing alias %q: %v", "bl", cmd.Aliases)
	}
	// baseline is a connected stage: it owns both sides' DSN flags.
	for _, name := range []string{
		"engine", "host", "port", "user", "password", "database", "table",
		"to-engine", "to-host", "to-port", "to-user", "to-password", "to-database", "to-table",
		"ignore-columns", "fail-on-diff", "output", "no-overwrite",
	} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("baseline missing flag --%s", name)
		}
	}
}

func TestSqlfuzzParentListsBaseline(t *testing.T) {
	parent := newSqlfuzzCmd()
	names := map[string]bool{}
	for _, c := range parent.Commands() {
		names[c.Name()] = true
	}
	for _, want := range []string{"baseline", "sample", "generate", "run", "compare", "report"} {
		if !names[want] {
			t.Errorf("sqlfuzz parent missing subcommand %q", want)
		}
	}
}

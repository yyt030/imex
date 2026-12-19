package cmd

import (
	"path/filepath"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/sqlfuzz"
)

// newSqlfuzzCmpCmd builds `imex sqlfuzz compare` (alias `cmp`): read two run reports, align their
// cases, compare results row by row in order, and write a difference analysis.
func newSqlfuzzCmpCmd() *cobra.Command {
	cfg := config.NewSqlfuzzCmpConfig()
	cmd := &cobra.Command{
		Use:     "compare",
		Aliases: []string{"cmp"},
		Short:   "Compare two sqlfuzz run reports and analyse differences",
		Long: `Read two reports produced by sqlfuzz run, align their cases on (id, seq)
(falling back to SQL SHA-256), and compare the two result sets row by row in
order. Column headers are matched case-insensitively; values are compared after
cross-engine normalisation and NULL is kept distinct from an empty string, so a
row-order change is itself a difference.

Unlike compare --data's order-independent digest, this is a strict ordered
comparison. Cases present on only one side are reported as differences. When
both sides report the same SQL error that is treated as the same outcome; one
side erroring and the other not is a difference.

Performance is reported per statement. --latency-ratio flags statements where
the right side took at least N times the left side as a perf note; --min-abs-ms
additionally requires the right side's absolute average to reach N ms, so that
sub-millisecond jitter on a tiny table is not flagged. Neither flag changes the
same/diff verdict. --perf-report writes a CSV performance
report (one row per aligned statement: id, seq, left_ms, right_ms, ratio,
result_same, flagged_slower, note) to a separate file, ready to open in Excel.
It is off by default and never affects the exit code.

  imex sqlfuzz compare --left-report ./left.jsonl --right-report ./right.jsonl \
    --show-same --fail-on-diff

  imex sqlfuzz compare --left-report ./left.jsonl --right-report ./right.jsonl \
    --latency-ratio 1.5 --perf-report ./perf.csv

With --fail-on-diff the command exits 3 when any difference is found (a CI
gate); otherwise it exits 0 and only writes the analysis.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSqlfuzzCmp(cmd, cfg)
		},
	}
	registerSqlfuzzCmpFlags(cmd, cfg)
	return cmd
}

func registerSqlfuzzCmpFlags(cmd *cobra.Command, cfg *config.SqlfuzzCmpConfig) {
	f := cmd.Flags()
	f.BoolP("help", "?", false, "help for compare")
	f.StringVar(&cfg.LeftReport, "left-report", "", "Left side's JSONL report from sqlfuzz run (required)")
	f.StringVar(&cfg.RightReport, "right-report", "", "Right side's JSONL report from sqlfuzz run (required)")
	f.StringVarP(&cfg.Output, "output", "o", "", "Write the analysis to this file (default: stdout)")
	f.BoolVar(&cfg.NoOverwrite, "no-overwrite", false, "Refuse to overwrite an existing output file")
	f.BoolVar(&cfg.ShowSame, "show-same", false, "List matching statements too, not just differences")
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false, "Exit 3 when any difference is found (CI gate)")
	f.Float64Var(&cfg.LatencyRatio, "latency-ratio", 0, "Flag statements where right took >= N times left as a perf note (0 = off)")
	f.Float64Var(&cfg.MinAbsMS, "min-abs-ms", 0, "Also require right avg latency >= N ms to flag slower (0 = off); filters sub-ms jitter")
	f.StringVar(&cfg.PerfReport, "perf-report", "", "Write a CSV performance comparison report (per-statement timing, Excel-friendly) to this file (default: off)")
	registerOfflineLogFlags(f, "analysis")
}

func runSqlfuzzCmp(cmd *cobra.Command, cfg *config.SqlfuzzCmpConfig) error {
	if err := validateSqlfuzzCmpConfig(cfg); err != nil {
		return err
	}

	common.InitLogger("info")

	left, err := sqlfuzz.ReadReport(cfg.LeftReport)
	if err != nil {
		return errors.Wrap(err, "failed to read left report")
	}
	right, err := sqlfuzz.ReadReport(cfg.RightReport)
	if err != nil {
		return errors.Wrap(err, "failed to read right report")
	}

	opts := sqlfuzz.CompareOptions{LatencyRatio: cfg.LatencyRatio, MinAbsMS: cfg.MinAbsMS}
	result := sqlfuzz.CompareReportsWithOptions(left, right, opts)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := sqlfuzz.RenderCompare(sink, result, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to write analysis")
	}
	if err := sink.Flush(); err != nil {
		return err
	}

	if strings.TrimSpace(cfg.PerfReport) != "" {
		perfSink := newResultSink(cfg.PerfReport, cfg.NoOverwrite, cmd.OutOrStdout())
		if err := sqlfuzz.RenderPerfReport(perfSink, sqlfuzz.BuildPerfReportWithOptions(result, opts)); err != nil {
			return errors.Wrap(err, "failed to write performance report")
		}
		if err := perfSink.Flush(); err != nil {
			return err
		}
	}

	common.Logger.Info("sqlfuzz compare completed", "same", result.Same, "different", result.Diff)

	if cfg.FailOnDiff && result.Diff > 0 {
		return &common.DifferencesError{Diff: result.Diff}
	}
	return nil
}

func validateSqlfuzzCmpConfig(cfg *config.SqlfuzzCmpConfig) error {
	if strings.TrimSpace(cfg.LeftReport) == "" {
		return common.Usagef("--left-report is required")
	}
	if strings.TrimSpace(cfg.RightReport) == "" {
		return common.Usagef("--right-report is required")
	}
	if cfg.LatencyRatio < 0 {
		return common.Usagef("--latency-ratio must be >= 0")
	}
	if cfg.MinAbsMS < 0 {
		return common.Usagef("--min-abs-ms must be >= 0")
	}
	if err := validateDistinctPaths("output", cfg.Output, true); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.PerfReport) != "" {
		if err := validatePerfReportDistinct(cfg.PerfReport, cfg.Output, messagesPath); err != nil {
			return err
		}
	}
	return nil
}

// validatePerfReportDistinct keeps the performance report from clobbering the
// analysis output or the log file. Empty paths are ignored; two non-empty paths
// that resolve to the same file are rejected.
func validatePerfReportDistinct(perf, output, messages string) error {
	perf = strings.TrimSpace(perf)
	if perf == "" {
		return nil
	}
	pa, err := filepath.Abs(perf)
	if err != nil {
		return nil
	}
	for _, other := range []struct{ flag, path string }{
		{"output", output}, {"messages", messages},
	} {
		op := strings.TrimSpace(other.path)
		if op == "" {
			continue
		}
		oa, err := filepath.Abs(op)
		if err == nil && filepath.Clean(pa) == filepath.Clean(oa) {
			return common.Usagef("--perf-report and --%s must name different files", other.flag)
		}
	}
	return nil
}

package cmd

import (
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/sqlfuzz"
)

// newSqlfuzzCmpCmd builds `imex sqlfuzz cmp`: read two run reports, align their
// cases, compare results row by row in order, and write a difference analysis.
func newSqlfuzzCmpCmd() *cobra.Command {
	cfg := config.NewSqlfuzzCmpConfig()
	cmd := &cobra.Command{
		Use:   "cmp",
		Short: "Compare two sqlfuzz run reports and analyse differences",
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
the right side took at least N times the left side as a perf note; it does not
by itself change the same/diff verdict.

  imex sqlfuzz cmp --left-report ./left.jsonl --right-report ./right.jsonl \
    --show-same --fail-on-diff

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
	f.BoolP("help", "?", false, "help for cmp")
	f.StringVar(&cfg.LeftReport, "left-report", "", "Left side's JSONL report from sqlfuzz run (required)")
	f.StringVar(&cfg.RightReport, "right-report", "", "Right side's JSONL report from sqlfuzz run (required)")
	f.StringVarP(&cfg.Output, "output", "o", "", "Write the analysis to this file (default: stdout)")
	f.BoolVar(&cfg.NoOverwrite, "no-overwrite", false, "Refuse to overwrite an existing output file")
	f.BoolVar(&cfg.ShowSame, "show-same", false, "List matching statements too, not just differences")
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false, "Exit 3 when any difference is found (CI gate)")
	f.Float64Var(&cfg.LatencyRatio, "latency-ratio", 0, "Flag statements where right took >= N times left as a perf note (0 = off)")
	f.StringVarP(&messagesPath, "messages", "m", "", "Log/error file; the analysis still goes to stdout or --output")
	f.StringVar(&logFormat, "log-format", "console", "Log layout: console or text; also IMEX_LOG_FORMAT")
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

	result := sqlfuzz.CompareReports(left, right, cfg.LatencyRatio)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := sqlfuzz.RenderCompare(sink, result, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to write analysis")
	}
	if err := sink.Flush(); err != nil {
		return err
	}

	common.Logger.Info("sqlfuzz cmp completed", "same", result.Same, "different", result.Diff)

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
	if err := validateDistinctPaths("output", cfg.Output, true); err != nil {
		return err
	}
	return nil
}

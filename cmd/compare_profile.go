package cmd

import (
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/profile"
)

// newCompareProfileCmd builds `imex compare profile`: a pure file-to-file
// comparison of two data profiles from `imex profile`. It dials no database.
func newCompareProfileCmd() *cobra.Command {
	cfg := config.NewProfileCompareConfig()
	cmd := &cobra.Command{
		Use:     "profile",
		Aliases: []string{"prof"},
		Short:   "Compare two data profiles (offline, file to file)",
		Long: `Compare two data profiles taken with ` + "`imex profile`" + ` and report where
the migrated data differs. This subcommand reads files only; it connects to no
database.

  imex profile -t users -D db1 ... -o before.prof.jsonl
  imex profile -t users -D db2 ... -o after.prof.jsonl
  imex compare profile before.prof.jsonl after.prof.jsonl --fail-on-diff

Tables are matched by name and columns by name. Reported fields include row
count, per-column null/distinct counts, min/max, maximum length and the encoding
sentinels (U+FFFD, NUL bytes, invalid UTF-8). A column or table present on only
one side is reported as absent on the other. The report goes to stdout, or
--output when named; --show-same includes unchanged tables and --fail-on-diff
exits 3 when any difference is found.`,
		Args:         exactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg.Left, cfg.Right = args[0], args[1]
			return runCompareProfile(cmd, cfg)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&cfg.Output, "output", "o", "", "Write the report to this file (default: stdout)")
	f.BoolVar(&cfg.NoOverwrite, "no-overwrite", false, "Refuse to overwrite an existing --output file")
	f.BoolVar(&cfg.ShowSame, "show-same", false, "Also list unchanged tables")
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false, "Exit with code 3 when any difference is found")
	f.StringVarP(&messagesPath, "messages", "m", "", "Log/error file; the report still goes to stdout or --output")
	f.StringVar(&logFormat, "log-format", "console", "Log layout: console or text; also IMEX_LOG_FORMAT")
	return cmd
}

func runCompareProfile(cmd *cobra.Command, cfg *config.ProfileCompareConfig) error {
	if strings.TrimSpace(cfg.Left) == "" || strings.TrimSpace(cfg.Right) == "" {
		return common.Usagef("both profile paths are required")
	}
	if err := validateDistinctPaths("output", cfg.Output, true); err != nil {
		return err
	}
	common.InitLogger("info")

	left, err := profile.Read(cfg.Left)
	if err != nil {
		return errors.Wrapf(err, "failed to read left profile %s", cfg.Left)
	}
	right, err := profile.Read(cfg.Right)
	if err != nil {
		return errors.Wrapf(err, "failed to read right profile %s", cfg.Right)
	}
	rep := profile.CompareProfiles(left, right)
	common.Logger.Info("compare profile completed",
		"changed", rep.Counts.Changed, "only-left", rep.Counts.OnlyLeft,
		"only-right", rep.Counts.OnlyRight, "same", rep.Counts.Same)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := profile.Render(sink, rep, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to render profile report")
	}
	if err := sink.Flush(); err != nil {
		return errors.Wrap(err, "failed to write profile report")
	}
	if !rep.Same && cfg.FailOnDiff {
		return &common.DifferencesError{Diff: rep.Counts.Changed + rep.Counts.OnlyLeft + rep.Counts.OnlyRight}
	}
	return nil
}

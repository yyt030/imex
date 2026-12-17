package cmd

import (
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/catalog"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// newCompareCatalogCmd builds `imex compare catalog`: a pure file-to-file
// comparison of two snapshots produced by `imex catalog snapshot`. Unlike every
// other compare subcommand it dials no database — both inputs are JSONL files,
// which is what makes before/after-upgrade comparison possible offline.
func newCompareCatalogCmd() *cobra.Command {
	cfg := config.NewCatalogCompareConfig()
	cmd := &cobra.Command{
		Use:     "catalog",
		Aliases: []string{"cat"},
		Short:   "Compare two catalog snapshots (offline, file to file)",
		Long: `Compare two catalog snapshots taken with ` + "`imex catalog snapshot`" + ` and
report what changed between them. This subcommand reads files only; it connects
to no database.

  imex catalog snapshot -E mysql -h db -D mydb -p pw -o before.json
  # ... upgrade ...
  imex catalog snapshot -E mysql -h db -D mydb -p pw -o after.json
  imex compare catalog before.json after.json --fail-on-diff

Objects are matched on (kind, schema, name). Each is classified as added,
removed, definition-changed, attributes-changed or same. Definitions are
normalised line by line (whitespace, keyword case and trailing semicolons are
ignored), the same way the other compare definition commands work. Volatile
attributes recorded at capture time (row counts, sizes, last-executed time) are
excluded from the attribute comparison.

The report goes to stdout, or --output when named. --show-same lists unchanged
objects too. With --fail-on-diff any change exits 3 for CI gating.`,
		Args:         exactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg.Left, cfg.Right = args[0], args[1]
			return runCompareCatalog(cmd, cfg)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&cfg.Output, "output", "o", "", "Write the report to this file (default: stdout)")
	f.BoolVar(&cfg.NoOverwrite, "no-overwrite", false, "Refuse to overwrite an existing --output file")
	f.BoolVar(&cfg.ShowSame, "show-same", false, "Also list unchanged objects")
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false, "Exit with code 3 when any object changed")
	f.StringVarP(&messagesPath, "messages", "m", "", "Log/error file; the report still goes to stdout or --output")
	f.StringVar(&logFormat, "log-format", "console", "Log layout: console or text; also IMEX_LOG_FORMAT")
	return cmd
}

func runCompareCatalog(cmd *cobra.Command, cfg *config.CatalogCompareConfig) error {
	if err := validateCatalogCompareConfig(cfg); err != nil {
		return err
	}
	common.InitLogger("info")

	left, err := catalog.Read(cfg.Left)
	if err != nil {
		return errors.Wrapf(err, "failed to read left snapshot %s", cfg.Left)
	}
	right, err := catalog.Read(cfg.Right)
	if err != nil {
		return errors.Wrapf(err, "failed to read right snapshot %s", cfg.Right)
	}

	rep := catalog.CompareSnapshots(left, right)
	common.Logger.Info("compare catalog completed",
		"added", rep.Counts.Added, "removed", rep.Counts.Removed,
		"def-changed", rep.Counts.DefChanged, "attrs-changed", rep.Counts.AttrsChanged,
		"same", rep.Counts.Same)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := catalog.Render(sink, rep, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to render catalog report")
	}
	if err := sink.Flush(); err != nil {
		return errors.Wrap(err, "failed to write catalog report")
	}
	if !rep.Same && cfg.FailOnDiff {
		return &common.DifferencesError{Diff: rep.Counts.Diff}
	}
	return nil
}

func validateCatalogCompareConfig(cfg *config.CatalogCompareConfig) error {
	if strings.TrimSpace(cfg.Left) == "" {
		return common.Usagef("--left snapshot is required (first positional argument)")
	}
	if strings.TrimSpace(cfg.Right) == "" {
		return common.Usagef("--right snapshot is required (second positional argument)")
	}
	if err := validateDistinctPaths("output", cfg.Output, true); err != nil {
		return err
	}
	return nil
}

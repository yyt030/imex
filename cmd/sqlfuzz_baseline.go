package cmd

import (
	"context"
	"fmt"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
	"github.com/imex/internal/compare"
	"github.com/imex/internal/config"
)

// newSqlfuzzBaselineCmd builds `imex sqlfuzz baseline` (alias `bl`): the
// stage-0 preflight check for a database upgrade. It compares the full-table
// data of one table on each side via canonical, order-independent digests —
// the exact same core as `compare data` — and answers a single question: are
// the two databases seeded with the same baseline data?
//
// This is deliberately a separate, connected command rather than a flag on
// compare/report: those two are pure offline file-to-file filters that never
// dial a database. A baseline check must read both databases, so it belongs to
// the connected half of the pipeline (like sample and run). Keeping it apart
// preserves that contract and lets CI gate on baseline consistency before any
// gen/run/cmp work is trusted.
func newSqlfuzzBaselineCmd() *cobra.Command {
	cfg := config.NewCompareConfig()
	cmd := &cobra.Command{
		Use:     "baseline",
		Aliases: []string{"bl"},
		Short:   "Verify both databases hold identical baseline table data (upgrade preflight)",
		Long: `Verify that two databases are seeded with identical baseline data before a
version-upgrade comparison. This is the stage-0 preflight that prevents false
differences: if the two sides start from different rows, every downstream
SQL difference is confounded by data drift rather than engine behaviour.

One table per side is compared via canonical, order-independent row digests —
the same core as ` + "`compare data`" + `. Rows are paired by name and values are
normalised by type family across engines; NULL stays distinct from empty. No
ORDER BY or primary key is needed and collation cannot create a false diff.
Use --ignore-columns to exclude volatile columns (timestamps, counters).

The left table is named by -E/-h/-P/-D/-u/-p plus -t/--table; the right by the
matching --to-* flags (also IMEX_TO_*). With --fail-on-diff the command exits 3
when the digests differ or the row counts differ, so CI can block the upgrade
before trusting any SQL comparison. The verdict goes to stdout, or --output.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSqlfuzzBaseline(cmd, cfg)
		},
	}
	// Reuse the complete two-sided connection/data flag set from compare data,
	// so DSN resolution, env vars and validation are byte-identical.
	registerCompareFlagsScoped(cmd, cfg, "help for sqlfuzz baseline", compareScopeData)
	return cmd
}

func runSqlfuzzBaseline(cmd *cobra.Command, cfg *config.CompareConfig) error {
	session, err := openCompareSession(cmd, cfg, "sqlfuzz baseline")
	if err != nil {
		return err
	}
	defer session.close()

	ignore := compare.IgnoreSpec{Columns: cfg.IgnoreColumns, Attrs: cfg.IgnoreAttrs}
	shared, err := compare.DigestColumns(session.leftTable, session.rightTable, ignore.Columns)
	if err != nil {
		return err
	}
	dataCtx, cancelData := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
	defer cancelData()
	leftDigest, err := compare.DigestTable(dataCtx, session.leftDB, string(session.leftEngine),
		cfg.Left.Database, cfg.LeftTable, shared)
	if err != nil {
		return errors.Wrap(err, "failed to digest left table")
	}
	rightDigest, err := compare.DigestTable(dataCtx, session.rightDB, string(session.rightEngine),
		cfg.Right.Database, cfg.RightTable, shared)
	if err != nil {
		return errors.Wrap(err, "failed to digest right table")
	}
	data := compare.CompareData(leftDigest, rightDigest)
	sharedNames := make([]string, len(shared))
	for i, c := range shared {
		sharedNames[i] = c.Name
	}
	data.Cols = sharedNames

	common.Logger.Info("sqlfuzz baseline digest",
		"shared-columns", len(shared), "left-rows", leftDigest.Rows,
		"right-rows", rightDigest.Rows, "consistent", data.Same)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := renderBaseline(sink, session.leftTable, session.rightTable, data); err != nil {
		return errors.Wrap(err, "failed to write baseline report")
	}
	if err := sink.Flush(); err != nil {
		return err
	}

	if cfg.FailOnDiff && !data.Same {
		return &common.DifferencesError{Diff: 1}
	}
	return nil
}

// renderBaseline renders the baseline verdict. It reuses compare.RenderData
// for the digest detail, then appends an explicit, human-readable conclusion
// that ties the result to the upgrade scenario (so a git-diff-style report is
// never mistaken for a version-compatibility finding).
func renderBaseline(out interface{ Write([]byte) (int, error) }, leftTable, rightTable compare.Table, data compare.DataComparison) error {
	if err := compare.RenderData(out, leftTable, rightTable, data); err != nil {
		return err
	}
	verdict := "一致"
	note := "基线数据一致，后续 SQL 差异可归因于版本变化。"
	if !data.Same {
		verdict = "不一致"
		note = "基线数据不一致：请先对齐两库数据，否则下游 SQL 差异不可归因于版本变化。"
	}
	_, err := fmt.Fprintf(out, "\n基线校验：%s\n结论：%s\n", verdict, note)
	return err
}

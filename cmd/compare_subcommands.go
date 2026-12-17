package cmd

import (
	"context"
	"database/sql"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/compare"
	"github.com/imex/internal/config"
)

// compareSession is the prepared two-sided state shared by the object and data
// subcommands: both connections are dialled, pings pass, and both catalogues
// are read. It deliberately mirrors the setup in runCompare so the subcommands
// inherit exactly the same connection/env/password/catalogue semantics as the
// bare `compare` command; only the comparison and rendering differ.
type compareSession struct {
	leftDB      *sql.DB
	rightDB     *sql.DB
	leftEngine  backend.Engine
	rightEngine backend.Engine
	leftTable   compare.Table
	rightTable  compare.Table
}

// openCompareSession resolves the two sides, dials and pings both databases,
// and reads both tables' catalogues. Callers own closing the two *sql.DB values.
// The label is used only in the config log line so each subcommand is named.
func openCompareSession(cmd *cobra.Command, cfg *config.CompareConfig, label string) (*compareSession, error) {
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Left)
	if err != nil {
		return nil, err
	}
	toConnEnv, err := applyToConnEnv(cmd.Flags(), cfg)
	if err != nil {
		return nil, err
	}
	connEnv.used = append(connEnv.used, toConnEnv.used...)

	leftEngine, err := parseEngine(cfg.Left.Engine)
	if err != nil {
		return nil, err
	}
	applyEnginePort(cmd, &cfg.Left, leftEngine)
	rightEngine, err := parseEngine(cfg.Right.Engine)
	if err != nil {
		return nil, err
	}
	applyToEnginePort(cmd, &cfg.Right, rightEngine)
	if err := resolveConnectionAddrs(&cfg.Right); err != nil {
		return nil, err
	}
	if err := validateCompareConfig(cfg); err != nil {
		return nil, err
	}

	leftPassword, err := common.ResolvePassword(cfg.Left.Password)
	if err != nil {
		return nil, errors.Wrap(err, "failed to resolve left password")
	}
	cfg.Left.Password = leftPassword
	rightPassword, err := common.ResolvePassword(cfg.Right.Password)
	if err != nil {
		return nil, errors.Wrap(err, "failed to resolve right password")
	}
	cfg.Right.Password = rightPassword

	common.InitLogger(cfg.Left.LogLevel)
	logConnEnv(connEnv)
	common.Logger.Info(label+" config",
		"left-engine", cfg.Left.Engine, "left-database", cfg.Left.Database, "left-table", cfg.LeftTable,
		"right-engine", cfg.Right.Engine, "right-database", cfg.Right.Database, "right-table", cfg.RightTable)

	leftDB, err := openDatabase(leftEngine, &cfg.Left)
	if err != nil {
		return nil, errors.Wrap(err, "failed to connect to left database")
	}
	pingCtx, cancelPing := context.WithTimeout(cmd.Context(), cfg.Left.ConnectTimeout)
	defer cancelPing()
	if err := common.PingWithRetry(pingCtx, leftDB, backend.Must(leftEngine).TransientError); err != nil {
		leftDB.Close()
		return nil, err
	}

	rightDB := leftDB
	if !sameConnection(leftEngine, &cfg.Left, rightEngine, &cfg.Right) {
		rightDB, err = openDatabase(rightEngine, &cfg.Right)
		if err != nil {
			leftDB.Close()
			return nil, errors.Wrap(err, "failed to connect to right database")
		}
		rightPingCtx, cancelRightPing := context.WithTimeout(cmd.Context(), cfg.Left.ConnectTimeout)
		defer cancelRightPing()
		if err := common.PingWithRetry(rightPingCtx, rightDB, backend.Must(rightEngine).TransientError); err != nil {
			leftDB.Close()
			rightDB.Close()
			return nil, err
		}
	}

	queryCtx, cancelQuery := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
	defer cancelQuery()
	leftTable, err := compare.ReadTable(queryCtx, leftDB, string(leftEngine), cfg.Left.Database, cfg.LeftTable)
	if err != nil {
		leftDB.Close()
		if rightDB != leftDB {
			rightDB.Close()
		}
		return nil, errors.Wrap(err, "failed to read left table")
	}
	rightTable, err := compare.ReadTable(queryCtx, rightDB, string(rightEngine), cfg.Right.Database, cfg.RightTable)
	if err != nil {
		leftDB.Close()
		if rightDB != leftDB {
			rightDB.Close()
		}
		return nil, errors.Wrap(err, "failed to read right table")
	}

	return &compareSession{
		leftDB:      leftDB,
		rightDB:     rightDB,
		leftEngine:  leftEngine,
		rightEngine: rightEngine,
		leftTable:   leftTable,
		rightTable:  rightTable,
	}, nil
}

// close releases both connections, tolerating the shared-connection case where
// leftDB and rightDB are the same handle.
func (s *compareSession) close() {
	if s.rightDB != nil && s.rightDB != s.leftDB {
		s.rightDB.Close()
	}
	if s.leftDB != nil {
		s.leftDB.Close()
	}
}

// registerCompareObjectFlags installs the structure-only flag set. --data is
// deliberately absent: the data comparison belongs to `compare data`, and an
// absent flag is a clear "unknown flag" error rather than a silent no-op.
func registerCompareObjectFlags(cmd *cobra.Command, cfg *config.CompareConfig) {
	registerCompareFlagsScoped(cmd, cfg, "help for compare object", compareScopeObject)
}

// newCompareObjectCmd builds `imex compare object` (alias `obj`): the structural
// half of the bare compare, with no data digest. It is the explicit long-form
// spelling of the legacy `imex compare` structure comparison.
func newCompareObjectCmd() *cobra.Command {
	cfg := config.NewCompareConfig()
	cmd := &cobra.Command{
		Use:     "object",
		Aliases: []string{"obj"},
		Short:   "Compare two tables' structure (attributes, columns, keys, indexes)",
		Long: `Compare the structure of two tables and print their differences — the
structural half of ` + "`imex compare`" + `, with no data digest.

The left table is named by -E/-h/-P/-u/-p/-D plus -t/--table; the right by the
matching --to-* flags (also IMEX_TO_*, with the same explicit-flag > env > default
rule). The two tables may live on the same server, different databases, or
different engines.

Columns are paired by name; types are compared strictly (family, sub-type and
width). Each difference is graded diff (a real structural change) or word (the
same concept spelled differently across engines). --show-same adds matching
fields to the view; --ignore-columns and --ignore-attrs hide known harmless
fields and leave the counts and --fail-on-diff decision too. With --fail-on-diff
a report containing a real diff exits 3 for CI gating.

The report goes to stdout, or --output when named.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompareObject(cmd, cfg)
		},
	}
	registerCompareObjectFlags(cmd, cfg)
	return cmd
}

func runCompareObject(cmd *cobra.Command, cfg *config.CompareConfig) error {
	session, err := openCompareSession(cmd, cfg, "compare object")
	if err != nil {
		return err
	}
	defer session.close()

	report := compare.Compare(session.leftTable, session.rightTable)
	ignore := compare.IgnoreSpec{Columns: cfg.IgnoreColumns, Attrs: cfg.IgnoreAttrs}
	if len(ignore.Columns) > 0 || len(ignore.Attrs) > 0 {
		common.Logger.Warn("compare ignore list active; matched fields omitted from report",
			"columns", ignore.Columns, "attrs", ignore.Attrs)
		report = report.WithIgnore(ignore)
	}

	common.Logger.Info("compare object completed",
		"same", report.Same, "word", report.Counts.Word, "diff", report.Counts.Diff)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := compare.Render(sink, report, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to render report")
	}
	if err := sink.Flush(); err != nil {
		return err
	}
	if cfg.FailOnDiff && report.Counts.Diff > 0 {
		return &common.DifferencesError{Diff: report.Counts.Diff}
	}
	return nil
}

// newCompareDataCmd builds `imex compare data`: the full-table data-digest half
// of the bare compare's --data flag, but as a standalone report with its own
// verdict. It shares connection/catalogue setup with object and the bare command.
func newCompareDataCmd() *cobra.Command {
	cfg := config.NewCompareConfig()
	cmd := &cobra.Command{
		Use:   "data",
		Short: "Compare two tables' full-table data digests (order-independent)",
		Long: `Compare the full-table data of two tables via canonical, order-independent
row digests — the data half of ` + "`imex compare --data`" + `, as a standalone report.

The left table is named by -E/-h/-P/-u/-p/-D plus -t/--table; the right by the
matching --to-* flags (also IMEX_TO_*, with the same explicit-flag > env > default
rule). The two tables may live on different engines.

Both tables are scanned in full. Columns are paired by name and values are
normalised by type family (integer, decimal, float, bool, text, binary,
temporal) so equivalent values hash alike across engines; NULL stays distinct
from empty. No ORDER BY or primary key is needed and collation cannot create a
false diff. Only columns present on both sides take part; --ignore-columns drops
a column from the digest. This reads rows, so it costs a full scan on each side.

With --fail-on-diff unequal digests (or a row-count change) exit 3 for CI gating.
The report goes to stdout, or --output when named.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompareData(cmd, cfg)
		},
	}
	registerCompareDataFlags(cmd, cfg)
	return cmd
}

// registerCompareDataFlags installs the shared connection/report flags but drops
// the structure-only switches: --header and --ignore-attrs do not apply to a
// digest, and --data is redundant on a command that only compares data.
func registerCompareDataFlags(cmd *cobra.Command, cfg *config.CompareConfig) {
	registerCompareFlagsScoped(cmd, cfg, "help for compare data", compareScopeData)
}

func runCompareData(cmd *cobra.Command, cfg *config.CompareConfig) error {
	session, err := openCompareSession(cmd, cfg, "compare data")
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

	common.Logger.Info("compare data digest",
		"shared-columns", len(shared), "left-rows", leftDigest.Rows,
		"right-rows", rightDigest.Rows, "same", data.Same)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := compare.RenderData(sink, session.leftTable, session.rightTable, data); err != nil {
		return errors.Wrap(err, "failed to render data report")
	}
	if err := sink.Flush(); err != nil {
		return err
	}
	if cfg.FailOnDiff && !data.Same {
		return &common.DifferencesError{Diff: 1}
	}
	return nil
}

package cmd

import (
	"context"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/compare"
	"github.com/imex/internal/config"
)

// newCompareCmd builds `imex compare`: read two tables' structure from their
// catalogues and report how they differ. The left side shares the connection
// contract with every other command (-E/-h/-P/-u/-p/-D plus IMEX_*); the right
// side carries its own --to-* flags because both ends can be on different
// engines, hosts or databases.
func newCompareCmd() *cobra.Command {
	cfg := config.NewCompareConfig()
	cmd := &cobra.Command{
		Use:     "compare",
		Aliases: []string{"cmp"},
		Short:   "Compare the structure of two tables (table attributes, columns, keys, indexes)",
		Long: `Compare the structure of two tables and print their differences.

The left table is named by -E/-h/-P/-u/-p/-D plus -t/--table, exactly like the
other read commands; the right table uses the matching --to-* flags. The two
tables may live on the same server, in different databases, or on different
engines entirely.

  imex compare -E mysql -h 127.0.0.1 -D db1 -t users \
    --to-engine pg --to-host 127.0.0.1 --to-port 5432 \
    --to-user u --to-password pw --to-database db2 --to-table users

Every --to-* option can also be supplied by an IMEX_TO_* variable (IMEX_TO_ENGINE,
IMEX_TO_HOST, IMEX_TO_PORT, IMEX_TO_USER, IMEX_TO_PASSWORD, IMEX_TO_DATABASE,
IMEX_TO_TABLE), with the same explicit-flag > env > default rule as the left
side. The two env sets are independent: a right-side variable never falls back
to its left-side counterpart.

Table-level charset, collation and comment are compared first. Each engine
reports a different subset, so a blank or a cross-engine difference in these
attributes is graded "word", while two different values on the same engine
are a real "diff".

Columns are paired by name; types are compared strictly (family, sub-type and
declared width must all agree). Each difference is graded: "diff" is a real
structural change, "word" is the same concept spelled differently by the two
engines (MySQL INT against PG integer). Under the strict contract both count
as differences. Index key columns are compared in order.

The report goes to stdout, or to --output when named. --messages only takes
the command log and the errors, never the report.

The report lists differences only by default. With --show-same it also lists
the fields that match, so the whole comparison can be audited field by field;
the summary counts and the --fail-on-diff decision are unchanged either way.

Known harmless differences can be hidden with --ignore-columns (a column name,
case-insensitive; the whole column is skipped) or --ignore-attrs (charset,
collation, comment, default, extra, key, name, nullable, type; skipped on
every object). Ignored fields leave the counts and --fail-on-diff decision too,
so a typo in an attribute name is a usage error and the active lists are
logged at WARN.

With --data the command additionally scans both tables in full and compares a
canonical, order-independent digest of every row: columns are paired by name,
values normalised by type family (integer, decimal, float, bool, text, binary,
temporal) so equivalent values in different engines hash alike, and NULL is
kept distinct from empty. It needs no ORDER BY or primary key and does not
depend on engine collation. Only columns present on both sides take part;
--ignore-columns drops a column from the digest too. This reads rows, not just
the catalogue, so it costs a full scan on each side.

By default the command exits 0 whether or not differences are found. With
--fail-on-diff it exits 3 when the report contains at least one real "diff"
(row-level spelling "word" differences alone never trigger it), so a CI job
can gate on structural drift. The report is still written in full.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompare(cmd, cfg)
		},
	}
	registerCompareFlags(cmd, cfg)
	return cmd
}

func registerCompareFlags(cmd *cobra.Command, cfg *config.CompareConfig) {
	f := cmd.Flags()

	// --- left side: the shared connection set, plus -t/--table and output ---
	registerConnFlags(f, &cfg.Left, connFlagOpts{
		HelpLabel:         "help for compare",
		DatabaseUsage:     "Database of the left table (also IMEX_DATABASE)",
		CharsetTarget:     &cfg.Left.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset for the left table",
		MessagesUsage:     "Log/error file; result still goes to stdout or --output; nothing on screen",
		OutputTarget:      &cfg.Output,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the report to this file (default: stdout)",
	})
	f.StringVarP(&cfg.LeftTable, "table", "t", "", "Left table to compare")
	f.StringVar(&cfg.Header, "header", string(config.HeaderOn), "Include the header row (on/off)")
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false,
		"Exit with code 3 when real structural diffs are found (word-level spelling differences do not count)")
	f.BoolVar(&cfg.ShowSame, "show-same", false,
		"Also list fields that match (default: differences only)")
	f.StringSliceVar(&cfg.IgnoreColumns, "ignore-columns", nil,
		"Skip columns (case-insensitive, comma-separated or repeatable)")
	f.StringSliceVar(&cfg.IgnoreAttrs, "ignore-attrs", nil,
		"Skip attrs: "+strings.Join(compare.ValidAttrs, ","))
	f.BoolVar(&cfg.Data, "data", false,
		"Also compare full-table data digests (canonical, order-independent)")

	// --- right side: symmetric --to-* flags (no shorthands; -h/-P/-u/-p/-D/-t
	// are already taken by the left side) ---
	f.StringVar(&cfg.Right.Engine, "to-engine", "", "Engine of the right table (required): "+strings.Join(backend.Engines(), ", ")+"; also IMEX_TO_ENGINE")
	f.StringVar(&cfg.Right.Host, "to-host", "127.0.0.1", "Host of the right table (also IMEX_TO_HOST)")
	f.Var(portSpecValueFor(&cfg.Right), "to-port", "Port of the right table (also IMEX_TO_PORT)")
	f.StringVar(&cfg.Right.User, "to-user", "root", "Username for the right table (also IMEX_TO_USER)")
	f.StringVar(&cfg.Right.Password, "to-password", "", "Password for the right table (also IMEX_TO_PASSWORD)")
	f.StringVar(&cfg.Right.Database, "to-database", "", "Database of the right table (required; also IMEX_TO_DATABASE)")
	f.StringVar(&cfg.RightTable, "to-table", "", "Right table to compare (required; also IMEX_TO_TABLE)")
	f.StringVar(&cfg.Right.DefaultCharset, "to-default-charset", config.DefaultCharset,
		"Connection charset for the right table")
}

// portSpecValueFor adapts portSpecValue to a specific Config. The shared
// portSpecValue binds a whole Config so the help can say "int" while Set
// accepts a comma list; the right side needs the same behaviour on its own
// Config, so it gets a dedicated binding.
func portSpecValueFor(c *config.Config) *portSpecValue {
	v := portSpecValue{cfg: c}
	return &v
}

func runCompare(cmd *cobra.Command, cfg *config.CompareConfig) error {
	// Resolve the two env sets. The left side reads IMEX_*; the right side reads
	// its own IMEX_TO_* mirror (cmd/conn_env.go). They are never mixed: a
	// cross-engine compare must dial two independent endpoints, so the right
	// side does not fall back to the left side's variables.
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Left)
	if err != nil {
		return err
	}
	toConnEnv, err := applyToConnEnv(cmd.Flags(), cfg)
	if err != nil {
		return err
	}
	connEnv.used = append(connEnv.used, toConnEnv.used...)
	leftEngine, err := parseEngine(cfg.Left.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Left, leftEngine)
	if err := validateCompareConfig(cfg); err != nil {
		return err
	}
	rightEngine, err := parseEngine(cfg.Right.Engine)
	if err != nil {
		return err
	}
	// Give the right engine its own default port instead of the left side's
	// 3306 seed. applyToEnginePort (cmd/engine.go) keeps the left side's
	// "explicit --to-port > IMEX_TO_PORT > engine default" rule, so an env
	// supplied port is never replaced by the engine default.
	applyToEnginePort(cmd, &cfg.Right, rightEngine)
	if err := resolveConnectionAddrs(&cfg.Right); err != nil {
		return err
	}

	leftPassword, err := common.ResolvePassword(cfg.Left.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve left password")
	}
	cfg.Left.Password = leftPassword
	rightPassword, err := common.ResolvePassword(cfg.Right.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve right password")
	}
	cfg.Right.Password = rightPassword

	common.InitLogger(cfg.Left.LogLevel)
	logConnEnv(connEnv)
	common.Logger.Info("compare config",
		"left-engine", cfg.Left.Engine, "left-database", cfg.Left.Database, "left-table", cfg.LeftTable,
		"right-engine", cfg.Right.Engine, "right-database", cfg.Right.Database, "right-table", cfg.RightTable,
	)

	leftDB, err := openDatabase(leftEngine, &cfg.Left)
	if err != nil {
		return errors.Wrap(err, "failed to connect to left database")
	}
	defer leftDB.Close()

	// Same deadline guard as list/show/exec: see the note in runList. Without a
	// cancellable context the Dameng driver never interrupts a stuck handshake
	// or catalog read. Ping the left connection with the same retry/WARN/timeout
	// log shape every other read command uses.
	pingCtx, cancelPing := context.WithTimeout(cmd.Context(), cfg.Left.ConnectTimeout)
	defer cancelPing()
	if err := common.PingWithRetry(pingCtx, leftDB, backend.Must(leftEngine).TransientError); err != nil {
		return err
	}

	var rightDB = leftDB
	if !sameConnection(leftEngine, &cfg.Left, rightEngine, &cfg.Right) {
		rightDB, err = openDatabase(rightEngine, &cfg.Right)
		if err != nil {
			return errors.Wrap(err, "failed to connect to right database")
		}
		defer rightDB.Close()
		// The right side may be a different server with its own dialect, so it
		// gets its own bounded ping using the right engine's transient verdict.
		// There is no --to-connect-timeout flag: the single --connect-timeout
		// knob bounds both pings, just as it bounds the single ping elsewhere.
		rightPingCtx, cancelRightPing := context.WithTimeout(cmd.Context(), cfg.Left.ConnectTimeout)
		defer cancelRightPing()
		if err := common.PingWithRetry(rightPingCtx, rightDB, backend.Must(rightEngine).TransientError); err != nil {
			return err
		}
	}

	queryCtx, cancelQuery := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
	defer cancelQuery()
	leftTable, err := compare.ReadTable(queryCtx, leftDB, string(leftEngine), cfg.Left.Database, cfg.LeftTable)
	if err != nil {
		return errors.Wrap(err, "failed to read left table")
	}
	rightTable, err := compare.ReadTable(queryCtx, rightDB, string(rightEngine), cfg.Right.Database, cfg.RightTable)
	if err != nil {
		return errors.Wrap(err, "failed to read right table")
	}

	report := compare.Compare(leftTable, rightTable)
	ignore := compare.IgnoreSpec{Columns: cfg.IgnoreColumns, Attrs: cfg.IgnoreAttrs}
	if len(ignore.Columns) > 0 || len(ignore.Attrs) > 0 {
		// A trimmed report must be auditable: log the exact lists at WARN so a
		// CI gate cannot be silently weakened by a stale ignore entry.
		common.Logger.Warn("compare ignore list active; matched fields omitted from report",
			"columns", ignore.Columns, "attrs", ignore.Attrs)
		report = report.WithIgnore(ignore)
	}
	// --data reads every row on both sides. The structural report is already
	// built; the data digest is appended as an extra block and folded into Same
	// and --fail-on-diff, so a CI gate cannot pass on identical schemas with
	// different rows. It reuses the two connections above under a fresh bounded
	// deadline, scoped to the shared columns after --ignore-columns.
	if cfg.Data {
		shared, err := compare.DigestColumns(leftTable, rightTable, ignore.Columns)
		if err != nil {
			return err
		}
		dataCtx, cancelData := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
		defer cancelData()
		leftDigest, err := compare.DigestTable(dataCtx, leftDB, string(leftEngine), cfg.Left.Database, cfg.LeftTable, shared)
		if err != nil {
			return errors.Wrap(err, "failed to digest left table")
		}
		rightDigest, err := compare.DigestTable(dataCtx, rightDB, string(rightEngine), cfg.Right.Database, cfg.RightTable, shared)
		if err != nil {
			return errors.Wrap(err, "failed to digest right table")
		}
		data := compare.CompareData(leftDigest, rightDigest)
		sharedNames := make([]string, len(shared))
		for i, c := range shared {
			sharedNames[i] = c.Name
		}
		data.Cols = sharedNames
		report.Data = &data
		// report.Same stays structural; the data verdict is carried by Data.Same
		// and rendered on its own line. --fail-on-diff reads either one.
		common.Logger.Info("compare data digest",
			"shared-columns", len(shared), "left-rows", leftDigest.Rows,
			"right-rows", rightDigest.Rows, "same", data.Same)
	}

	common.Logger.Info("compare completed",
		"same", report.Same, "word", report.Counts.Word, "diff", report.Counts.Diff)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := compare.Render(sink, report, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to render report")
	}
	if err := sink.Flush(); err != nil {
		return err
	}
	// The report is already on its way out; only now signal CI. Real diffs
	// (not word-level spelling differences) and unequal data digests with
	// --fail-on-diff produce exit code 3 via common.DifferencesError.
	dataDiff := 0
	if report.Data != nil && !report.Data.Same {
		dataDiff = 1
	}
	if cfg.FailOnDiff && (report.Counts.Diff > 0 || dataDiff > 0) {
		return &common.DifferencesError{Diff: report.Counts.Diff + dataDiff}
	}
	return nil
}

func validateCompareConfig(cfg *config.CompareConfig) error {
	if err := applyHeader(cfg.Header, &cfg.NoColNames); err != nil {
		return err
	}
	if err := validateIgnoreAttrs(cfg.IgnoreAttrs); err != nil {
		return err
	}
	// Left side, in the same order every other command validates.
	if strings.TrimSpace(cfg.LeftTable) == "" {
		return common.Usagef("--table is required (left table)")
	}
	if strings.TrimSpace(cfg.Left.Host) == "" {
		return common.Usagef("--host is required")
	}
	if strings.TrimSpace(cfg.Left.User) == "" {
		return common.Usagef("--user is required")
	}
	if cfg.Left.Password == "" {
		return common.Usagef("--password is required (or set IMEX_PASSWORD)")
	}
	if strings.TrimSpace(cfg.Left.Database) == "" {
		return common.Usagef("--database is required (left table)")
	}
	// Right side, mirrored with --to- prefixes.
	if strings.TrimSpace(cfg.Right.Engine) == "" {
		return common.Usagef("--to-engine is required")
	}
	if strings.TrimSpace(cfg.RightTable) == "" {
		return common.Usagef("--to-table is required (right table)")
	}
	if strings.TrimSpace(cfg.Right.Host) == "" {
		return common.Usagef("--to-host is required")
	}
	if strings.TrimSpace(cfg.Right.User) == "" {
		return common.Usagef("--to-user is required")
	}
	if cfg.Right.Password == "" {
		return common.Usagef("--to-password is required")
	}
	if strings.TrimSpace(cfg.Right.Database) == "" {
		return common.Usagef("--to-database is required")
	}
	if err := resolveConnectionAddrs(&cfg.Left); err != nil {
		return err
	}
	if err := validatePort(cfg.Left.Port); err != nil {
		return err
	}
	if err := validatePort(cfg.Right.Port); err != nil {
		return err
	}
	if err := validatePositiveDuration("connect-timeout", cfg.Left.ConnectTimeout); err != nil {
		return err
	}
	if err := validatePositiveDuration("socket-read-timeout", cfg.Left.SocketReadTimeout); err != nil {
		return err
	}
	if err := validateLogLevel(string(cfg.Left.LogLevel)); err != nil {
		return err
	}
	return validateDistinctPaths("output", cfg.Output, true)
}

// validateIgnoreAttrs rejects unknown attribute names so a typo cannot silently
// leave a real difference in the report while the operator believes it was
// ignored. Column names are deliberately not validated: a column may legitimately
// exist on only one side, and dropping it is still a well-defined operation.
func validateIgnoreAttrs(attrs []string) error {
	for _, a := range attrs {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if !compare.IsValidAttr(a) {
			return common.Usagef("invalid --ignore-attrs %q: must be one of %s",
				a, strings.Join(compare.ValidAttrs, ", "))
		}
	}
	return nil
}

// sameConnection reports whether both sides dial the same server/database, in
// which case one *sql.DB serves both reads. It uses the first resolved address
// of each side; the compare catalogues are read on one connection each.
func sameConnection(le backend.Engine, lc *config.Config, re backend.Engine, rc *config.Config) bool {
	if le != re || lc.Database != rc.Database {
		return false
	}
	if len(lc.Addrs) == 0 && len(rc.Addrs) == 0 {
		return lc.Host == rc.Host && lc.Port == rc.Port
	}
	if len(lc.Addrs) != len(rc.Addrs) {
		return false
	}
	for i := range lc.Addrs {
		if lc.Addrs[i] != rc.Addrs[i] {
			return false
		}
	}
	return true
}

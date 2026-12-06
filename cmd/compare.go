package cmd

import (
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
		Short:   "Compare the structure of two tables (columns, keys, indexes)",
		Long: `Compare the structure of two tables and print their differences.

The left table is named by -E/-h/-P/-u/-p/-D plus -t/--table, exactly like the
other read commands; the right table uses the matching --to-* flags. The two
tables may live on the same server, in different databases, or on different
engines entirely.

  imex compare -E mysql -h 127.0.0.1 -D db1 -t users \
    --to-engine pg --to-host 127.0.0.1 --to-port 5432 \
    --to-user u --to-password pw --to-database db2 --to-table users

Columns are paired by name; types are compared strictly (family, sub-type and
declared width must all agree). Each difference is graded: "diff" is a real
structural change, "word" is the same concept spelled differently by the two
engines (MySQL INT against PG integer). Under the strict contract both count
as differences. Index key columns are compared in order.

The report goes to stdout, or to --output when named. --messages only takes
the command log and the errors, never the report.`,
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

	// --- right side: symmetric --to-* flags (no shorthands; -h/-P/-u/-p/-D/-t
	// are already taken by the left side) ---
	f.StringVar(&cfg.Right.Engine, "to-engine", "", "Engine of the right table (required): "+strings.Join(backend.Engines(), ", "))
	f.StringVar(&cfg.Right.Host, "to-host", "127.0.0.1", "Host of the right table")
	f.Var(portSpecValueFor(&cfg.Right), "to-port", "Port of the right table")
	f.StringVar(&cfg.Right.User, "to-user", "root", "Username for the right table")
	f.StringVar(&cfg.Right.Password, "to-password", "", "Password for the right table")
	f.StringVar(&cfg.Right.Database, "to-database", "", "Database of the right table (required)")
	f.StringVar(&cfg.RightTable, "to-table", "", "Right table to compare (required)")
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
	// Resolve IMEX_* fill-in for the left side only. The right side is named by
	// --to-* flags on purpose: it must never inherit the left side's env vars.
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Left)
	if err != nil {
		return err
	}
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
	// An untouched --to-port leaves PortSpec empty; give the right engine its
	// own default port instead of the left side's 3306 seed. An explicitly
	// typed port (including 3306) has a non-empty PortSpec and is left alone.
	if cfg.Right.PortSpec == "" {
		cfg.Right.Port = backend.Must(rightEngine).DefaultPort()
	}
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

	var rightDB = leftDB
	if !sameConnection(leftEngine, &cfg.Left, rightEngine, &cfg.Right) {
		rightDB, err = openDatabase(rightEngine, &cfg.Right)
		if err != nil {
			return errors.Wrap(err, "failed to connect to right database")
		}
		defer rightDB.Close()
	}

	ctx := cmd.Context()
	leftTable, err := compare.ReadTable(ctx, leftDB, string(leftEngine), cfg.Left.Database, cfg.LeftTable)
	if err != nil {
		return errors.Wrap(err, "failed to read left table")
	}
	rightTable, err := compare.ReadTable(ctx, rightDB, string(rightEngine), cfg.Right.Database, cfg.RightTable)
	if err != nil {
		return errors.Wrap(err, "failed to read right table")
	}

	report := compare.Compare(leftTable, rightTable)
	common.Logger.Info("compare completed",
		"same", report.Same, "word", report.Counts.Word, "diff", report.Counts.Diff)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := compare.Render(sink, report); err != nil {
		return errors.Wrap(err, "failed to render report")
	}
	return sink.Flush()
}

func validateCompareConfig(cfg *config.CompareConfig) error {
	if err := applyHeader(cfg.Header, &cfg.NoColNames); err != nil {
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

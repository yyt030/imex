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

// newCompareVariablesCmd builds `imex compare variables`: read every
// server-level variable from two live databases and report where they differ.
// It inherits the `cmp` alias from its parent, so `imex cmp variables` resolves
// here too. Unlike compare table/data it needs no table or database — server
// variables are instance-level, so only the two connection sides matter.
func newCompareVariablesCmd() *cobra.Command {
	cfg := config.NewCompareConfig()
	cmd := &cobra.Command{
		Use:     "variables",
		Aliases: []string{"vars"},
		Short:   "Compare all server variables of two databases (live, byte-exact)",
		Long: `Read every server-level variable from two live databases and report
where they differ. Variables are compared literally: names pair by exact text
and values must be byte-equal to count as the same. Nothing is ignored or
normalised — a difference in one variable is reported even if the two engines
spell the same concept differently.

  imex compare variables -E mysql -h db1 -u root -p pw \
      --to-engine mysql --to-host db2 --to-user root --to-password pw

The left side is named by -E/-h/-P/-u/-p (and -D, optional: server variables are
instance-level); the right by the matching --to-* flags (also IMEX_TO_*, with
the same explicit-flag > env > default rule). The two sides may be different
engines, though variable names differ most across engines.

Each engine exposes its settings through its own catalogue: MySQL/MariaDB/
OceanBase via SHOW GLOBAL VARIABLES, PostgreSQL/GaussDB via pg_settings,
Dameng via V$PARAMETER, SQL Server via sys.configurations. Variables present
on only one side are reported as LEFT ONLY / RIGHT ONLY.

The report goes to stdout, or --output when named. With --show-same the matching
variables are listed too. With --fail-on-diff any difference exits 3 for CI
gating.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompareVariables(cmd, cfg)
		},
	}
	registerCompareVariablesFlags(cmd, cfg)
	return cmd
}

// registerCompareVariablesFlags installs the two connection sides plus the
// report-channel flags, but deliberately omits --table/--to-table, --header,
// --ignore-columns and --ignore-attrs: none of them apply to server variables.
func registerCompareVariablesFlags(cmd *cobra.Command, cfg *config.CompareConfig) {
	f := cmd.Flags()

	registerConnFlags(f, &cfg.Left, connFlagOpts{
		HelpLabel:         "help for compare variables",
		DatabaseUsage:     "Database of the left connection (optional; variables are instance-level)",
		CharsetTarget:     &cfg.Left.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset for the left connection",
		MessagesUsage:     "Log/error file; result still goes to stdout or --output; nothing on screen",
		OutputTarget:      &cfg.Output,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the report to this file (default: stdout)",
	})
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false,
		"Exit with code 3 when any server variable differs")
	f.BoolVar(&cfg.ShowSame, "show-same", false,
		"Also list variables that match (default: differences only)")

	// Right side: symmetric --to-* flags (no shorthands; -h/-P/-u/-p/-D are
	// taken by the left side). --to-table is intentionally absent.
	f.StringVar(&cfg.Right.Engine, "to-engine", "", "Engine of the right connection (required): "+strings.Join(backend.Engines(), ", ")+"; also IMEX_TO_ENGINE")
	f.StringVar(&cfg.Right.Host, "to-host", "127.0.0.1", "Host of the right connection (also IMEX_TO_HOST)")
	f.Var(portSpecValueFor(&cfg.Right), "to-port", "Port of the right connection (also IMEX_TO_PORT)")
	f.StringVar(&cfg.Right.User, "to-user", "root", "Username for the right connection (also IMEX_TO_USER)")
	f.StringVar(&cfg.Right.Password, "to-password", "", "Password for the right connection (also IMEX_TO_PASSWORD)")
	f.StringVar(&cfg.Right.Database, "to-database", "", "Database of the right connection (optional; also IMEX_TO_DATABASE)")
	f.StringVar(&cfg.Right.DefaultCharset, "to-default-charset", config.DefaultCharset,
		"Connection charset for the right connection")
}

func runCompareVariables(cmd *cobra.Command, cfg *config.CompareConfig) error {
	conns, err := openVariablesConnections(cmd, cfg, "compare variables")
	if err != nil {
		return err
	}
	defer conns.close()

	readCtx, cancel := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
	defer cancel()
	left, err := compare.ReadVariables(readCtx, conns.leftDB, string(conns.leftEngine))
	if err != nil {
		return errors.Wrap(err, "failed to read left variables")
	}
	right, err := compare.ReadVariables(readCtx, conns.rightDB, string(conns.rightEngine))
	if err != nil {
		return errors.Wrap(err, "failed to read right variables")
	}

	cmp := compare.CompareVariables(left, right)
	common.Logger.Info("compare variables completed",
		"left-count", len(left), "right-count", len(right),
		"same", cmp.Same, "value-diffs", cmp.Counts.ValueDiff,
		"left-only", cmp.Counts.LeftOnly, "right-only", cmp.Counts.RightOnly)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := compare.RenderVariables(sink, string(conns.leftEngine), string(conns.rightEngine), cmp, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to render variables report")
	}
	if err := sink.Flush(); err != nil {
		return err
	}
	if cfg.FailOnDiff && !cmp.Same {
		return &common.DifferencesError{Diff: cmp.Counts.ValueDiff + cmp.Counts.LeftOnly + cmp.Counts.RightOnly}
	}
	return nil
}

// validateCompareVariablesConfig checks only the connection surface: unlike
// validateCompareConfig it does not require --table or --database, because
// server variables are instance-level and need no object or schema.
func validateCompareVariablesConfig(cfg *config.CompareConfig) error {
	if strings.TrimSpace(cfg.Left.Engine) == "" {
		return common.Usagef("--engine is required (give -E/--engine or set IMEX_ENGINE)")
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
	if strings.TrimSpace(cfg.Right.Engine) == "" {
		return common.Usagef("--to-engine is required")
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
	if err := resolveConnectionAddrs(&cfg.Left); err != nil {
		return err
	}
	if err := resolveConnectionAddrs(&cfg.Right); err != nil {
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

// openVariablesConnections resolves both sides, validates the connection-only
// surface, then dials and pings them. It mirrors openCompareConnections but
// uses validateCompareVariablesConfig so no table/database is demanded. Left
// and right may point at the same instance, in which case one handle serves
// both reads.
func openVariablesConnections(cmd *cobra.Command, cfg *config.CompareConfig, label string) (*compareConnections, error) {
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
	if err := validateCompareVariablesConfig(cfg); err != nil {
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
		"left-engine", cfg.Left.Engine, "right-engine", cfg.Right.Engine)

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

	return &compareConnections{
		leftDB:      leftDB,
		rightDB:     rightDB,
		leftEngine:  leftEngine,
		rightEngine: rightEngine,
	}, nil
}

package cmd

import (
	"context"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/sqlfuzz"
)

// newSqlfuzzCmd builds the `imex sqlfuzz` command group. The stage-oriented
// pipeline is the supported form:
//
//	sqlfuzz gen   XML -> SQL files + manifest
//	sqlfuzz run   SQL files -> JSONL report (one database)
//	sqlfuzz cmp   two reports -> difference analysis
//
// Each stage is a plain file-to-file filter, so any stage can be inspected,
// replaced or re-run independently. Running `sqlfuzz` with no subcommand keeps
// the original single-shot behaviour as a deprecated compatibility path; it
// performs all three stages in one process and emits a migration hint.
func newSqlfuzzCmd() *cobra.Command {
	cfg := config.NewSqlfuzzConfig()
	cmd := &cobra.Command{
		Use:   "sqlfuzz",
		Short: "MyBatis random-SQL two-database comparison (gen/run/cmp pipeline)",
		Long: `Generate random SELECTs from a MyBatis mapper and compare two databases.

The supported form is a three-stage file pipeline:

  sqlfuzz gen   parse XML, sample values, write <id>.<seq>.sql files + manifest
  sqlfuzz run   execute a SQL file set on one database, write a JSONL report
  sqlfuzz cmp   compare two run reports row by row, write a difference analysis

Each stage is an independent file-to-file filter. Run gen once, run the result
against each database, then cmp the two reports:

  imex sqlfuzz gen --xml UserMapper.xml --out-dir ./fuzzsql \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw --sample-table users --seed 42
  imex sqlfuzz run --sql-dir ./fuzzsql --report ./left.jsonl -E mysql -h dbA -D db1 -u root -p pw
  imex sqlfuzz run --sql-dir ./fuzzsql --report ./right.jsonl -E pg -h dbB -D db2 -u u -p pw
  imex sqlfuzz cmp --left-report ./left.jsonl --right-report ./right.jsonl --fail-on-diff

Running "imex sqlfuzz" directly (no subcommand) keeps the original single-shot
behaviour for compatibility, but is deprecated; prefer the three stages above.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			common.Logger.Warn("sqlfuzz without a subcommand is deprecated; use sqlfuzz gen / run / cmp")
			return runSqlfuzz(cmd, cfg)
		},
	}

	registerSqlfuzzFlags(cmd, cfg)

	cmd.AddCommand(newSqlfuzzGenCmd())
	cmd.AddCommand(newSqlfuzzRunCmd())
	cmd.AddCommand(newSqlfuzzCmpCmd())
	return cmd
}

func registerSqlfuzzFlags(cmd *cobra.Command, cfg *config.SqlfuzzConfig) {
	f := cmd.Flags()

	// Left side: the shared connection set.
	registerConnFlags(f, &cfg.Left, connFlagOpts{
		HelpLabel:         "help for sqlfuzz",
		DatabaseUsage:     "Database on the left side (also IMEX_DATABASE); source of samples",
		CharsetTarget:     &cfg.Left.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset for the left side",
		MessagesUsage:     "Log/error file; report still goes to stdout or --output",
		OutputTarget:      &cfg.Output,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the report to this file (default: stdout)",
	})

	// Mapper + generation knobs.
	f.StringVar(&cfg.XML, "xml", "", "Path to the MyBatis mapper XML (required)")
	f.StringSliceVar(&cfg.SampleTables, "sample-table", nil,
		"Table to sample values/columns from on the left side (repeatable or comma-separated; required)")
	f.IntVar(&cfg.SampleRows, "sample-rows", 50, "Rows to sample per table (LIMIT)")
	f.IntVar(&cfg.Iterations, "iterations", 20, "Number of random SELECTs to generate and compare")
	f.Int64Var(&cfg.Seed, "seed", 0, "Random seed (0 = current time; a fixed seed reproduces a run)")
	f.StringVar(&cfg.StatementID, "select-id", "", "Restrict generation to the <select id=...> with this id")

	// Right side: symmetric --to-* flags.
	registerToFlags(f, &cfg.Right)
}

// registerToFlags registers the right-side connection flags without a table.
func registerToFlags(f *pflag.FlagSet, cfg *config.Config) {
	f.StringVar(&cfg.Engine, "to-engine", "", "Engine of the right side (required): "+strings.Join(backend.Engines(), ", ")+"; also IMEX_TO_ENGINE")
	f.StringVar(&cfg.Host, "to-host", "127.0.0.1", "Host of the right side (also IMEX_TO_HOST)")
	f.Var(portSpecValueFor(cfg), "to-port", "Port of the right side (also IMEX_TO_PORT)")
	f.StringVar(&cfg.User, "to-user", "root", "Username for the right side (also IMEX_TO_USER)")
	f.StringVar(&cfg.Password, "to-password", "", "Password for the right side (also IMEX_TO_PASSWORD)")
	f.StringVar(&cfg.Database, "to-database", "", "Database of the right side (required; also IMEX_TO_DATABASE)")
	f.StringVar(&cfg.DefaultCharset, "to-default-charset", config.DefaultCharset, "Connection charset for the right side")
}

func runSqlfuzz(cmd *cobra.Command, cfg *config.SqlfuzzConfig) error {
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Left)
	if err != nil {
		return err
	}
	toEnv, err := applyToConnEnvConfig(cmd.Flags(), &cfg.Right)
	if err != nil {
		return err
	}
	connEnv.used = append(connEnv.used, toEnv.used...)

	leftEngine, err := parseEngine(cfg.Left.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Left, leftEngine)
	rightEngine, err := parseEngine(cfg.Right.Engine)
	if err != nil {
		return err
	}
	applyToEnginePort(cmd, &cfg.Right, rightEngine)

	if err := validateSqlfuzzConfig(cfg, leftEngine, rightEngine); err != nil {
		return err
	}

	// Resolve password from IMEX_PASSWORD / prompt forms for both sides.
	leftPwd, err := common.ResolvePassword(cfg.Left.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve left password")
	}
	cfg.Left.Password = leftPwd
	rightPwd, err := common.ResolvePassword(cfg.Right.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve right password")
	}
	cfg.Right.Password = rightPwd

	common.InitLogger(cfg.Left.LogLevel)
	logConnEnv(connEnv)
	common.Logger.Info("sqlfuzz config",
		"xml", cfg.XML, "iterations", cfg.Iterations, "seed", cfg.Seed,
		"left-engine", cfg.Left.Engine, "left-database", cfg.Left.Database,
		"right-engine", cfg.Right.Engine, "right-database", cfg.Right.Database,
	)

	// Parse the mapper before dialling: a bad XML is a local, fixable error.
	data, err := os.ReadFile(cfg.XML)
	if err != nil {
		return errors.Wrapf(err, "failed to read mapper XML %s", cfg.XML)
	}
	mapper, err := sqlfuzz.ParseMapper(data)
	if err != nil {
		return errors.Wrap(err, "failed to parse mapper XML")
	}
	statements := mapper.Selects
	if cfg.StatementID != "" {
		statements = nil
		for _, st := range mapper.Selects {
			if st.ID == cfg.StatementID {
				statements = append(statements, st)
			}
		}
		if len(statements) == 0 {
			return common.Usagef("no <select id=%q> in mapper", cfg.StatementID)
		}
	}

	leftDB, err := openDatabase(leftEngine, &cfg.Left)
	if err != nil {
		return errors.Wrap(err, "failed to connect to left database")
	}
	defer leftDB.Close()
	pingCtx, cancelPing := context.WithTimeout(cmd.Context(), cfg.Left.ConnectTimeout)
	defer cancelPing()
	if err := common.PingWithRetry(pingCtx, leftDB, backend.Must(leftEngine).TransientError); err != nil {
		return err
	}

	rightDB := leftDB
	if !sameConnection(leftEngine, &cfg.Left, rightEngine, &cfg.Right) {
		rightDB, err = openDatabase(rightEngine, &cfg.Right)
		if err != nil {
			return errors.Wrap(err, "failed to connect to right database")
		}
		defer rightDB.Close()
		rping, cancelRPing := context.WithTimeout(cmd.Context(), cfg.Left.ConnectTimeout)
		defer cancelRPing()
		if err := common.PingWithRetry(rping, rightDB, backend.Must(rightEngine).TransientError); err != nil {
			return err
		}
	}

	// Sample schema/values from the left side.
	sampleCtx, cancelSample := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
	defer cancelSample()
	sampler, err := sqlfuzz.Sample(sampleCtx, leftDB, string(leftEngine), cfg.SampleTables, cfg.SampleRows)
	if err != nil {
		return errors.Wrap(err, "failed to sample left database")
	}

	seed := cfg.Seed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	rng := rand.New(rand.NewSource(seed))
	gen := sqlfuzz.NewGenerator(rng, sampler)

	var reports []sqlfuzz.CaseReport
	execCtx, cancelExec := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
	defer cancelExec()
	for i := 0; i < cfg.Iterations; i++ {
		st := statements[rng.Intn(len(statements))]
		sqlText, err := gen.Generate(st)
		if err != nil {
			return errors.Wrapf(err, "generate statement %d (%s)", i+1, st.ID)
		}
		left := sqlfuzz.RunSQL(execCtx, leftDB, sqlText)
		right := sqlfuzz.RunSQL(execCtx, rightDB, sqlText)
		same, diff := sqlfuzz.CompareOrdered(left, right)
		reports = append(reports, sqlfuzz.CaseReport{
			Index: i + 1, SQL: sqlText, Left: left, Right: right,
			Same: same, Diff: diff,
			LeftMS:  float64(left.Elapsed.Microseconds()) / 1000,
			RightMS: float64(right.Elapsed.Microseconds()) / 1000,
		})
	}

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := sqlfuzz.RenderReport(sink, reports, seed); err != nil {
		return errors.Wrap(err, "failed to write report")
	}
	if err := sink.Flush(); err != nil {
		return err
	}
	diffCount := 0
	for _, r := range reports {
		if !r.Same {
			diffCount++
		}
	}
	common.Logger.Info("sqlfuzz completed", "statements", len(reports), "differences", diffCount, "seed", seed)
	return nil
}

func validateSqlfuzzConfig(cfg *config.SqlfuzzConfig, leftEngine, rightEngine backend.Engine) error {
	if strings.TrimSpace(cfg.XML) == "" {
		return common.Usagef("--xml is required")
	}
	if len(cfg.SampleTables) == 0 {
		return common.Usagef("--sample-table is required (source of sample values)")
	}
	if cfg.Iterations < 1 {
		return common.Usagef("--iterations must be >= 1")
	}
	if cfg.SampleRows < 1 {
		return common.Usagef("--sample-rows must be >= 1")
	}
	if cfg.Left.Host == "" || cfg.Left.User == "" || cfg.Left.Password == "" {
		return common.Usagef("left side requires --host, --user and --password")
	}
	if cfg.Right.Host == "" || cfg.Right.User == "" || cfg.Right.Password == "" {
		return common.Usagef("right side requires --to-host, --to-user and --to-password (or IMEX_TO_*)")
	}
	if cfg.Left.Database == "" {
		return common.Usagef("--database (left) is required")
	}
	if cfg.Right.Database == "" {
		return common.Usagef("--to-database is required")
	}
	if err := validateCharset(cfg.Left.DefaultCharset, "sqlfuzz", backend.Must(leftEngine)); err != nil {
		return err
	}
	if err := validateCharset(cfg.Right.DefaultCharset, "sqlfuzz", backend.Must(rightEngine)); err != nil {
		return err
	}
	if err := validateDistinctPaths("output", cfg.Output, true); err != nil {
		return err
	}
	return nil
}

// applyToConnEnvConfig fills a bare right-side Config from IMEX_TO_* variables,
// reusing the same precedence as compare's applyToConnEnv but without the
// table name (sqlfuzz has no --to-table).
func applyToConnEnvConfig(f *pflag.FlagSet, cfg *config.Config) (connEnvReport, error) {
	var rep connEnvReport
	for _, src := range toConnEnvSources {
		if src.flag == "to-table" {
			continue
		}
		value := strings.TrimSpace(os.Getenv(src.env))
		if value == "" || f.Changed(src.flag) {
			continue
		}
		switch src.flag {
		case "to-engine":
			cfg.Engine = value
		case "to-host":
			cfg.Host = value
		case "to-port":
			if strings.Contains(value, ",") {
				cfg.PortSpec = value
			} else {
				n, err := strconv.Atoi(value)
				if err != nil || n < 1 || n > 65535 {
					return rep, common.Usagef("invalid IMEX_TO_PORT %q: must be a port number between 1 and 65535", value)
				}
				cfg.Port = n
			}
		case "to-user":
			cfg.User = value
		case "to-password":
			cfg.Password = value
		case "to-database":
			cfg.Database = value
		}
		rep.used = append(rep.used, src.env)
	}
	return rep, nil
}

func init() {
	rootCmd.AddCommand(newSqlfuzzCmd())
}

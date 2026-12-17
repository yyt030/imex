package cmd

import (
	"context"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/profile"
)

// newProfileCmd builds `imex profile`: a data profiler for one or more tables,
// producing a portable JSONL profile used by `compare profile` to catch the
// silent damage a migration can cause (truncation, precision loss, mojibake).
func newProfileCmd() *cobra.Command {
	cfg := config.NewProfileConfig()
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Profile table data (nulls, distinct, min/max, encoding sentinels)",
		Long: `Compute a data profile of one or more tables and write it as JSONL.

For each column the profile records the non-null count, null count, distinct
count (capped), min and max (numeric for numeric columns, lexical otherwise),
maximum byte length, and encoding sentinels: U+FFFD replacement characters, NUL
bytes and invalid UTF-8. Together these catch the quiet corruption a migration
can introduce even when row counts still match.

  imex profile -E mysql -h db -D mydb -u root -p pw -t users -o before.prof.jsonl
  # ... migrate ...
  imex profile -E pg -h db2 -D mydb -u u -p pw -t users -o after.prof.jsonl
  imex compare profile before.prof.jsonl after.prof.jsonl --fail-on-diff

--table is repeatable or comma-separated. By default all rows are scanned;
--sample-rows caps the per-table scan for a quick spot check (the profile then
describes the sample, so compare two runs with the same cap).`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfile(cmd, cfg)
		},
	}
	registerConnFlags(cmd.Flags(), &cfg.Config, connFlagOpts{
		HelpLabel:         "help for profile",
		DatabaseUsage:     "Default schema containing the tables (also IMEX_DATABASE)",
		CharsetTarget:     &cfg.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset",
		MessagesUsage:     "Log/error file; the profile still goes to stdout or --output; nothing on screen",
		OutputTarget:      &cfg.Output,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the profile JSONL to this file (default: stdout)",
	})
	f := cmd.Flags()
	f.StringSliceVarP(&cfg.Tables, "table", "t", nil, "Table to profile (repeatable or comma-separated; required)")
	f.IntVar(&cfg.DistinctCap, "distinct-cap", 10000, "Maximum distinct values tracked per column")
	f.IntVar(&cfg.SampleRows, "sample-rows", 0, "Scan at most this many rows per table (0 = all)")
	return cmd
}

func runProfile(cmd *cobra.Command, cfg *config.ProfileConfig) error {
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Config)
	if err != nil {
		return err
	}
	e, err := parseEngine(cfg.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Config, e)
	if err := validateProfileConfig(cfg, e); err != nil {
		return err
	}
	password, err := common.ResolvePassword(cfg.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve password")
	}
	cfg.Password = password

	common.InitLogger(cfg.LogLevel)
	logConnEnv(connEnv)
	common.Logger.Info("profile config", "engine", cfg.Engine, "tables", cfg.Tables, "sample-rows", cfg.SampleRows)

	db, err := openDatabase(e, &cfg.Config)
	if err != nil {
		return errors.Wrap(err, "failed to connect to database")
	}
	defer db.Close()

	pingCtx, cancelPing := context.WithTimeout(cmd.Context(), cfg.ConnectTimeout)
	defer cancelPing()
	if err := common.PingWithRetry(pingCtx, db, backend.Must(e).TransientError); err != nil {
		return err
	}
	queryCtx, cancelQuery := context.WithTimeout(cmd.Context(), cfg.SocketReadTimeout)
	defer cancelQuery()

	// One timeout covers the whole multi-table scan; each table's Collect runs
	// inside the same context, so a slow server is bounded once.
	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	for _, table := range cfg.Tables {
		table = strings.TrimSpace(table)
		if table == "" {
			continue
		}
		p, err := profile.Collect(queryCtx, db, profile.Options{
			Engine: string(e), Schema: cfg.Database, Table: table,
			DistinctCap: cfg.DistinctCap, SampleRows: cfg.SampleRows,
		})
		if err != nil {
			return err
		}
		if err := profile.Write(sink, p); err != nil {
			return errors.Wrap(err, "failed to write profile")
		}
		common.Logger.Info("table profiled", "table", table, "rows", p.Rows, "columns", len(p.Columns))
	}
	if err := sink.Flush(); err != nil {
		return errors.Wrap(err, "profile failed")
	}
	return nil
}

func validateProfileConfig(cfg *config.ProfileConfig, e backend.Engine) error {
	if len(cfg.Tables) == 0 {
		return common.Usagef("--table is required")
	}
	for _, t := range cfg.Tables {
		if strings.TrimSpace(t) == "" {
			return common.Usagef("--table must not contain empty names")
		}
	}
	if cfg.DistinctCap < 1 {
		return common.Usagef("--distinct-cap must be >= 1")
	}
	if cfg.SampleRows < 0 {
		return common.Usagef("--sample-rows must be >= 0")
	}
	if err := checkCharsetForEngine(e, cfg.DefaultCharset); err != nil {
		return err
	}
	if cfg.Host == "" {
		return common.Usagef("--host is required")
	}
	if cfg.User == "" {
		return common.Usagef("--user is required")
	}
	if cfg.Password == "" {
		return common.Usagef("--password is required (or set IMEX_PASSWORD)")
	}
	if err := resolveConnectionAddrs(&cfg.Config); err != nil {
		return err
	}
	if err := validatePort(cfg.Port); err != nil {
		return err
	}
	if err := validatePositiveDuration("connect-timeout", cfg.ConnectTimeout); err != nil {
		return err
	}
	if err := validatePositiveDuration("socket-read-timeout", cfg.SocketReadTimeout); err != nil {
		return err
	}
	if err := validatePositiveDuration("socket-write-timeout", cfg.SocketWriteTimeout); err != nil {
		return err
	}
	if err := validateLogLevel(string(cfg.LogLevel)); err != nil {
		return err
	}
	return validateDistinctPaths("output", cfg.Output, true)
}

func init() {
	rootCmd.AddCommand(newProfileCmd())
}

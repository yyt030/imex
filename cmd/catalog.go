package cmd

import (
	"context"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/catalog"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
)

// newCatalogCmd builds `imex catalog`, a producer of offline object snapshots
// used to compare a database before and after a version upgrade. It deliberately
// owns only `snapshot`; the consumer lives in `compare catalog`, keeping the
// producer/consumer split Unix-style (a file connects them).
func newCatalogCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "catalog",
		Short: "Capture an offline snapshot of database objects",
		Long: `Capture a portable snapshot of a database's object inventory, definitions
and attributes, for comparing across a version upgrade or migration.

  imex catalog snapshot -E mysql -h db -D mydb -u root -p pw -o before.json
  # ... upgrade the server ...
  imex catalog snapshot -E mysql -h db -D mydb -u root -p pw -o after.json
  imex compare catalog before.json after.json --fail-on-diff

A snapshot is JSONL: one header record with the engine/schema, then one record
per object with its name, captured attributes, verbatim definition (from the
same path ` + "`imex show`" + ` uses) and a definition hash. Object classes come from the
same metadata queries ` + "`imex list`" + ` uses. By default all enumerable classes are
captured: tables, views, triggers, routines (procedures and functions) and
events. Use --kinds to narrow it.

Volatile fields such as row counts, table sizes and last-executed timestamps are
captured but excluded from comparison, so an idle server's snapshot still
compares equal to itself. Classes an engine cannot define are skipped and named
in the completion log rather than failing the whole capture.`,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return common.Usagef("%s", dispatchParentHint(cmd))
			}
			return common.Usagef("unknown catalog subcommand %q: expected snapshot", args[0])
		},
	}
	cmd.AddCommand(newCatalogSnapshotCmd())
	registerLongOnlyHelp(cmd)
	return cmd
}

func newCatalogSnapshotCmd() *cobra.Command {
	cfg := config.NewCatalogSnapshotConfig()
	cmd := &cobra.Command{
		Use:     "snapshot",
		Aliases: []string{"snap"},
		Short:   "Capture a database object snapshot to JSONL",
		Long: `Capture one database's objects into a snapshot file, or stdout when --output
is omitted. Both sides of an upgrade are captured with this same command and
compared with ` + "`imex compare catalog`" + `.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCatalogSnapshot(cmd, cfg)
		},
	}
	registerConnFlags(cmd.Flags(), &cfg.Config, connFlagOpts{
		HelpLabel:         "help for catalog snapshot",
		DatabaseUsage:     "Schema/database to capture (also IMEX_DATABASE)",
		CharsetTarget:     &cfg.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset",
		MessagesUsage:     "Log/error file; the snapshot still goes to stdout or --output; nothing on screen",
		OutputTarget:      &cfg.Output,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the snapshot JSONL to this file (default: stdout)",
	})
	f := cmd.Flags()
	f.StringSliceVar(&cfg.Kinds, "kinds", nil,
		"Object classes to capture (repeatable/comma-separated): "+strings.Join(catalog.KindNames(), ", "))
	f.StringVar(&cfg.Source, "source", "", "Advisory label stored in the header (host, database, note)")
	return cmd
}

func runCatalogSnapshot(cmd *cobra.Command, cfg *config.CatalogSnapshotConfig) error {
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Config)
	if err != nil {
		return err
	}
	e, err := parseEngine(cfg.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Config, e)
	if err := validateCatalogSnapshotConfig(cfg, e); err != nil {
		return err
	}

	password, err := common.ResolvePassword(cfg.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve password")
	}
	cfg.Password = password

	common.InitLogger(cfg.LogLevel)
	logConnEnv(connEnv)
	common.Logger.Info("catalog snapshot config",
		"engine", cfg.Engine, "schema", cfg.Database, "kinds", cfg.Kinds, "output", cfg.Output)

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
	snap, skipped, err := catalog.Capture(queryCtx, db, catalog.CaptureOptions{
		Engine: string(e),
		Schema: cfg.Database,
		Kinds:  cfg.Kinds,
		Source: cfg.Source,
	})
	if err != nil {
		return errors.Wrap(err, "catalog snapshot failed")
	}
	for _, s := range skipped {
		common.Logger.Warn("catalog snapshot skipped unsupported object class", "kind", s)
	}
	common.Logger.Info("catalog snapshot completed", "objects", len(snap.Objects), "skipped", len(skipped))

	// A snapshot is a file product: write through the shared result sink so
	// --no-overwrite and the stdout/file split behave like every other command.
	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := catalog.WriteTo(sink, snap); err != nil {
		return errors.Wrap(err, "catalog snapshot failed")
	}
	if err := sink.Flush(); err != nil {
		return errors.Wrap(err, "catalog snapshot failed")
	}
	return nil
}

func validateCatalogSnapshotConfig(cfg *config.CatalogSnapshotConfig, e backend.Engine) error {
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
	if err := validateDistinctPaths("output", cfg.Output, true); err != nil {
		return err
	}
	return nil
}

func init() {
	rootCmd.AddCommand(newCatalogCmd())
}

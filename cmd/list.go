package cmd

import (
	"context"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/list"
)

// newListCmd builds the list command tree with a fresh ListConfig per object.
// The tree is rebuilt instead of sharing one package-level config because each
// object has its own flag defaults (tables default to base) and flag parsing
// writes those defaults into the bound struct.
func newListCmd() *cobra.Command {
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List databases and schema objects",
		Long: `List databases, schemas, tables, views, columns, indexes, triggers, procedures, functions, events or outlines.

The result goes to --output when it names a file, and to stdout otherwise.
--messages only takes the log and the errors; it never receives the result:
  imex list tables -D mydb
  imex list tables -D mydb -o /backup/tables.txt

list databases names the databases the server holds (one row on Dameng, where an
instance owns a single database); list schemas names the schemas inside them.
Without --database, schema-scoped lists cover every non-system schema and include
a database column; --all adds the system schemas instead of hiding them. columns
and indexes need both --database and --table.

list outlines reads execution plan outlines on OceanBase (-E mysql, detected by
SELECT VERSION()) and GaussDB(DWS) (-E gauss); other engines have no outline object.
OceanBase 3.x reads oceanbase.gv$outline, 4.x reads oceanbase.DBA_OB_OUTLINES.`,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return common.Usagef("%s", dispatchParentHint(cmd))
			}
			return common.Usagef("unknown object subcommand %q: expected one of %s", args[0], strings.Join(list.FullNames(), ", "))
		},
	}

	listCmd.AddCommand(
		newListObjectCmd(list.ObjectDatabases, "List databases", nil),
		newListObjectCmd(list.ObjectSchemas, "List schemas", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.BoolVar(&cfg.All, "all", false, "Include system schemas when --database is not given")
		}),
		newListObjectCmd(list.ObjectTables, "List tables", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.StringVar(&cfg.Type, "type", "base", "Object type: base, view or all")
			f.BoolVar(&cfg.All, "all", false, "Include system schemas when --database is not given")
		}),
		newListObjectCmd(list.ObjectViews, "List views", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.BoolVar(&cfg.All, "all", false, "Include system schemas when --database is not given")
		}),
		newListObjectCmd(list.ObjectColumns, "List columns of a table", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.StringVarP(&cfg.Table, "table", "t", "", "Table to inspect (required)")
		}),
		newListObjectCmd(list.ObjectIndexes, "List indexes of a table", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.StringVarP(&cfg.Table, "table", "t", "", "Table to inspect (required)")
		}),
		newListObjectCmd(list.ObjectTriggers, "List triggers", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.StringVarP(&cfg.Table, "table", "t", "", "Only list triggers of this table")
			f.BoolVar(&cfg.All, "all", false, "Include system schemas when --database is not given")
		}),
		newListObjectCmd(list.ObjectProcedures, "List stored procedures", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.BoolVar(&cfg.All, "all", false, "Include system schemas when --database is not given")
		}),
		newListObjectCmd(list.ObjectFunctions, "List stored functions", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.BoolVar(&cfg.All, "all", false, "Include system schemas when --database is not given")
		}),
		newListObjectCmd(list.ObjectEvents, "List scheduled events", func(cfg *config.ListConfig, f *pflag.FlagSet) {
			f.BoolVar(&cfg.All, "all", false, "Include system schemas when --database is not given")
		}),
		newListObjectCmd(list.ObjectOutlines, "List execution plan outlines", nil),
	)
	registerLongOnlyHelp(listCmd)
	return listCmd
}

func newListObjectCmd(object, short string, extra func(*config.ListConfig, *pflag.FlagSet)) *cobra.Command {
	cfg := config.NewListConfig()
	cmd := &cobra.Command{
		// Aligned with `show` and `compare`: the full name is canonical (it is
		// what `imex list --help` lists) and the short name stays a valid alias,
		// so both `imex list tables -D mydb` and `imex list tab -D mydb` keep
		// parsing to the same leaf. RunE receives the long `object`, which is
		// what the query builders key on, so nothing downstream changes.
		Use:          object,
		Short:        short,
		Args:         exactArgs(0),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runList(cmd, cfg, object)
		},
	}
	// An object without a short name (views) registers no alias at all.
	if alias := list.ShortName(object); alias != "" {
		cmd.Aliases = []string{alias}
	}
	registerListFlags(cmd, cfg)
	if extra != nil {
		extra(cfg, cmd.Flags())
	}
	return cmd
}

func registerListFlags(cmd *cobra.Command, cfg *config.ListConfig) {
	f := cmd.Flags()

	registerConnFlags(f, &cfg.Config, connFlagOpts{
		HelpLabel:         "help for list " + cmd.Use,
		DatabaseUsage:     "Database to inspect (required for columns and indexes; also IMEX_DATABASE)",
		CharsetTarget:     &cfg.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset",
		MessagesUsage:     "Log/error file; result still goes to stdout or --output; nothing on screen",
		OutputTarget:      &cfg.Output,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the result to this file (default: stdout)",
	})

	f.StringVar(&cfg.Pattern, "pattern", "", "LIKE pattern for object names (% and _ are wildcards)")
	f.StringVar(&cfg.Header, "header", string(config.HeaderOn),
		"Include the header row (on/off)")
}

func runList(cmd *cobra.Command, cfg *config.ListConfig, object string) error {
	cfg.Object = object

	// Same rule as export and import: an unset connection field may be filled
	// from its IMEX_* variable before validation looks at the value.
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Config)
	if err != nil {
		return err
	}

	// `list databases` and `list schemas` enumerate the server's namespaces.
	// IMEX_DATABASE is a connection default there, not a statement of intent to
	// narrow the scan: applying it as a filter made `list sch` return a single
	// row on a shell that happened to export the variable. Only an explicit
	// --database filters. The connection still uses cfg.Database (PG/Gauss/MSSQL
	// need a database name to dial), so only the metadata-query copy is cleared.
	queryCfg, ignoredEnvDB := queryConfigForNamespaceList(object, cfg, connEnv)

	e, err := parseEngine(cfg.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Config, e)

	if err := validateListConfig(cfg); err != nil {
		return err
	}

	password, err := common.ResolvePassword(cfg.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve password")
	}
	cfg.Password = password

	common.InitLogger(cfg.LogLevel)
	logConnEnv(connEnv)
	if ignoredEnvDB != "" {
		common.Logger.Warn("list ignored IMEX_DATABASE for namespace scan; pass --database to filter",
			"variable", "IMEX_DATABASE", "value", ignoredEnvDB, "object", object)
	}
	common.Logger.Info("list config",
		"engine", cfg.Engine,
		"object", object,
		"database", cfg.Database,
		"table", cfg.Table,
		"pattern", cfg.Pattern,
		"output", cfg.Output,
	)

	connCfg := connConfigFor(e, object, cfg)
	db, err := openDatabase(e, &connCfg)
	if err != nil {
		return errors.Wrap(err, "failed to connect to database")
	}
	defer db.Close()

	// Dameng's driver sets no socket deadline of its own and only interrupts a
	// blocked login/read when the context is cancellable. Bound the handshake by
	// --connect-timeout and the metadata read by --socket-read-timeout, so an
	// unresponsive server reports an error instead of hanging the run forever.
	pingCtx, cancelPing := context.WithTimeout(cmd.Context(), cfg.ConnectTimeout)
	defer cancelPing()
	if err := common.PingWithRetry(pingCtx, db, backend.Must(e).TransientError); err != nil {
		return err
	}

	queryCtx, cancelQuery := context.WithTimeout(cmd.Context(), cfg.SocketReadTimeout)
	defer cancelQuery()
	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	var rows int
	if object == list.ObjectOutlines {
		flavor := config.FlavorMySQL
		if e == backend.EngineMySQL {
			detected, version, err := backend.DetectFlavor(queryCtx, db)
			if err != nil {
				return errors.Wrapf(err, "list %s failed", object)
			}
			if !detected.IsOceanBase() {
				return common.Usagef("list outlines requires OceanBase with --engine mysql (connected server VERSION()=%q); GaussDB(DWS) uses --engine gauss", version)
			}
			flavor = detected
		}
		rows, err = list.RunOutline(queryCtx, db, queryCfg, e, flavor, sink)
	} else {
		rows, err = list.Run(queryCtx, db, queryCfg, sink)
	}
	if err != nil {
		return errors.Wrapf(err, "list %s failed", object)
	}
	// The completion record is written before the result is delivered so that, in
	// the --messages-without---output channel, the file reads as the run's log
	// first and its result last.
	common.Logger.Info("list completed", "object", object, "rows", rows)
	if err := sink.Flush(); err != nil {
		return errors.Wrapf(err, "list %s failed", object)
	}
	return nil
}

// queryConfigForNamespaceList returns the config the metadata query is built
// from. For the two namespace-enumerating commands, a database that came from
// IMEX_DATABASE (rather than an explicit --database) is a connection default,
// not a filter request, so it is cleared in a shallow copy. Every other object,
// and an explicit --database on these two, keeps cfg unchanged. The returned
// string is the value that was dropped, for the log record; it is empty when
// nothing was changed.
//
// cfg is a value type made of scalars and one embedded Config (also scalars),
// so the copy shares no mutable state. The original cfg is still used for the
// connection and for the log, which is why clearing the copy is safe even on
// engines that require a database name in the DSN.
func queryConfigForNamespaceList(object string, cfg *config.ListConfig, env connEnvReport) (*config.ListConfig, string) {
	if object != list.ObjectDatabases && object != list.ObjectSchemas {
		return cfg, ""
	}
	if !env.supplied("IMEX_DATABASE") {
		return cfg, ""
	}
	dropped := cfg.Database
	queryCfg := *cfg
	queryCfg.Database = ""
	return &queryCfg, dropped
}

// connConfigFor returns the connection options this run dials with.
//
// On DM, --database means a schema name on the object lists: it is written into
// the DSN's schema parameter, and the server rejects an unknown schema during
// login (Error -2103). The two namespace commands answer a different question --
// "list databases" filters the single V$DATABASE row, "list schemas" filters the
// schema list -- so on those two the value must stay out of the DSN; otherwise
// "list databases -D DAMENG" or "list schemas -D nosuch" would fail at login for
// a name that is valid to filter by (and would report 0 rows nowhere).
func connConfigFor(e backend.Engine, object string, cfg *config.ListConfig) config.Config {
	connCfg := cfg.Config
	if e == backend.EngineDM && (object == list.ObjectDatabases || object == list.ObjectSchemas) {
		connCfg.Database = ""
	}
	return connCfg
}

func validateListConfig(cfg *config.ListConfig) error {
	if err := applyHeader(cfg.Header, &cfg.NoColNames); err != nil {
		return err
	}
	// The engine is resolved here as well as in runList: the option checks below
	// are validation, and a caller that builds a ListConfig by hand must hit the
	// same refusal as one that came through the command line. runList needs the
	// value anyway, to pick the backend it dials.
	e, err := parseEngine(cfg.Engine)
	if err != nil {
		return err
	}
	if err := checkListEngineOptions(e, cfg); err != nil {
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
	// Fold --host/--port (or IMEX_HOST/IMEX_PORT) into the endpoint list.
	// A single address is a no-op here, so this line cannot change the
	// order or wording of any other validation error.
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
	if err := validateCharset(cfg.DefaultCharset, "list", backend.Must(e)); err != nil {
		return err
	}
	if err := validateLogLevel(string(cfg.LogLevel)); err != nil {
		return err
	}
	if err := validateDistinctPaths("output", cfg.Output, true); err != nil {
		return err
	}
	switch cfg.Object {
	case list.ObjectDatabases, list.ObjectSchemas, list.ObjectViews, list.ObjectTriggers,
		list.ObjectProcedures, list.ObjectFunctions, list.ObjectEvents, list.ObjectOutlines:
		return nil
	case list.ObjectTables:
		switch cfg.Type {
		case "base", "view", "all":
			return nil
		default:
			return common.Usagef("invalid --type %q: must be one of base/view/all", cfg.Type)
		}
	case list.ObjectColumns, list.ObjectIndexes:
		if cfg.Database == "" {
			return common.Usagef("--database is required for list %s", cfg.Object)
		}
		if cfg.Table == "" {
			return common.Usagef("--table is required for list %s", cfg.Object)
		}
		return nil
	default:
		return common.Usagef("unknown object %q: expected one of %s", cfg.Object, strings.Join(list.FullNames(), ", "))
	}
}

func init() {
	rootCmd.AddCommand(newListCmd())
}

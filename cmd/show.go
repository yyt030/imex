package cmd

import (
	"context"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/ddl"
	"github.com/imex/internal/show"
)

// newShowCmd builds the show command tree: one subcommand per object kind, each
// printing the definition of a single named object. Subcommands use the canonical
// full name (table/view/schema/...) with the three-letter name kept as alias,
// matching compare; the tree is rebuilt per kind so `imex show table --help`
// reads on its own.
func newShowCmd() *cobra.Command {
	showCmd := &cobra.Command{
		Use:   "show",
		Short: "Show the definition of one object",
		Long: `Show the CREATE statement the server holds for one schema, table, view,
trigger, event, procedure or function, or the plan outline text for one outline.

The definition goes to --output when it names a file, and to stdout otherwise.
--messages only takes the log and the errors; it never receives the definition.

  imex show table users -D mydb
  imex show view v_orders -D mydb -o /backup/v_orders.sql
  imex show schema appdb
  imex show table t_order -E dm -D APP --sql-dialect mysql

--sql-dialect prints a grammar other than the server's own. Today that is one
pair: a Dameng table into MySQL, rebuilt from the catalogue rather than rewritten
from the server's text. A fact the rebuild cannot express — a partition, a
generated column, a foreign key, an offset-bearing timestamp — stops the run and
is named in the message, so a printed statement never quietly means less than the
table it came from.

A name may carry its own schema qualifier (mydb.users); otherwise --database
supplies it, so one of the two is required. A schema name stands alone and takes
no qualifier: on Dameng the definition is the CREATE USER text of the account the
schema belongs to, because an Oracle-mode schema and its user are one object.
Batches come from ` + "`imex list`" + `.

show outline prints the plan hint text of one execution plan outline on
OceanBase (-E mysql, detected by SELECT VERSION()) or GaussDB(DWS) (-E gauss).
An optional schema qualifier narrows the OceanBase lookup by DATABASE_NAME.
OceanBase 3.x reads gv$outline.OUTLINE_SQL only; 4.x prefers OUTLINE_SQL and
falls back to OUTLINE_CONTENT (outlines created by SQL_ID).`,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return common.Usagef("%s", dispatchParentHint(cmd))
			}
			return common.Usagef("unknown object subcommand %q: expected one of %s", args[0], strings.Join(show.FullNames(), ", "))
		},
	}

	for _, kind := range show.Kinds() {
		showCmd.AddCommand(newShowKindCmd(kind))
	}
	return showCmd
}

func newShowKindCmd(kind show.Kind) *cobra.Command {
	cfg := config.NewShowConfig()
	cmd := &cobra.Command{
		Use:          kind.Full,
		Short:        "Show the definition of one " + kind.Full,
		Args:         exactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runShow(cmd, cfg, kind, args[0])
		},
	}
	// A kind with no CLI short name (view) registers no alias at all. The
	// engine-refusal key stays kind.Short regardless of the alias spelling.
	if kind.Alias != "" {
		cmd.Aliases = []string{kind.Alias}
	}
	registerShowFlags(cmd, cfg)
	if kind.SingleName() {
		// A schema is the whole reference, so --database is not the object's
		// scope here; saying it is "required unless qualified" would be wrong.
		cmd.Flags().Lookup("database").Usage = "Optional for schema: the name is the schema (also IMEX_DATABASE)"
	} else if kind.Full == "outline" {
		cmd.Flags().Lookup("database").Usage = "Optional for outline: filter by DATABASE_NAME (also IMEX_DATABASE)"
	}
	return cmd
}

func registerShowFlags(cmd *cobra.Command, cfg *config.ShowConfig) {
	f := cmd.Flags()

	registerConnFlags(f, &cfg.Config, connFlagOpts{
		HelpLabel:         "help for show " + cmd.Use,
		DatabaseUsage:     "Schema of the object (required unless qualified; also IMEX_DATABASE)",
		CharsetTarget:     &cfg.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset",
		MessagesUsage:     "Log/error file; result still goes to stdout or --output; nothing on screen",
		OutputTarget:      &cfg.Output,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the result to this file (default: stdout)",
	})

	// show writes one definition, not a table, so there is no header row to
	// print: the option is accepted for a uniform command surface and its value
	// is still validated, but it cannot change the bytes this command emits.
	f.StringVar(&cfg.Header, "header", string(config.HeaderOn),
		"Include the header row (on/off); a definition has none")

	// The same option name export takes, with the same four values: here it names
	// the grammar the definition is *printed* in rather than the grammar a dump is
	// written in. One name for one question — "speak this in another dialect" —
	// because a second option that asks it per command is two vocabularies to
	// learn and a contract to keep in step.
	f.StringVar(&cfg.SQLDialect, "sql-dialect", string(config.SQLDialectAuto),
		"Grammar to print the definition in ("+enumNames(config.SQLDialects())+")")
}

func runShow(cmd *cobra.Command, cfg *config.ShowConfig, kind show.Kind, ref string) error {
	cfg.Ref = ref
	if kind.SingleName() {
		// A schema is one whole name: nothing qualifies it, and a quoted name may
		// contain a dot, so the reference is kept intact instead of being split.
		cfg.Schema, cfg.Object = "", ref
	} else {
		cfg.Schema, cfg.Object = show.SplitName(ref)
		if cfg.Object == "" {
			return common.Usagef("invalid object name %q: the part after the schema qualifier is empty", ref)
		}
	}

	// Same rule as export, import and list: an unset connection field may be
	// filled from its IMEX_* variable before validation looks at the value.
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Config)
	if err != nil {
		return err
	}

	e, err := parseEngine(cfg.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Config, e)
	if err := checkShowEngineOptions(e, kind.Short); err != nil {
		return err
	}

	if err := validateShowConfig(cfg, kind); err != nil {
		return err
	}

	password, err := common.ResolvePassword(cfg.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve password")
	}
	cfg.Password = password

	common.InitLogger(cfg.LogLevel)
	logConnEnv(connEnv)
	common.Logger.Info("show config",
		"engine", cfg.Engine,
		"kind", kind.Short,
		"schema", cfg.Schema,
		"name", cfg.Object,
		"output", cfg.Output,
		"dialect", cfg.SQLDialect,
	)

	db, err := openDatabase(e, &cfg.Config)
	if err != nil {
		return errors.Wrap(err, "failed to connect to database")
	}
	defer db.Close()

	// Same deadline guard as `list`: see the note in runList. Without a
	// cancellable context the Dameng driver never interrupts a stuck handshake
	// or catalog read.
	pingCtx, cancelPing := context.WithTimeout(cmd.Context(), cfg.ConnectTimeout)
	defer cancelPing()
	if err := common.PingWithRetry(pingCtx, db, backend.Must(e).TransientError); err != nil {
		return err
	}

	queryCtx, cancelQuery := context.WithTimeout(cmd.Context(), cfg.SocketReadTimeout)
	defer cancelQuery()
	if kind.Full == "outline" && e == backend.EngineMySQL {
		version, ok, err := backend.DetectOceanBase(queryCtx, db)
		if err != nil {
			return errors.Wrapf(err, "show %s failed", kind.Short)
		}
		if !ok {
			return common.Usagef("show outline requires OceanBase with --engine mysql (connected server VERSION()=%q); GaussDB(DWS) uses --engine gauss", version)
		}
		cfg.IsOceanBase = true
		cfg.OceanBaseMajor = backend.OceanBaseMajor(version)
	}
	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	written, err := show.Run(queryCtx, db, backend.Must(e), kind, cfg, sink)
	if err != nil {
		return errors.Wrapf(err, "show %s failed", kind.Short)
	}
	// Ordered like list: the completion record belongs to the log, the definition
	// is the payload that comes last in the file the two share.
	common.Logger.Info("show completed", "kind", kind.Short, "bytes", written)
	if err := sink.Flush(); err != nil {
		return errors.Wrapf(err, "show %s failed", kind.Short)
	}
	return nil
}

func validateShowConfig(cfg *config.ShowConfig, kind show.Kind) error {
	// show prints a definition, not a table, so the value is validated but not
	// folded into a writer setting: there is no header row to suppress.
	if err := validateHeader(cfg.Header); err != nil {
		return err
	}
	// Resolved here for the same reason list does it: runShow needs the engine to
	// dial, the validator needs it to reject a charset PostgreSQL cannot name.
	e, err := parseEngine(cfg.Engine)
	if err != nil {
		return err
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
	if err := validateCharset(cfg.DefaultCharset, "show", backend.Must(e)); err != nil {
		return err
	}
	if err := validateLogLevel(string(cfg.LogLevel)); err != nil {
		return err
	}
	// A schema is the name itself, so it needs no --database and must not be
	// rejected for lacking one; every other kind needs a schema qualifier from
	// the name or from --database.
	if !kind.SingleName() && kind.Full != "outline" && cfg.Schema == "" && cfg.Database == "" {
		return common.Usagef("--database is required for show unless the object name carries a schema qualifier")
	}
	// --sql-dialect comes last, after every check an older build already made: a
	// run that is missing --password still hears about --password first, and the
	// new option cannot shuffle an existing message earlier or later.
	if err := validateSQLDialect(cfg.SQLDialect); err != nil {
		return err
	}
	if err := validateShowDialect(e, kind, cfg.SQLDialect); err != nil {
		return err
	}
	return validateDistinctPaths("output", cfg.Output, true)
}

// validateShowDialect refuses a conversion ask that this build cannot serve,
// before the run dials.
//
// Two refusals, in this order, because each answers a different question an
// operator can get wrong: the kind first (some objects have no faithful target
// rendering at all, whatever the grammar), then the pair. `auto` and the engine's
// own grammar pass silently — neither is a conversion, and the definition the
// server returns already is that grammar.
//
// Tables (catalogue rebuild) and views (controlled SELECT-body rewrite) convert.
// Every other kind is refused here, before a dial, with the reason it cannot be
// restated in MySQL — a trigger's PL/SQL body, a routine's declaration section,
// a schema's masked password and an event DM does not even have. The wording is
// CLI contract (face ③) and each reason names the obstacle, not a generic
// "table only" that would misdescribe a view.
func validateShowDialect(e backend.Engine, kind show.Kind, dialect string) error {
	target := config.SQLDialect(dialect)
	if !ddl.Asked(string(e), target) {
		return nil
	}
	if reason, convertible := ddl.ConvertibleKind(kind.Full); !convertible {
		return common.Usagef("--sql-dialect %s cannot convert show %s: %s", dialect, kind.Short, reason)
	}
	if !ddl.SupportedPair(string(e), target) {
		return common.Usagef("--engine %s to --sql-dialect %s is not a conversion this build makes: only dm to mysql rebuilds a table or view definition",
			string(e), dialect)
	}
	return nil
}

func init() {
	rootCmd.AddCommand(newShowCmd())
}

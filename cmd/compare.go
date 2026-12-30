package cmd

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/compare"
	"github.com/imex/internal/config"
)

// newCompareCmd builds `imex compare` as a pure parent command. Both kinds of
// comparison live in subcommands; the bare command only dispatches and never
// connects to a database. The two sides of every subcommand share the same
// connection contract (-E/-h/-P/-u/-p/-D plus IMEX_* on the left, --to-* plus
// IMEX_TO_* on the right), because they can live on different engines, hosts
// or databases.
func newCompareCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "compare",
		Aliases: []string{"cmp"},
		Short:   "Compare two tables (choose table for structure or data for row digests)",
		Long: `Compare two tables with a dedicated subcommand for each kind of check.

  imex compare table    compare structure: table attributes, columns, keys, indexes
  imex compare data     compare full-table row digests (canonical, order-independent)
  imex compare <kind>   compare object definitions (sche/trg/evt/proc/func), normalised text
  imex compare catalog  compare two offline snapshots from ` + "`" + `imex catalog snapshot` + "`" + ` (files only)
  imex compare profile  compare two data profiles from ` + "`" + `imex profile` + "`" + ` (files only)
  imex compare variables  compare all server variables of two databases (live, byte-exact)

Each of table/data/<kind> takes two objects. The left object is named by
-E/-h/-P/-u/-p/-D plus -t/--table (the object name), exactly like the other read
commands; the right uses the matching --to-* flags. The two sides may live on the
same server, in different databases, or on different engines entirely. compare
catalog and compare profile are different: they read files and dial no database.

The table kind compares a typed catalogue structure; data compares canonical row
digests; the definition kinds compare DDL text (see each subcommand's help).

Every --to-* option can also be supplied by an IMEX_TO_* variable (IMEX_TO_ENGINE,
IMEX_TO_HOST, IMEX_TO_PORT, IMEX_TO_USER, IMEX_TO_PASSWORD, IMEX_TO_DATABASE,
IMEX_TO_TABLE), with the same explicit-flag > env > default rule as the left
side. The two env sets are independent: a right-side variable never falls back
to its left-side counterpart.

Running "imex compare" without a subcommand prints this hint and does not
connect to either database. Pick one of the subcommands to run a comparison.`,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return common.Usagef("compare needs a subcommand: table, data, catalog, profile, variables or a definition kind")
			}
			return common.Usagef("unknown subcommand %q: expected table, data, catalog, profile, variables or a definition kind", args[0])
		},
	}

	cmd.AddCommand(newCompareObjectCmd())
	cmd.AddCommand(newCompareDataCmd())
	cmd.AddCommand(newCompareCatalogCmd())
	cmd.AddCommand(newCompareProfileCmd())
	cmd.AddCommand(newCompareVariablesCmd())
	for _, kind := range definitionKinds {
		cmd.AddCommand(newCompareDefinitionCmd(kind))
	}
	registerLongOnlyHelp(cmd)
	return cmd
}

// compareFlagScope selects which report-shaping flags a compare subcommand
// owns. The two sides' connection flags, --table, --output, --fail-on-diff,
// --show-same and --ignore-columns are common to both; the rest vary:
//   - compare table: structure-only switches (--header, --ignore-attrs);
//   - compare data: neither structure switch, --ignore-columns picks digest
//     columns only;
//   - compare <definition kind>: neither structure switch, --ignore-columns is
//     absent too (there are no columns in a DDL definition).
type compareFlagScope struct {
	header        bool
	ignoreAttrs   bool
	ignoreColumns bool
	failUsage     string // --fail-on-diff help text; empty uses the structural wording
}

const structuralFailUsage = "Exit with code 3 when real structural diffs are found (word-level spelling differences do not count)"

var (
	compareScopeObject = compareFlagScope{header: true, ignoreAttrs: true, ignoreColumns: true, failUsage: structuralFailUsage}
	compareScopeData   = compareFlagScope{header: false, ignoreAttrs: false, ignoreColumns: true,
		failUsage: "Exit with code 3 when the data digests differ (or row counts differ)"}
	compareScopeDefinition = compareFlagScope{header: false, ignoreAttrs: false, ignoreColumns: false,
		failUsage: "Exit with code 3 when the object definitions differ (after normalisation)"}
)

// registerCompareFlagsScoped is the shared registration point. helpLabel names
// the command in -? output; scope decides which optional flags are present.
func registerCompareFlagsScoped(cmd *cobra.Command, cfg *config.CompareConfig, helpLabel string, scope compareFlagScope) {
	f := cmd.Flags()

	// --- left side: the shared connection set, plus -t/--table and output ---
	registerConnFlags(f, &cfg.Left, connFlagOpts{
		HelpLabel:         helpLabel,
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
	if scope.header {
		f.StringVar(&cfg.Header, "header", string(config.HeaderOn), "Include the header row (on/off)")
	}
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false, scope.failUsage)
	f.BoolVar(&cfg.ShowSame, "show-same", false,
		"Also list fields that match (default: differences only)")
	if scope.ignoreColumns {
		f.StringSliceVar(&cfg.IgnoreColumns, "ignore-columns", nil,
			"Skip columns (case-insensitive, comma-separated or repeatable)")
	}
	if scope.ignoreAttrs {
		f.StringSliceVar(&cfg.IgnoreAttrs, "ignore-attrs", nil,
			"Skip attrs: "+strings.Join(compare.ValidAttrs, ","))
	}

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

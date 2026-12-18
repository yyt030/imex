package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/imex/internal/common"
	"github.com/imex/internal/list"
	"github.com/imex/internal/show"
	"github.com/spf13/cobra"
)

var (
	Version   = "dev"
	BuildTime = "unknown"
	GitCommit = "unknown"
)

// Global flag variables. The first three are bound to root persistent flags;
// logFormat is bound to the per-command --log-format declared in
// registerConnFlags, and read here so the root hook can apply it before RunE.
var (
	errorStack    bool
	echoSQLValues bool
	logFormat     string
	noSQLTag      bool
)

// messagesPath is the --messages/-m value. The flag itself is registered on the
// export and import subcommands (see registerExportFlags/registerImportFlags),
// which both bind it here, so the root hook can open the log file before any
// command runs.
var messagesPath string

var rootCmd = &cobra.Command{
	Use:   "imex",
	Short: "Table-level logical import/export for MySQL, PostgreSQL, Dameng and GaussDB",
	Long: `imex is a table-level logical import/export tool.

Engines: MySQL (including MariaDB and OceanBase MySQL mode), PostgreSQL,
Dameng DM8 in Oracle-compatible mode, and GaussDB / openGauss, selected with
--engine.

Commands:
  export, import   move table data to and from DEL, SQL or Parquet files
  list, show       inspect catalog objects and print their definitions
  catalog          capture an offline object snapshot (for version upgrades)
  profile          profile table data for migration validation
  compare          compare tables/objects (table, data, definitions, snapshots, profiles)
  exec             run SQL statements and report each result
  sqlfuzz          MyBatis random-SQL two-database comparison (gen/run/cmp pipeline)
  encrypt          encrypt a password for use on the command line
  version          print version, commit, build time and Go version

Features:
  - DEL (delimited ASCII), SQL and Parquet file formats
  - Secure password encryption (AES-256-GCM, key from IMEX_KEY)
  - Command log file (--messages) and console/text logging (--log-format)
  - Import modes: insert, insert_update, replace
  - Parallel export/import with automatic primary-key sharding
  - Column mapping, format-scoped options and DEL layout controls`,
	SilenceErrors: true,
	SilenceUsage:  true,
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version information",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("imex version %s\n", common.Version)
		fmt.Printf("Git commit: %s\n", common.GitCommit)
		fmt.Printf("Build time: %s\n", common.BuildTime)
		fmt.Printf("Go version: %s\n", common.GoVersion)
	},
}

func init() {
	// Sync ldflags-injected version info to common package.
	common.Version = Version
	common.BuildTime = BuildTime
	common.GitCommit = GitCommit

	// Disable cobra auto-generated completion subcommand.
	rootCmd.CompletionOptions.DisableDefaultCmd = true

	// Every flag-parsing failure (unknown flag, bad enum/duration/bool value) is
	// a parameter problem, so it must exit 2 like the explicit validators rather
	// than being reported as a runtime failure.
	rootCmd.SetFlagErrorFunc(flagErrorUsage)

	// --- Persistent flags (appear on root, inherited by export/import) ---

	rootCmd.PersistentFlags().BoolVar(&errorStack, "error-stack", false,
		"Print full error call stack on failure (also enabled via IMEX_ERROR_STACK=1)")

	rootCmd.PersistentFlags().BoolVar(&echoSQLValues, "echo-sql-values", false,
		"Echo real row values in failed SQL and db interaction logs, not redacted tags (also IMEX_ECHO_SQL_VALUES=1)")

	rootCmd.PersistentFlags().BoolVar(&noSQLTag, "no-sql-tag", false,
		"Do not prepend the /* imex:<commit> */ comment to statements (also IMEX_NO_SQL_TAG=1)")

	// PersistentPreRunE: apply global switches before any subcommand runs.
	// This runs before flag validation in RunE, so log format is active even
	// for usage errors.
	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		// Resolve env-var overrides for persistent bool flags.
		common.ErrorStack = errorStack || envTruthy("IMEX_ERROR_STACK")
		common.EchoSQLValues = echoSQLValues || envTruthy("IMEX_ECHO_SQL_VALUES")
		common.NoSQLTag = noSQLTag || envTruthy("IMEX_NO_SQL_TAG")

		// Resolve --log-format env override.
		if v := os.Getenv("IMEX_LOG_FORMAT"); strings.TrimSpace(v) != "" {
			logFormat = strings.TrimSpace(v)
		}
		// A typo here would otherwise silently fall back to the console layout,
		// while every other parameter mismatch is a usage error. Check it before
		// applying, so the failure itself is still reported in a valid layout.
		if err := validateLogFormat(logFormat); err != nil {
			return err
		}
		common.LogFormat = logFormat

		// --messages/-m hands the command log over to a file: with it, every
		// record goes to the file instead of to stderr, so the terminal stays
		// silent and the file is the run's only account. The file is appended to,
		// as DB2's MESSAGES option does; opening it here, before the version
		// banner, makes the banner this run's first record even when older runs
		// already occupy the file. It also happens before RunE validation, so even
		// a usage error is recorded. The exit code is unaffected, so a script can
		// still tell success from failure without reading the file.
		if path := strings.TrimSpace(messagesPath); path != "" {
			if err := common.OpenLogFile(path); err != nil {
				return err
			}
		}

		// Apply log format BEFORE any validation so errors use chosen style.
		common.ApplyLogFormat()

		// Version banner must be the first log line of a run — for the commands
		// that actually do work. `version` is excluded: its entire job is to
		// print those same four fields, so prefixing it with a log record would
		// duplicate the output and make `imex version` unusable in pipelines
		// and version greps.
		commandName := cmd.Name()
		if cmd.Parent() != nil && cmd.Parent().Name() == "list" {
			commandName = "list " + commandName
		}
		if commandName != "version" {
			common.LogVersion(commandName)
		}

		return nil
	}

	rootCmd.AddCommand(exportCmd)
	rootCmd.AddCommand(importCmd)
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(newCompareCmd())
	// newSqlfuzzCmd is added by sqlfuzz.go's init(), like encryptCmd.
	// encryptCmd is added by encrypt.go's init()
}

// flagErrorUsage turns a pflag parsing failure into a usage error (exit 2).
// On a dispatch parent such as "list" or "show", an unknown shorthand is
// usually a connection option attached to the wrong command level: the parent
// owns no connection flags, they live on the object subcommands. So the
// concrete thing missing is that object subcommand, not a flag value.
func flagErrorUsage(c *cobra.Command, err error) error {
	if isDispatchParent(c) && strings.Contains(err.Error(), "unknown shorthand flag") {
		return common.Usagef("%v; %s", err, dispatchParentHint(c))
	}
	return common.Usagef("%v", err)
}

// isDispatchParent matches commands that only dispatch to object subcommands:
// they have both a parent and children, but no --host flag of their own. That
// leaves out root (no parent), version/encrypt (no children) and every leaf
// (which does own the connection flags).
func isDispatchParent(c *cobra.Command) bool {
	return c != nil && c.HasParent() && c.HasSubCommands() && c.Flags().Lookup("host") == nil
}

// dispatchParentObjects returns the object names a dispatch parent accepts, in
// the same order its own "requires an object" message prints them. Cobra sorts
// Commands() alphabetically, so go through the registries instead of guessing.
func dispatchParentObjects(c *cobra.Command) []string {
	switch c.Name() {
	case "list":
		return list.FullNames()
	case "show":
		return show.FullNames()
	}
	names := make([]string, 0, len(c.Commands()))
	for _, sub := range c.Commands() {
		if !sub.Hidden {
			names = append(names, sub.Name())
		}
	}
	return names
}

// dispatchParentHint is one sentence that names what is actually missing: an
// object subcommand. Two callers share it so the wording cannot drift: the
// flag-error hook attaches it to an "unknown shorthand flag" on a parent, and
// the parent's own RunE returns it when no object was given at all. A parent
// owns no connection flags, so in either case the object was left out; list the
// valid objects rather than explaining the "-h is help, not host" split.
func dispatchParentHint(c *cobra.Command) string {
	return fmt.Sprintf("%s needs an object subcommand: %s",
		c.CommandPath(), strings.Join(dispatchParentObjects(c), ", "))
}

// envTruthy reports whether the named env var is set to a truthy value
// (1/true/yes/on, case-insensitive, trimmed).
func envTruthy(name string) bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv(name)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

// Execute runs the root command and surfaces errors, optionally with stack traces.
func Execute() error {
	// When the effective locale is zh_CN, render the whole --help surface in
	// Simplified Chinese (including command aliases); every other locale keeps
	// the byte-identical English tree and templates. Restore afterwards so a
	// second Execute in the same process (tests) starts clean.
	restore := localizeHelp(rootCmd)
	defer restore()
	err := rootCmd.Execute()
	// A compare --fail-on-diff result is a successful run whose report simply
	// found real differences; it is not a command failure. main.go turns it
	// into exit code 3, but logging it as "command failed" would mislead the
	// --messages file and the console.
	if err != nil && !common.IsDifferencesError(err) {
		if common.ErrorStack {
			common.Logger.Error("command failed", "error", fmt.Sprintf("%+v", err))
		} else {
			common.Logger.Error("command failed", "error", err.Error())
		}
	}
	// The run is what the --messages file records, so it is closed last, after
	// the failure above has been logged. CloseLogFile restores stderr first, so
	// this very record cannot be lost together with the file.
	if cerr := common.CloseLogFile(); cerr != nil {
		common.Logger.Error("failed to close message file", "error", cerr.Error())
	}
	return err
}

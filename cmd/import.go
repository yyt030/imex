package cmd

import (
	"context"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	_import "github.com/imex/internal/import"
	"github.com/pkg/errors"
	"github.com/spf13/cobra"
)

var importCfg = config.NewImportConfig()

var importCmd = &cobra.Command{
	Use:     "import",
	Aliases: []string{"imp"},
	Args:    cobra.NoArgs,
	Short:   "Import table data from DEL, SQL or Parquet",
	Long: `Import data from a DEL (delimited ASCII), SQL, or Parquet format file into a
MySQL, PostgreSQL, Dameng or GaussDB database.

Examples:
  # Basic import from DEL format
  imex import --host 127.0.0.1 -u root -p pass -D mydb \
    -i /backup/users.del -t users

  # Import from Parquet format
  imex import --host 127.0.0.1 -u root -p pass -D mydb \
    -i /backup/users.parquet -f parquet -t users

  # Import with insert_update mode
  imex import --host 127.0.0.1 -u root -p pass -D mydb \
    -i /backup/users.del --mode insert_update -t users

  # Import a SQL dump (any CREATE/DDL lines are skipped; only the INSERT data
  # is loaded, into a table that must already exist)
  imex import --host 127.0.0.1 -u root -p pass -D mydb \
    -i /backup/users.sql -f sql -t users`,
	SilenceUsage: true,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Apply --default-charset override if explicitly provided.
		if importDefaultCharset != "" {
			importCfg.DefaultCharset = importDefaultCharset
		}
		// Resolve --compress: explicit flag > "" (auto/suffix; no env override).
		importCfg.Compress = resolveCompress(importCompress, "")

		// Fill the connection fields the run left unset from the environment
		// (IMEX_ENGINE, IMEX_HOST, IMEX_PORT, IMEX_USER, IMEX_PASSWORD, IMEX_DATABASE),
		// before the required-parameter checks. See applyConnEnv
		// for the precedence rule and why it differs from the IMEX_* switches.
		connEnv, err := applyConnEnv(cmd.Flags(), &importCfg.Config)
		if err != nil {
			return err
		}

		// Required connection parameters.
		if importCfg.Host == "" {
			return common.Usagef("--host is required")
		}
		if importCfg.User == "" {
			return common.Usagef("--user is required")
		}
		if importCfg.Password == "" {
			return common.Usagef("--password is required (or set IMEX_PASSWORD)")
		}
		if importCfg.Database == "" {
			return common.Usagef("--database is required")
		}
		if importCfg.Input == "" {
			return common.Usagef("--input is required")
		}
		if importCfg.Table == "" {
			return common.Usagef("--table is required")
		}

		// Resolve password securely.
		password, err := common.ResolvePassword(importCfg.Password)
		if err != nil {
			return errors.Wrap(err, "failed to resolve password")
		}
		importCfg.Password = password

		// Parse delimiters.
		if err := parseImportDelimiters(); err != nil {
			return err
		}

		// Validate all parameters (order: threads → batch-size → pipeline-buffer → rest).
		if err := validateImportConfig(cmd, importCfg); err != nil {
			return err
		}

		// Init logger with user's chosen level.
		common.InitLogger(importCfg.LogLevel)
		logConnEnv(connEnv)

		// Parse session variables.
		vars, err := parseSessionVars(importCfg.Engine, importCfg.SessionVars)
		if err != nil {
			// Malformed --session-var values are parameter errors: report them
			// as usage errors so they exit 2 like every other validation.
			return common.Usagef("%v", err)
		}
		importCfg.Vars = vars
		if len(vars) > 0 {
			common.Logger.Info("session variables will be set on every connection", "vars", importCfg.SessionVars)
		}

		importer, err := _import.NewImporter(importCfg)
		if err != nil {
			return errors.Wrap(err, "failed to create importer")
		}
		defer importer.Close()

		ctx := context.Background()
		if err := importer.Import(ctx); err != nil {
			return errors.Wrap(err, "import failed")
		}

		return nil
	},
}

func init() {
	registerImportFlags(importCmd)
}

// parseImportDelimiters parses DEL format delimiter strings.
func parseImportDelimiters() error {
	var err error
	if importCfg.DelModifier.CharDel, err = common.ParseCharDelimiter(importCfg.DelModifier.CharDel); err != nil {
		return common.Usagef("invalid --char-del: %v", err)
	}
	if importCfg.DelModifier.ColDel, err = common.ParseDelimiter(importCfg.DelModifier.ColDel); err != nil {
		return common.Usagef("invalid --col-del: %v", err)
	}
	if importCfg.DelModifier.RowDel, err = common.ParseDelimiter(importCfg.DelModifier.RowDel); err != nil {
		return common.Usagef("invalid --row-del: %v", err)
	}
	if importCfg.DelModifier.Escape, err = common.ParseEscape(importCfg.DelModifier.Escape); err != nil {
		return common.Usagef("invalid --escape: %v", err)
	}
	return nil
}

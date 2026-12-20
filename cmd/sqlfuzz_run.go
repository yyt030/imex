package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/sqlfuzz"
)

// newSqlfuzzRunCmd builds `imex sqlfuzz run`: execute a generated SQL file set
// against a single database and write a structured JSONL report. Run owns one
// connection on purpose — the same set is run once per database to produce the
// two reports cmp consumes.
func newSqlfuzzRunCmd() *cobra.Command {
	cfg := config.NewSqlfuzzRunConfig()
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Execute a generated SQL file set on one database and write a report",
		Long: `Execute every SQL file in --sql-dir against a single database and write a
JSONL report (one case per line) with status, statement kind, wall-clock timings
(avg/min/max/p95 in ms) and the representative outcome.

Statement kind is detected from the leading SQL keyword. SELECT/WITH are run as
queries and record the normalised result set; INSERT/UPDATE/DELETE are run inside
a transaction, recording the affected-row count. By default the transaction is
ALWAYS rolled back, so nothing is persisted and every repeat is idempotent —
affected-row counts and timings stay comparable across the two databases.

Pass --commit to commit DML transactions instead of rolling them back, persisting
the writes. A commit mutates the data and makes affected-row counts non-idempotent,
so committed DML runs exactly once: --warmup and --repeat are ignored for it.
SELECT is read-only and keeps the --warmup/--repeat schedule in both modes.

By default one .sql file is one statement. Pass --multi-statement to let a file
hold several statements separated by a semicolon at the end of a line (trailing
whitespace or a line comment is fine; semicolons inside strings, identifiers or
comments are ignored). Each statement becomes its own report case with id
"<file-id>#<n>", so a hand-built SQL directory needs no XML, sample or manifest.

Run deliberately connects to one database. To compare two databases, run this
command twice — once per side — and pass the two reports to sqlfuzz compare. Every
SQL file is executed --warmup times untimed, then --repeat times timed; the
first successful outcome is kept as the representative result. A SQL error is
recorded in the report, not fatal, so one side erroring and the other not is
itself a finding.

By default the full normalised rows are stored so sqlfuzz compare can point at the first
differing cell. --digest-only stores a result digest instead, which is compact
but can only say whether results match, not where they differ.

  imex sqlfuzz run --sql-dir ./fuzzsql --report ./left.jsonl \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw --repeat 5 --warmup 1`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSqlfuzzRun(cmd, cfg)
		},
	}
	registerSqlfuzzRunFlags(cmd, cfg)
	return cmd
}

func registerSqlfuzzRunFlags(cmd *cobra.Command, cfg *config.SqlfuzzRunConfig) {
	f := cmd.Flags()
	registerConnFlags(f, &cfg.Config, connFlagOpts{
		HelpLabel:      "help for run",
		DatabaseUsage:  "Database the SQL files run in (also IMEX_DATABASE)",
		CharsetTarget:  &cfg.DefaultCharset,
		CharsetDefault: config.DefaultCharset,
		CharsetUsage:   "Connection charset",
		MessagesUsage:  "Log/error file; the JSONL report goes to --report",
	})
	f.StringVar(&cfg.SQLDir, "sql-dir", "", "Directory of SQL files + manifest.jsonl (required)")
	f.StringVar(&cfg.Report, "report", "", "Path of the JSONL report (required)")
	f.IntVar(&cfg.Repeat, "repeat", config.DefaultSqlfuzzRepeat, "Timed executions per statement (avg/min/max/p95)")
	f.IntVar(&cfg.Warmup, "warmup", config.DefaultSqlfuzzWarmup, "Untimed warm-up executions per statement")
	f.BoolVar(&cfg.Commit, "commit", false, "Commit DML transactions instead of rolling back (DML runs once, no repeats)")
	f.BoolVar(&cfg.MultiStatement, "multi-statement", false, "Split each .sql file into statements at line-end semicolons")
	f.BoolVar(&cfg.DigestOnly, "digest-only", false, "Store a result digest instead of the full normalised rows")
	f.BoolVar(&cfg.FailFast, "fail-fast", false, "Stop on the first statement error instead of recording it")
}

func runSqlfuzzRun(cmd *cobra.Command, cfg *config.SqlfuzzRunConfig) error {
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Config)
	if err != nil {
		return err
	}
	engine, err := parseEngine(cfg.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Config, engine)

	if err := validateSqlfuzzRunConfig(cfg); err != nil {
		return err
	}

	pwd, err := common.ResolvePassword(cfg.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve password")
	}
	cfg.Password = pwd

	common.InitLogger(cfg.LogLevel)
	logConnEnv(connEnv)

	// Read the manifest to learn id/seq per file. If --no SQL files are named
	// there, fall back to the file stem so a hand-built SQL set still runs.
	byFile := map[string]sqlfuzz.ManifestEntry{}
	if manifest, mErr := sqlfuzz.ReadManifest(cfg.SQLDir); mErr == nil {
		for _, e := range manifest {
			byFile[e.File] = e
		}
	}

	files, err := sqlfuzz.SQLFileNames(cfg.SQLDir)
	if err != nil {
		return errors.Wrap(err, "failed to list SQL files")
	}
	if len(files) == 0 {
		return common.Usagef("no .sql files in --sql-dir %s", cfg.SQLDir)
	}

	db, err := openDatabase(engine, &cfg.Config)
	if err != nil {
		return errors.Wrap(err, "failed to connect to database")
	}
	defer db.Close()
	pingCtx, cancelPing := context.WithTimeout(cmd.Context(), cfg.ConnectTimeout)
	defer cancelPing()
	if err := common.PingWithRetry(pingCtx, db, backend.Must(engine).TransientError); err != nil {
		return err
	}

	execCtx, cancelExec := context.WithTimeout(cmd.Context(), cfg.SocketReadTimeout)
	defer cancelExec()

	cases := make([]sqlfuzz.ReportCase, 0, len(files))
	for _, path := range files {
		base := filepath.Base(path)
		sqlBytes, err := os.ReadFile(path)
		if err != nil {
			return errors.Wrapf(err, "failed to read %s", path)
		}
		text := strings.TrimSpace(string(sqlBytes))
		if text == "" {
			continue
		}
		baseID, baseSeq := sqlfuzz.IDSeqFromFileName(base)
		if entry, ok := byFile[base]; ok {
			baseID, baseSeq = entry.ID, entry.Seq
		}

		// In multi-statement mode a file may hold several statements separated
		// by line-end semicolons. Each becomes its own report case; id/seq are
		// derived from the file's (id,seq) plus a 1-based statement index so
		// cmp can pair them across the two databases.
		statements := []string{text}
		if cfg.MultiStatement {
			statements = sqlfuzz.SplitSQLStatements(text)
		}
		for stmtIdx, sqlText := range statements {
			sqlText = strings.TrimSpace(sqlText)
			if sqlText == "" {
				continue
			}
			id, seq := baseID, baseSeq
			if cfg.MultiStatement {
				id = fmt.Sprintf("%s#%d", baseID, stmtIdx+1)
				seq = baseSeq*1000 + stmtIdx + 1
			}

			res := sqlfuzz.RunRepeated(execCtx, db, sqlText, cfg.Warmup, cfg.Repeat, cfg.Commit)
			rc := sqlfuzz.ReportCase{
				ID:           id,
				Seq:          seq,
				SQLSHA256:    sqlfuzz.Sha256Text(sqlText),
				SQL:          sqlText,
				Kind:         res.Kind,
				Status:       res.Status,
				ElapsedMS:    res.Stats,
				RowsAffected: res.RowsAffected,
				Error:        res.ErrorText,
			}
			if res.Kind.IsDML() {
				// DML has no result set; RowsAffected is the representative outcome.
			} else if cfg.DigestOnly {
				rc.RowsDigest = sqlfuzz.RowsDigest(res.Columns, res.Rows)
			} else {
				rc.Columns = res.Columns
				rc.Rows = res.Rows
			}
			cases = append(cases, rc)

			if res.Status == "error" {
				common.Logger.Warn("sqlfuzz run statement error", "file", base, "stmt", stmtIdx+1, "error", res.ErrorText)
				if cfg.FailFast {
					return errors.Errorf("statement %s#%d failed: %s", base, stmtIdx+1, res.ErrorText)
				}
			}
		}
	}

	if err := sqlfuzz.WriteReport(cfg.Report, cases); err != nil {
		return errors.Wrap(err, "failed to write report")
	}
	common.Logger.Info("sqlfuzz run completed",
		"statements", len(cases), "report", cfg.Report,
		"repeat", cfg.Repeat, "warmup", cfg.Warmup)
	return nil
}

func validateSqlfuzzRunConfig(cfg *config.SqlfuzzRunConfig) error {
	if strings.TrimSpace(cfg.SQLDir) == "" {
		return common.Usagef("--sql-dir is required")
	}
	if strings.TrimSpace(cfg.Report) == "" {
		return common.Usagef("--report is required")
	}
	if cfg.Repeat < 1 {
		return common.Usagef("--repeat must be >= 1")
	}
	if cfg.Warmup < 0 {
		return common.Usagef("--warmup must be >= 0")
	}
	if cfg.Host == "" || cfg.User == "" || cfg.Password == "" {
		return common.Usagef("connection requires --host, --user and --password")
	}
	if cfg.Database == "" {
		return common.Usagef("--database is required")
	}
	if err := validateCharset(cfg.DefaultCharset, "sqlfuzz run", backend.Must(parseEngineOrMySQL(cfg.Engine))); err != nil {
		return err
	}
	if err := validateDistinctPaths("report", cfg.Report, false); err != nil {
		return err
	}
	return nil
}

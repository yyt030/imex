package cmd

import (
	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
)

// newSqlfuzzCmd builds `imex sqlfuzz` as a pure parent command. The
// stage-oriented pipeline is the only supported form:
//
//	sqlfuzz baseline two databases -> baseline data consistency verdict (alias: bl)
//	sqlfuzz sample  database -> sampler JSON snapshot (alias: samp)
//	sqlfuzz generate XML -> SQL files + manifest
//	sqlfuzz run     SQL files -> JSONL report (one database)
//	sqlfuzz compare  two reports -> difference analysis
//
// baseline is an optional stage-0 preflight that connects to both databases and
// checks they hold identical seed data (so downstream diffs are attributable to
// version, not data drift). sample is an optional helper producing the snapshot
// gen can replay offline. The gen/run/cmp stages are plain file-to-file filters,
// so any stage can be inspected, replaced or re-run independently. The bare
// command never connects to a database: it only prints a usage hint and exits 2,
// matching the other pure parent commands (compare/list/show).
func newSqlfuzzCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sqlfuzz",
		Short: "MyBatis random-SQL two-database comparison (gen/run/cmp pipeline)",
		Long: `Generate random SELECTs from a MyBatis mapper and compare two databases.

The work is a stage-oriented pipeline; pick one stage as a subcommand:

  sqlfuzz baseline check both databases hold identical baseline table data (alias: bl)
  sqlfuzz sample   sample values/columns into a reusable JSON snapshot (alias: samp)
  sqlfuzz generate parse XML, sample values, write <id>.<seq>.sql files + manifest
  sqlfuzz run      execute a SQL file set on one database, write a JSONL report
  sqlfuzz compare  compare two run reports row by row, write a difference analysis
  sqlfuzz report   aggregate gen/run/cmp artifacts into a unified Excel report (alias: rpt)

baseline is an optional stage-0 preflight: it connects to both databases and
verifies they start from identical data, so any SQL difference found later is
attributable to the version upgrade rather than data drift. Run it first with
--fail-on-diff to block the upgrade before trusting any comparison.

sample is optional: run it once to capture a snapshot, then hand that snapshot
to generate with --sample-file and generate SQL offline, as many times as you like.
generate/run/compare are independent file-to-file filters. Run generate once, run the result
against each database, then compare the two reports:

  imex sqlfuzz baseline -t users -E mysql -h dbA -D db1 -u root -p pw \
    --to-engine mysql --to-host dbB --to-database db2 --to-user root --to-password pw --to-table users --fail-on-diff
  imex sqlfuzz generate --xml UserMapper.xml --out-dir ./fuzzsql \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw --sample-table users --seed 42
  imex sqlfuzz run --sql-dir ./fuzzsql --report ./left.jsonl -E mysql -h dbA -D db1 -u root -p pw
  imex sqlfuzz run --sql-dir ./fuzzsql --report ./right.jsonl -E pg -h dbB -D db2 -u u -p pw
  imex sqlfuzz compare --left-report ./left.jsonl --right-report ./right.jsonl --fail-on-diff

report is an optional offline aggregator: point it at a directory of per-XML
gen/run/cmp artifacts and it renders one unified Excel report with an overview,
per-statement detail and totals — no database connection needed.

Running "imex sqlfuzz" without a subcommand prints this hint and does not
connect to either database. Pick baseline, sample, generate, run, compare or report to run a stage.`,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return common.Usagef("sqlfuzz needs a subcommand: baseline, sample, generate, run, compare or report")
			}
			return common.Usagef("unknown subcommand %q: expected baseline, sample, generate, run, compare or report", args[0])
		},
	}

	cmd.AddCommand(newSqlfuzzBaselineCmd())
	cmd.AddCommand(newSqlfuzzSampleCmd())
	cmd.AddCommand(newSqlfuzzGenCmd())
	cmd.AddCommand(newSqlfuzzRunCmd())
	cmd.AddCommand(newSqlfuzzCmpCmd())
	cmd.AddCommand(newSqlfuzzReportCmd())
	return cmd
}

func init() {
	rootCmd.AddCommand(newSqlfuzzCmd())
}

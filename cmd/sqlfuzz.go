package cmd

import (
	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
)

// newSqlfuzzCmd builds `imex sqlfuzz` as a pure parent command. The
// stage-oriented pipeline is the only supported form:
//
//	sqlfuzz sample  database -> sampler JSON snapshot (alias: samp)
//	sqlfuzz gen     XML -> SQL files + manifest
//	sqlfuzz run     SQL files -> JSONL report (one database)
//	sqlfuzz cmp     two reports -> difference analysis
//
// sample is an optional helper producing the snapshot gen can replay offline.
// The gen/run/cmp stages are plain file-to-file filters, so any stage can be inspected,
// replaced or re-run independently. The bare command never connects to a
// database: it only prints a usage hint and exits 2, matching the other pure
// parent commands (compare/list/show).
func newSqlfuzzCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sqlfuzz",
		Short: "MyBatis random-SQL two-database comparison (gen/run/cmp pipeline)",
		Long: `Generate random SELECTs from a MyBatis mapper and compare two databases.

The work is a three-stage file pipeline; pick one stage as a subcommand:

  sqlfuzz sample sample values/columns into a reusable JSON snapshot (alias: samp)
  sqlfuzz gen   parse XML, sample values, write <id>.<seq>.sql files + manifest
  sqlfuzz run   execute a SQL file set on one database, write a JSONL report
  sqlfuzz cmp   compare two run reports row by row, write a difference analysis

sample is optional: run it once to capture a snapshot, then hand that snapshot
to gen with --sample-file and generate SQL offline, as many times as you like.
gen/run/cmp are independent file-to-file filters. Run gen once, run the result
against each database, then cmp the two reports:

  imex sqlfuzz gen --xml UserMapper.xml --out-dir ./fuzzsql \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw --sample-table users --seed 42
  imex sqlfuzz run --sql-dir ./fuzzsql --report ./left.jsonl -E mysql -h dbA -D db1 -u root -p pw
  imex sqlfuzz run --sql-dir ./fuzzsql --report ./right.jsonl -E pg -h dbB -D db2 -u u -p pw
  imex sqlfuzz cmp --left-report ./left.jsonl --right-report ./right.jsonl --fail-on-diff

Running "imex sqlfuzz" without a subcommand prints this hint and does not
connect to either database. Pick sample, gen, run or cmp to run a stage.`,
		Args:         cobra.ArbitraryArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return common.Usagef("sqlfuzz needs a subcommand: sample, gen, run or cmp")
			}
			return common.Usagef("unknown subcommand %q: expected sample, gen, run or cmp", args[0])
		},
	}

	cmd.AddCommand(newSqlfuzzSampleCmd())
	cmd.AddCommand(newSqlfuzzGenCmd())
	cmd.AddCommand(newSqlfuzzRunCmd())
	cmd.AddCommand(newSqlfuzzCmpCmd())
	return cmd
}

func init() {
	rootCmd.AddCommand(newSqlfuzzCmd())
}

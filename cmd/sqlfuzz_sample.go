package cmd

import (
	"context"
	"os"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/sqlfuzz"
)

// newSqlfuzzSampleCmd builds `imex sqlfuzz sample` (alias `samp`): sample
// values and columns from one database and persist them as a JSON snapshot,
// with no SQL generation. The snapshot is exactly what `sqlfuzz generate
// --sample-file` reads, so sampling can be done once and replayed offline.
func newSqlfuzzSampleCmd() *cobra.Command {
	cfg := config.NewSqlfuzzSampleConfig()
	cmd := &cobra.Command{
		Use:     "sample",
		Aliases: []string{"samp"},
		Short:   "Sample values/columns from a database into a reusable JSON snapshot",
		Long: `Sample values and columns from one database and write them as a JSON
snapshot — the same file ` + "`sqlfuzz generate --sample-file`" + ` reads. This command
only samples: it parses no mapper and generates no SQL. Run it once, then feed
the snapshot to generate as many times as you like, fully offline.

Tables to sample come from --sample-table. When that flag is absent and --xml
is given, the tables are inferred from the mapper's FROM/JOIN/UPDATE/INTO
clauses (the same inference generate uses); explicit --sample-table always wins.
At least one of --sample-table or --xml is required.

By default each table is read with SELECT * FROM <table> LIMIT n and values are
folded to text, recording three things in the snapshot: per-column value pools
(for #{} binds), real column names (for ${} substitutions), and each column's
refined type family (so generate can quote literals correctly). The same lower-cased
column name across tables shares one pool.

--stratify-by turns on stratified sampling: for each named column the distinct
non-NULL values are discovered (capped by --stratify-groups), then each stratum
contributes up to --sample-rows rows. That keeps a small account in the pools
even when a large account dominates the table. Multiple columns are sampled
independently; NULL is not treated as a stratum.

  imex sqlfuzz sample --sample-table users --sample-table orders \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw -o ./sample.json
  imex sqlfuzz sample --xml UserMapper.xml \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw -o ./sample.json --sample-rows 100
  imex sqlfuzz sample --sample-table orders --stratify-by account_id \
    --stratify-groups 8 --sample-rows 20 \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw -o ./sample.json

With no --output the snapshot is written to stdout, so it composes with a shell
redirect. --messages takes only the log and errors; the snapshot never goes
there, exactly as for the other commands.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSqlfuzzSample(cmd, cfg)
		},
	}
	registerSqlfuzzSampleFlags(cmd, cfg)
	return cmd
}

func registerSqlfuzzSampleFlags(cmd *cobra.Command, cfg *config.SqlfuzzSampleConfig) {
	f := cmd.Flags()
	registerConnFlags(f, &cfg.Left, connFlagOpts{
		HelpLabel:         "help for sample",
		DatabaseUsage:     "Database to sample from (also IMEX_DATABASE)",
		CharsetTarget:     &cfg.Left.DefaultCharset,
		CharsetDefault:    config.DefaultCharset,
		CharsetUsage:      "Connection charset for the sampling side",
		MessagesUsage:     "Log/error file; the snapshot never goes here",
		OutputTarget:      &cfg.Out,
		NoOverwriteTarget: &cfg.NoOverwrite,
		OutputUsage:       "Write the snapshot JSON here (stdout otherwise)",
	})
	f.StringVar(&cfg.XML, "xml", "", "Optional MyBatis mapper XML to infer sample tables from")
	f.StringSliceVar(&cfg.SampleTables, "sample-table", nil,
		"Table to sample values/columns from (repeatable or comma-separated)")
	f.IntVar(&cfg.SampleRows, "sample-rows", config.DefaultSqlfuzzSampleRows,
		"Rows to sample per table, or per stratum with --stratify-by (LIMIT)")
	f.StringSliceVar(&cfg.StratifyBy, "stratify-by", nil,
		"Column whose distinct values define sample strata (repeatable or comma-separated)")
	f.IntVar(&cfg.StratifyGroups, "stratify-groups", config.DefaultSqlfuzzStratifyGroups,
		"Max distinct values sampled per --stratify-by column")
	f.StringVar(&cfg.StratifyOrder, "stratify-order", config.DefaultSqlfuzzStratifyOrder,
		"Order for discovering distinct --stratify-by values: asc (default) or random (OceanBase SAMPLE+LIMIT; other engines ORDER BY random+LIMIT)")
	f.Int64Var(&cfg.SampleSeed, "sample-seed", config.DefaultSqlfuzzSampleSeed,
		"Seed for --stratify-order random (0 = current time; fixed seed reproduces the same stratum values)")
}

func runSqlfuzzSample(cmd *cobra.Command, cfg *config.SqlfuzzSampleConfig) error {
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Left)
	if err != nil {
		return err
	}
	engine, err := parseEngine(cfg.Left.Engine)
	if err != nil {
		return err
	}
	applyEnginePort(cmd, &cfg.Left, engine)

	if err := validateSqlfuzzSampleConfig(cfg); err != nil {
		return err
	}
	if err := validateDistinctPaths("output", cfg.Out, true); err != nil {
		return err
	}

	leftPwd, err := common.ResolvePassword(cfg.Left.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve password")
	}
	cfg.Left.Password = leftPwd

	common.InitLogger(cfg.Left.LogLevel)
	logConnEnv(connEnv)

	// The mapper is optional and only used to infer tables; a bad XML is a
	// local, fixable error, so parse it before dialling the database.
	var mapper *sqlfuzz.Mapper
	if strings.TrimSpace(cfg.XML) != "" {
		data, err := os.ReadFile(cfg.XML)
		if err != nil {
			return errors.Wrapf(err, "failed to read mapper XML %s", cfg.XML)
		}
		mapper, err = sqlfuzz.ParseMapper(data)
		if err != nil {
			return errors.Wrap(err, "failed to parse mapper XML")
		}
	}

	tables := cfg.SampleTables
	if len(tables) == 0 {
		inferred := sqlfuzz.ExtractSampleTables(mapper)
		if len(inferred) == 0 {
			return common.Usagef("no sample table given and none could be inferred from the mapper; pass --sample-table or --xml")
		}
		tables = inferred
		common.Logger.Info("sqlfuzz sample inferred sample tables from mapper", "tables", inferred)
	}

	sampler, err := sampleFromDB(cmd.Context(), engine, &cfg.Left, sqlfuzz.SampleOptions{
		Tables:         tables,
		Rows:           cfg.SampleRows,
		StratifyBy:     cfg.StratifyBy,
		StratifyGroups: cfg.StratifyGroups,
		StratifyOrder:  cfg.StratifyOrder,
		SampleSeed:     cfg.SampleSeed,
	})
	if err != nil {
		return err
	}
	common.Logger.Info("sqlfuzz sample completed", "source", "database", "tables", tables, "stratify_by", cfg.StratifyBy)

	data, err := sqlfuzz.SamplerJSON(sampler)
	if err != nil {
		return errors.Wrap(err, "failed to serialise sample snapshot")
	}
	sink := newResultSink(cfg.Out, cfg.NoOverwrite, cmd.OutOrStdout())
	if _, err := sink.Write(data); err != nil {
		return errors.Wrap(err, "failed to buffer sample snapshot")
	}
	if err := sink.Flush(); err != nil {
		return err
	}
	return nil
}

// sampleFromDB is the shared sampling core for `sqlfuzz sample` and the live-DB
// branch of `sqlfuzz generate`: connect, ping with retry, and sample the named
// tables. Keeping it in one place makes the two commands answer identically.
func sampleFromDB(ctx context.Context, engine backend.Engine, cfg *config.Config, opts sqlfuzz.SampleOptions) (*sqlfuzz.Sampler, error) {
	db, err := openDatabase(engine, cfg)
	if err != nil {
		return nil, errors.Wrap(err, "failed to connect to sampling database")
	}
	defer db.Close()
	pingCtx, cancel := context.WithTimeout(ctx, cfg.ConnectTimeout)
	defer cancel()
	if err := common.PingWithRetry(pingCtx, db, backend.Must(engine).TransientError); err != nil {
		return nil, err
	}
	sampleCtx, cancelSample := context.WithTimeout(ctx, cfg.SocketReadTimeout)
	defer cancelSample()
	sampler, err := sqlfuzz.SampleWithOptions(sampleCtx, db, string(engine), opts)
	if err != nil {
		return nil, errors.Wrap(err, "failed to sample database")
	}
	return sampler, nil
}

func validateSqlfuzzStratify(columns []string, groups int) error {
	for _, column := range columns {
		if strings.TrimSpace(column) == "" {
			return common.Usagef("--stratify-by contains an empty column name")
		}
	}
	if groups < 1 {
		return common.Usagef("--stratify-groups must be >= 1")
	}
	return nil
}

func validateSqlfuzzStratifyOrder(order string) error {
	if order != sqlfuzz.StratifyOrderAsc && order != sqlfuzz.StratifyOrderRandom {
		return common.Usagef("--stratify-order must be asc or random")
	}
	return nil
}

func validateSqlfuzzSampleConfig(cfg *config.SqlfuzzSampleConfig) error {
	if cfg.SampleRows < 1 {
		return common.Usagef("--sample-rows must be >= 1")
	}
	if err := validateSqlfuzzStratify(cfg.StratifyBy, cfg.StratifyGroups); err != nil {
		return err
	}
	if err := validateSqlfuzzStratifyOrder(cfg.StratifyOrder); err != nil {
		return err
	}
	if len(cfg.SampleTables) == 0 && strings.TrimSpace(cfg.XML) == "" {
		return common.Usagef("at least one of --sample-table or --xml is required")
	}
	if cfg.Left.Host == "" || cfg.Left.User == "" || cfg.Left.Password == "" {
		return common.Usagef("sampling connection requires --host, --user and --password")
	}
	if cfg.Left.Database == "" {
		return common.Usagef("--database (sampling side) is required")
	}
	if err := validateCharset(cfg.Left.DefaultCharset, "sqlfuzz sample", backend.Must(parseEngineOrMySQL(cfg.Left.Engine))); err != nil {
		return err
	}
	return nil
}

package cmd

import (
	"math/rand"
	"os"
	"strings"
	"time"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/sqlfuzz"
)

// newSqlfuzzGenCmd builds `imex sqlfuzz generate` (alias `gen`): parse one MyBatis mapper XML,
// sample values from a database (or an offline sample file), and write one
// executable SQL file per generated shape plus a manifest.jsonl.
func newSqlfuzzGenCmd() *cobra.Command {
	cfg := config.NewSqlfuzzGenConfig()
	cmd := &cobra.Command{
		Use:     "generate",
		Aliases: []string{"gen"},
		Short:   "Generate executable SQL files from a MyBatis mapper",
		Long: `Parse a single MyBatis mapper XML and write one executable SQL file per
randomly expanded statement shape, together with a manifest.jsonl that carries
the stable identity of each file (id, sequence, seed, SQL SHA-256). No database
is queried to execute the generated SQL — this command only generates files.

All four statement kinds are supported: <select> shapes are compared by result
set, while <insert>/<update>/<delete> shapes are run inside a transaction that
is always rolled back and compared by affected-row count. Generate treats them
identically — the kind is recorded in the manifest and honoured by sqlfuzz run.

Sample values for #{} binds and ${} substitutions are sampled from the left
connection. --sample-table is optional: when omitted the tables are inferred
from the mapper's FROM/JOIN clauses (an explicit --sample-table wins). An
offline --sample-file written by a previous run with --dump-sample can replace
the connection entirely, making generation byte-for-byte reproducible for a
fixed --seed without dialling any database.

--stratify-by turns on stratified sampling for a live database: each named
column's distinct values are sampled in turn, so small accounts are not drowned
out by large ones. It is rejected together with --sample-file, because an
offline snapshot already carries the final pools.

MyBatis dynamics are switches, not OGNL: <if> toggles, <choose> picks a branch,
<foreach> emits a few items and <include> expands a <sql> part. --gen-mode random
(the default) draws --iterations-per-id shapes per id from the seeded RNG;
--gen-mode exhaustive enumerates every branch combination (capped by --max-shapes,
and rejecting dynamic <include refid>). All statement bodies (select/insert/
update/delete) are used; <selectKey> is skipped. With a fixed --seed the whole
output directory is reproducible and can be diffed or committed.

  imex sqlfuzz generate --xml UserMapper.xml --out-dir ./fuzzsql \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw \
    --iterations-per-id 10 --seed 42
  imex sqlfuzz generate --xml UserMapper.xml --out-dir ./fuzzsql \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw \
    --stratify-by account_id --stratify-groups 8 --sample-rows 20
  imex sqlfuzz generate --xml UserMapper.xml --out-dir ./fuzzsql \
    -E mysql -h 127.0.0.1 -D db1 -u root -p pw \
    --gen-mode exhaustive --max-shapes 10000

Tables to sample are read from the mapper's FROM/JOIN clauses; add
--sample-table to override. Then run the set against each database with
sqlfuzz run and compare with sqlfuzz compare.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSqlfuzzGen(cmd, cfg)
		},
	}
	registerSqlfuzzGenFlags(cmd, cfg)
	return cmd
}

func registerSqlfuzzGenFlags(cmd *cobra.Command, cfg *config.SqlfuzzGenConfig) {
	f := cmd.Flags()
	registerConnFlags(f, &cfg.Left, connFlagOpts{
		HelpLabel:      "help for generate",
		DatabaseUsage:  "Database on the sampling side (also IMEX_DATABASE)",
		CharsetTarget:  &cfg.Left.DefaultCharset,
		CharsetDefault: config.DefaultCharset,
		CharsetUsage:   "Connection charset for the sampling side",
		MessagesUsage:  "Log/error file; the file manifest goes to --out-dir",
	})
	f.StringVar(&cfg.XML, "xml", "", "Path to the MyBatis mapper XML (required)")
	f.StringVar(&cfg.OutDir, "out-dir", "", "Directory for generated <id>.<seq>.sql files + manifest.jsonl (required)")
	f.StringVar(&cfg.SampleFile, "sample-file", "", "Offline sampler snapshot (JSON); skips the DB connection when set")
	f.StringVar(&cfg.DumpSample, "dump-sample", "", "Persist the sampler used to this JSON file (for offline replay)")
	f.StringSliceVar(&cfg.SampleTables, "sample-table", nil,
		"Table to sample values/columns from (repeatable or comma-separated; inferred from the mapper's FROM/JOIN when omitted)")
	f.IntVar(&cfg.SampleRows, "sample-rows", config.DefaultSqlfuzzSampleRows,
		"Rows to sample per table, or per stratum with --stratify-by (LIMIT)")
	f.StringSliceVar(&cfg.StratifyBy, "stratify-by", nil,
		"Column whose distinct values define sample strata (repeatable or comma-separated; live sampling only)")
	f.IntVar(&cfg.StratifyGroups, "stratify-groups", config.DefaultSqlfuzzStratifyGroups,
		"Max distinct values sampled per --stratify-by column")
	f.StringVar(&cfg.StratifyOrder, "stratify-order", config.DefaultSqlfuzzStratifyOrder,
		"Order for discovering distinct --stratify-by values: asc (default) or random (OceanBase SAMPLE+LIMIT; other engines ORDER BY random+LIMIT)")
	f.Int64Var(&cfg.SampleSeed, "sample-seed", config.DefaultSqlfuzzSampleSeed,
		"Seed for --stratify-order random (0 = current time; fixed seed reproduces the same stratum values)")
	f.Int64Var(&cfg.Seed, "seed", 0, "Random seed (0 = current time; a fixed seed reproduces a run byte-for-byte)")
	f.IntVar(&cfg.IterationsPerID, "iterations-per-id", config.DefaultSqlfuzzIterationsPerID, "Random SELECT shapes per <select id> (gen-mode random)")
	f.StringVar(&cfg.SelectID, "select-id", "", "Restrict generation to the statement id=... (select/insert/update/delete)")
	f.BoolVar(&cfg.Dedup, "dedup", false, "Drop duplicate generated SQL within an id, renumbering survivors")
	f.StringVar(&cfg.GenMode, "gen-mode", config.DefaultSqlfuzzGenMode, "Shape strategy: random (RNG draws) or exhaustive (all branch combinations)")
	f.IntVar(&cfg.MaxShapes, "max-shapes", config.DefaultSqlfuzzMaxShapes, "Max branch combinations per <select id> in exhaustive mode (0 = unlimited guard off)")
}

func runSqlfuzzGen(cmd *cobra.Command, cfg *config.SqlfuzzGenConfig) error {
	connEnv, err := applyConnEnv(cmd.Flags(), &cfg.Left)
	if err != nil {
		return err
	}
	leftEngine, err := parseEngine(cfg.Left.Engine)
	if err != nil {
		// Engine may be unset when running fully offline with --sample-file.
		if cfg.SampleFile == "" {
			return err
		}
	}
	if cfg.SampleFile == "" {
		applyEnginePort(cmd, &cfg.Left, leftEngine)
	}

	if err := validateSqlfuzzGenConfig(cfg); err != nil {
		return err
	}

	leftPwd, err := common.ResolvePassword(cfg.Left.Password)
	if err != nil {
		return errors.Wrap(err, "failed to resolve password")
	}
	cfg.Left.Password = leftPwd

	common.InitLogger(cfg.Left.LogLevel)
	logConnEnv(connEnv)

	// Parse the mapper before dialling: a bad XML is a local, fixable error.
	data, err := os.ReadFile(cfg.XML)
	if err != nil {
		return errors.Wrapf(err, "failed to read mapper XML %s", cfg.XML)
	}
	mapper, err := sqlfuzz.ParseMapper(data)
	if err != nil {
		return errors.Wrap(err, "failed to parse mapper XML")
	}
	statements := mapper.Statements
	if cfg.SelectID != "" {
		statements = nil
		for _, st := range mapper.Statements {
			if st.ID == cfg.SelectID {
				statements = append(statements, st)
			}
		}
		if len(statements) == 0 {
			return common.Usagef("no statement id=%q in mapper", cfg.SelectID)
		}
	}

	// Sample tables: explicit --sample-table wins; otherwise infer them from
	// the mapper's FROM/JOIN clauses. Only needed when sampling from a live DB
	// (offline --sample-file already carries its own column pools).
	if cfg.SampleFile == "" && len(cfg.SampleTables) == 0 {
		inferred := sqlfuzz.ExtractSampleTables(mapper)
		if len(inferred) == 0 {
			return common.Usagef("no sample table given and none could be inferred from the mapper's FROM/JOIN clauses; pass --sample-table or --sample-file")
		}
		cfg.SampleTables = inferred
		common.Logger.Info("sqlfuzz generate inferred sample tables from mapper", "tables", inferred)
	}

	var sampler *sqlfuzz.Sampler
	if cfg.SampleFile != "" {
		sampler, err = sqlfuzz.LoadSampler(cfg.SampleFile)
		if err != nil {
			return errors.Wrap(err, "failed to load sample file")
		}
		common.Logger.Info("sqlfuzz generate sampling", "source", "sample-file", "file", cfg.SampleFile)
	} else {
		sampler, err = sampleFromDB(cmd.Context(), leftEngine, &cfg.Left, sqlfuzz.SampleOptions{
			Tables:         cfg.SampleTables,
			Rows:           cfg.SampleRows,
			StratifyBy:     cfg.StratifyBy,
			StratifyGroups: cfg.StratifyGroups,
			StratifyOrder:  cfg.StratifyOrder,
			SampleSeed:     cfg.SampleSeed,
		})
		if err != nil {
			return err
		}
		common.Logger.Info("sqlfuzz generate sampling", "source", "database", "tables", cfg.SampleTables, "stratify_by", cfg.StratifyBy)
	}

	if cfg.DumpSample != "" {
		if err := sqlfuzz.SaveSampler(cfg.DumpSample, sampler); err != nil {
			return errors.Wrap(err, "failed to dump sample file")
		}
	}

	seed := cfg.Seed
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	rng := rand.New(rand.NewSource(seed))
	genMode, err := sqlfuzz.ParseGenMode(cfg.GenMode)
	if err != nil {
		return common.Usagef("--gen-mode: %v", err)
	}
	entries, err := sqlfuzz.GenerateFilesWithMode(cfg.OutDir, rng, sampler, statements, genMode, cfg.IterationsPerID, cfg.Dedup, cfg.MaxShapes)
	if err != nil {
		return errors.Wrap(err, "failed to generate SQL files")
	}
	for i := range entries {
		entries[i].Seed = seed
	}
	if err := sqlfuzz.WriteManifest(cfg.OutDir, entries); err != nil {
		return errors.Wrap(err, "failed to write manifest")
	}

	common.Logger.Info("sqlfuzz generate completed",
		"files", len(entries), "statements", len(statements), "out-dir", cfg.OutDir, "seed", seed)
	return nil
}

func validateSqlfuzzGenConfig(cfg *config.SqlfuzzGenConfig) error {
	if strings.TrimSpace(cfg.XML) == "" {
		return common.Usagef("--xml is required")
	}
	if strings.TrimSpace(cfg.OutDir) == "" {
		return common.Usagef("--out-dir is required")
	}
	// NOTE: --sample-table is optional. When absent (and not offline with
	// --sample-file), the tables are inferred from the parsed mapper's
	// FROM/JOIN clauses after ParseMapper; see runSqlfuzzGen.
	if cfg.IterationsPerID < 1 {
		return common.Usagef("--iterations-per-id must be >= 1")
	}
	if _, err := sqlfuzz.ParseGenMode(cfg.GenMode); err != nil {
		return common.Usagef("--gen-mode: %v", err)
	}
	if cfg.MaxShapes < 0 {
		return common.Usagef("--max-shapes must be >= 0")
	}
	if cfg.SampleRows < 1 {
		return common.Usagef("--sample-rows must be >= 1")
	}
	if cfg.SampleFile != "" && len(cfg.StratifyBy) > 0 {
		return common.Usagef("--stratify-by cannot be combined with --sample-file")
	}
	if err := validateSqlfuzzStratify(cfg.StratifyBy, cfg.StratifyGroups); err != nil {
		return err
	}
	if err := validateSqlfuzzStratifyOrder(cfg.StratifyOrder); err != nil {
		return err
	}
	if cfg.SampleFile == "" {
		if cfg.Left.Host == "" || cfg.Left.User == "" || cfg.Left.Password == "" {
			return common.Usagef("sampling connection requires --host, --user and --password")
		}
		if cfg.Left.Database == "" {
			return common.Usagef("--database (sampling side) is required")
		}
		if err := validateCharset(cfg.Left.DefaultCharset, "sqlfuzz generate", backend.Must(parseEngineOrMySQL(cfg.Left.Engine))); err != nil {
			return err
		}
	}
	return nil
}

// parseEngineOrMySQL is used only for charset validation when the engine may be
// unset (offline mode); offline mode skips charset validation entirely.
func parseEngineOrMySQL(value string) backend.Engine {
	e, err := parseEngine(value)
	if err != nil {
		return backend.Engine("mysql")
	}
	return e
}

package cmd

import (
	"context"
	"database/sql"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/backend"
	"github.com/imex/internal/common"
	"github.com/imex/internal/compare"
	"github.com/imex/internal/config"
	"github.com/imex/internal/show"
)

// definitionKinds are the object kinds that get a `compare <kind>` definition
// subcommand. `table` is deliberately absent: it has a typed catalogue
// comparison already (newCompareObjectCmd), which is stronger than a text diff.
// The short/full names are the same registry `show` uses, so `compare vws` and
// `show vws` name the same server object with the same quoting and dialect.
var definitionKinds = func() []show.Kind {
	all := show.Kinds()
	out := make([]show.Kind, 0, len(all))
	for _, k := range all {
		if k.Full == "table" {
			continue
		}
		out = append(out, k)
	}
	return out
}()

// newCompareDefinitionCmd builds one `imex compare <full>` (alias <short>)
// subcommand for a non-table object kind — canonical full name with the CLI
// short name as alias, matching every other compare subcommand. A kind without
// a short name (view) registers no alias.
// The two objects are named with the shared -t/--table and --to-table flags
// (here: object name), on two sides that may be different engines. Each side's
// definition text is read through the same path `show` uses — verbatim from the
// server — then normalised and aligned line by line.
func newCompareDefinitionCmd(kind show.Kind) *cobra.Command {
	cfg := config.NewCompareConfig()
	cmd := &cobra.Command{
		Use:   kind.Full,
		Short: "Compare two " + kind.Full + " definitions (normalised text)",
		Long: `Compare the definitions of two ` + kind.Full + `s and print where they differ.

This is a text-level comparison: there is no typed catalogue structure for a ` + kind.Full + `
the way there is for a table, so each side's definition is read
verbatim, then normalised (line by line: whitespace collapsed, trailing
semicolons dropped, whole-line comments and blank lines removed, all lower-cased)
and aligned by line number. Changes in whitespace, keyword case or a trailing
semicolon are ignored; a different statement body, parameter list or option is
reported as a differing line. String literals are lower-cased too, so a change
only in a literal's capitalisation is not flagged.

Because the comparison is textual, two different engines almost always define
the same object in different grammar and will report DIFFER. It is most
meaningful across two instances of the same engine (for example before and
after a migration); use ` + "`" + `imex show ` + kind.Full + "`" + ` on each side to inspect the exact server text.

The left object is named by -E/-h/-P/-u/-p/-D plus -t/--table (here the object
name); the right by the matching --to-* flags (also IMEX_TO_*, explicit flag >
env > default). Not every engine defines every object kind: an unsupported
kind is refused before dialling, with the same reason ` + "`" + `show ` + kind.Full + "`" + ` gives.

The report goes to stdout, or --output when named. With --show-same the aligned
matching lines are listed too. With --fail-on-diff a normalised difference
exits 3 for CI gating.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runCompareDefinition(cmd, cfg, kind)
		},
	}
	// No alias for a kind without a CLI short name (view); the engine-refusal
	// key stays kind.Short either way.
	if kind.Alias != "" {
		cmd.Aliases = []string{kind.Alias}
	}
	registerCompareFlagsScoped(cmd, cfg, "help for compare "+kind.Full, compareScopeDefinition)
	return cmd
}

func runCompareDefinition(cmd *cobra.Command, cfg *config.CompareConfig, kind show.Kind) error {
	conns, err := openCompareConnections(cmd, cfg, "compare "+kind.Short)
	if err != nil {
		return err
	}
	defer conns.close()

	// Refuse an object kind an engine cannot define. The refusal is the exact
	// one `show` would give, so `compare vws` on Gauss and `show vws` on Gauss
	// say the same thing. This runs on the resolved engines (after IMEX_* has
	// been applied) so an engine supplied only by env is checked too.
	if err := checkShowEngineOptions(conns.leftEngine, kind.Short); err != nil {
		return err
	}
	if err := checkShowEngineOptions(conns.rightEngine, kind.Short); err != nil {
		return err
	}

	queryCtx, cancel := context.WithTimeout(cmd.Context(), cfg.Left.SocketReadTimeout)
	defer cancel()

	leftText, err := readDefinition(queryCtx, conns.leftDB, conns.leftEngine, kind, cfg.Left.Database, cfg.LeftTable)
	if err != nil {
		return errors.Wrap(err, "failed to read left definition")
	}
	rightText, err := readDefinition(queryCtx, conns.rightDB, conns.rightEngine, kind, cfg.Right.Database, cfg.RightTable)
	if err != nil {
		return errors.Wrap(err, "failed to read right definition")
	}

	left := compare.DefinitionText{
		Engine: string(conns.leftEngine), Schema: cfg.Left.Database, Name: cfg.LeftTable,
		Lines: compare.NormaliseDefinitionLines(leftText),
	}
	right := compare.DefinitionText{
		Engine: string(conns.rightEngine), Schema: cfg.Right.Database, Name: cfg.RightTable,
		Lines: compare.NormaliseDefinitionLines(rightText),
	}
	rep := compare.CompareDefinition(kind.Full, left, right)

	common.Logger.Info("compare definition completed",
		"kind", kind.Full, "same", rep.Same, "same-lines", rep.Counts.Same, "diff-lines", rep.Counts.Diff)

	sink := newResultSink(cfg.Output, cfg.NoOverwrite, cmd.OutOrStdout())
	if err := compare.RenderDefinition(sink, rep, cfg.ShowSame); err != nil {
		return errors.Wrap(err, "failed to render report")
	}
	if err := sink.Flush(); err != nil {
		return errors.Wrap(err, "failed to write report")
	}
	if !rep.Same && cfg.FailOnDiff {
		return &common.DifferencesError{Diff: rep.Counts.Diff}
	}
	return nil
}

// readDefinition returns the server's verbatim definition text for one object,
// using show.Run with --sql-dialect auto (the copy-the-server-text path). The
// ShowConfig carries only what show.Run reads: the resolved schema/object and
// the connection's database; no output path is set because the text is captured
// in memory for comparison rather than written to a file.
func readDefinition(ctx context.Context, db *sql.DB, engine backend.Engine, kind show.Kind, defaultSchema, ref string) (string, error) {
	// A schema object is one whole name; every other kind may carry a schema
	// qualifier in -t/--table. Splitting follows show's own rule so quoting and
	// dotted identifiers resolve exactly as they do for `show <kind>`.
	schema, object := defaultSchema, ref
	if !kind.SingleName() {
		s, o := show.SplitName(ref)
		if o != "" {
			schema, object = s, o
		}
		if schema == "" {
			schema = defaultSchema
		}
	}
	sc := &config.ShowConfig{
		Config:     config.Config{Database: defaultSchema},
		Schema:     schema,
		Object:     object,
		SQLDialect: string(config.SQLDialectAuto),
	}
	if kind.Full == "outline" && engine == backend.EngineMySQL {
		version, ok, err := backend.DetectOceanBase(ctx, db)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", common.Usagef("compare outline requires OceanBase with --engine mysql (connected server VERSION()=%q); GaussDB(DWS) uses --engine gauss", version)
		}
		sc.IsOceanBase = true
		sc.OceanBaseMajor = backend.OceanBaseMajor(version)
	}
	var b strings.Builder
	if _, err := show.Run(ctx, db, backend.Must(engine), kind, sc, &b); err != nil {
		return "", err
	}
	return b.String(), nil
}

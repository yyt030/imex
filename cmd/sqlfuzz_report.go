package cmd

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pkg/errors"
	"github.com/spf13/cobra"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/imex/internal/sqlfuzz"
)

// newSqlfuzzReportCmd builds `imex sqlfuzz report` (alias `rpt`): scan a root
// directory whose immediate subdirectories each hold the artifacts of one
// mapper XML (left.jsonl, right.jsonl, perf.csv, cmp.txt, sql/*.sql), and render
// a unified Excel (+ optional Markdown) report. It is a pure file-to-file
// filter: it never connects to a database and never re-runs gen/run. It
// recomputes the comparison from the two run reports using the same core as
// `sqlfuzz compare` (it does not read cmp.txt or perf.csv).
func newSqlfuzzReportCmd() *cobra.Command {
	cfg := config.NewSqlfuzzReportConfig()
	cmd := &cobra.Command{
		Use:     "report",
		Aliases: []string{"rpt"},
		Short:   "Aggregate gen/run/cmp artifacts into a unified Excel report",
		Long: `Scan a directory of per-XML artifacts and render one unified report.

Each immediate subdirectory of --input-dir is treated as one mapper XML case.
It must contain the artifacts produced by the sqlfuzz pipeline:
  left.jsonl / right.jsonl  the two run reports (case counts + latencies)
  sql/*.sql                 the generated shape files (shape count)

cmp.txt and perf.csv are optional leftovers and are NOT read.

The report has three sheets: an overview (one row per XML, plus totals), a
per-statement detail sheet (left/right avg/min/median/max, ratio, same/flag),
and an optional environment-and-method sheet. Excel-style header colouring,
conditional green/red fills, a frozen header and an auto-filter are applied.

The same/diff verdict and all per-statement timings are recomputed from
left.jsonl / right.jsonl using the exact same comparison core as sqlfuzz
compare -- cmp.txt and perf.csv are NOT read, so this command works even if a
separate compare was never run. --latency-ratio mirrors compare's flag and
controls only the "flagged slower" marker (0 = off); --min-abs-ms additionally
requires the right side's absolute average to reach N ms, filtering sub-ms
jitter. The per-statement sheet also classifies each difference by cause
(missing side, one-sided error, row/column count, header, row order, cell value
or digest).

With --fail-on-diff the command writes the report as usual, then exits 3 if any
case contains at least one difference (a CI gate). The exit code aggregates all
cases; without the flag the command always exits 0 regardless of differences.

Scene labels are inferred from the directory name (e.g. "03_if_multi" -> "if
multi") or read from --scene-meta, a JSON object mapping case name to
{"scene": ..., "tags": ...}. Use --env-note and --method-file to annotate the
report. Everything is optional except --input-dir; nothing is written to a
database.

  imex sqlfuzz report --input-dir ./out --output ./report.xlsx \
    --markdown ./report.md --scene-meta ./scenes.json

  imex sqlfuzz report --input-dir ./out --title "My comparison" --env-note "MariaDB vs MySQL"`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSqlfuzzReport(cmd, cfg)
		},
	}
	registerSqlfuzzReportFlags(cmd, cfg)
	return cmd
}

func registerSqlfuzzReportFlags(cmd *cobra.Command, cfg *config.SqlfuzzReportConfig) {
	f := cmd.Flags()
	f.BoolP("help", "?", false, "help for report")
	f.StringVarP(&cfg.InputDir, "input-dir", "i", "", "Root directory with one subdirectory per XML case (required)")
	f.StringVarP(&cfg.Output, "output", "o", "sqlfuzz_report.xlsx", "Write the Excel report to this file")
	f.StringVar(&cfg.Markdown, "markdown", "", "Also write a Markdown summary to this file (default: off)")
	f.StringVar(&cfg.Title, "title", "", "Report title (default: built-in)")
	f.StringVar(&cfg.SceneMeta, "scene-meta", "", "Optional JSON mapping case name to {scene, tags}")
	f.StringVar(&cfg.EnvNote, "env-note", "", "Optional one-line environment note under the title")
	f.StringVar(&cfg.MethodFile, "method-file", "", "Optional file of environment/method rows (TSV: project<TAB>content)")
	f.StringVar(&cfg.JSONDump, "json-dump", "", "Also dump collected data as JSON to this file (default: off)")
	f.Float64Var(&cfg.LatencyRatio, "latency-ratio", 0, "Flag statements where right took >= N times left as a perf note (0 = off)")
	f.Float64Var(&cfg.MinAbsMS, "min-abs-ms", 0, "Also require right avg latency >= N ms to flag slower (0 = off); filters sub-ms jitter")
	f.BoolVar(&cfg.FailOnDiff, "fail-on-diff", false, "Exit 3 when any difference is found (CI gate)")
	f.BoolVar(&cfg.NoOverwrite, "no-overwrite", false, "Refuse to overwrite existing output files")
}

func validateSqlfuzzReportConfig(cfg *config.SqlfuzzReportConfig) error {
	if strings.TrimSpace(cfg.InputDir) == "" {
		return common.Usagef("--input-dir is required")
	}
	if strings.TrimSpace(cfg.Output) == "" && strings.TrimSpace(cfg.Markdown) == "" {
		return common.Usagef("at least one of --output or --markdown is required")
	}
	if strings.TrimSpace(cfg.Output) != "" && !strings.EqualFold(filepath.Ext(cfg.Output), ".xlsx") {
		return common.Usagef("--output must end in .xlsx")
	}
	if cfg.LatencyRatio < 0 {
		return common.Usagef("--latency-ratio must be >= 0")
	}
	if cfg.MinAbsMS < 0 {
		return common.Usagef("--min-abs-ms must be >= 0")
	}
	// The three output files are written in sequence (xlsx, then Markdown, then
	// JSON dump). If two name the same file, the later writer silently clobbers
	// the earlier one — e.g. --markdown pointing at --output turns the Excel
	// workbook into a text file. Reject any pair that resolves to the same path.
	for _, pair := range [][2]struct{ flag, path string }{
		{{"output", cfg.Output}, {"markdown", cfg.Markdown}},
		{{"output", cfg.Output}, {"json-dump", cfg.JSONDump}},
		{{"markdown", cfg.Markdown}, {"json-dump", cfg.JSONDump}},
	} {
		a, b := strings.TrimSpace(pair[0].path), strings.TrimSpace(pair[1].path)
		if a == "" || b == "" {
			continue
		}
		aa, errA := filepath.Abs(a)
		bb, errB := filepath.Abs(b)
		if errA == nil && errB == nil && filepath.Clean(aa) == filepath.Clean(bb) {
			return common.Usagef("--%s and --%s must name different files", pair[0].flag, pair[1].flag)
		}
	}
	return nil
}

func runSqlfuzzReport(cmd *cobra.Command, cfg *config.SqlfuzzReportConfig) error {
	if err := validateSqlfuzzReportConfig(cfg); err != nil {
		return err
	}
	if cfg.NoOverwrite {
		for _, p := range []string{cfg.Output, cfg.Markdown, cfg.JSONDump} {
			if strings.TrimSpace(p) == "" {
				continue
			}
			if _, err := os.Stat(p); err == nil {
				return common.Usagef("refusing to overwrite existing file %s", p)
			}
		}
	}

	meta, err := sqlfuzz.LoadSceneMeta(cfg.SceneMeta)
	if err != nil {
		return err
	}
	data, err := sqlfuzz.CollectReport(cfg.InputDir, sqlfuzz.CollectReportOptions{
		Title:        cfg.Title,
		SceneMeta:    meta,
		LatencyRatio: cfg.LatencyRatio,
		MinAbsMS:     cfg.MinAbsMS,
	})
	if err != nil {
		return errors.Wrap(err, "failed to collect report data")
	}

	methodLines, err := loadMethodFile(cfg.MethodFile)
	if err != nil {
		return err
	}
	// RenderUnifiedReport skips empty paths, so --output/--markdown are independent.
	if err := sqlfuzz.RenderUnifiedReport(data, sqlfuzz.RenderReportOptions{
		XLSXPath:     cfg.Output,
		MarkdownPath: cfg.Markdown,
		EnvNote:      cfg.EnvNote,
		MethodLines:  methodLines,
	}); err != nil {
		return err
	}
	if strings.TrimSpace(cfg.JSONDump) != "" {
		if err := sqlfuzz.WriteJSONDump(cfg.JSONDump, data); err != nil {
			return errors.Wrap(err, "failed to write JSON dump")
		}
	}

	common.InitLogger("info")
	var totalShapes, totalDiff int
	for _, s := range data.Summary {
		totalShapes += s.Shapes
		totalDiff += s.CmpDiff
	}
	common.Logger.Info("sqlfuzz report completed",
		"cases", len(data.Summary), "shapes", totalShapes, "differences", totalDiff)
	fmt.Fprintf(cmd.OutOrStdout(), "Report written: %d cases, %d shapes, %d differences\n",
		len(data.Summary), totalShapes, totalDiff)

	// CI gate: mirror compare --fail-on-diff. The report was already written
	// successfully; a nonzero exit is a signal about its contents, not a
	// runtime failure, so reuse the same DifferencesError main.go maps to 3.
	return reportExitError(totalDiff, cfg.FailOnDiff)
}

// reportExitError implements the --fail-on-diff gate as a pure function so it
// can be unit-tested without a full report run. It mirrors compare's semantics:
// a differences signal is returned only when the flag is set and at least one
// aligned statement differed across all cases.
func reportExitError(totalDiff int, failOnDiff bool) error {
	if failOnDiff && totalDiff > 0 {
		return &common.DifferencesError{Diff: totalDiff}
	}
	return nil
}

// loadMethodFile reads an optional TSV file of project<TAB>content rows. Lines
// starting with '#' and blank lines are ignored. The first row may be a header
// ("项目\t内容") and is skipped.
func loadMethodFile(path string) ([][2]string, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read method file %s: %w", path, err)
	}
	defer f.Close()
	var out [][2]string
	sc := bufio.NewScanner(f)
	first := true
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("method file %s: line without TAB separator", path)
		}
		if first && strings.TrimSpace(parts[0]) == "项目" {
			first = false
			continue
		}
		first = false
		out = append(out, [2]string{strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])})
	}
	return out, sc.Err()
}

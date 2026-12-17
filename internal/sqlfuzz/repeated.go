package sqlfuzz

import (
	"context"
	"database/sql"
	"time"

	"github.com/imex/internal/common"
)

// RepeatedResult is the outcome of running one SQL against one database with
// warm-up and timed repeats. It carries a single representative result set
// (from the first successful run) plus timing statistics over the repeats.
type RepeatedResult struct {
	Status    string // "ok" or "error"
	ErrorText string
	Columns   []string
	Rows      [][]any
	Stats     ElapsedStats
	Runs      int // number of successful timed runs the stats are based on
}

// RunRepeated executes sqlText against db: warmup untimed runs first (so a cold
// plan or cache does not dominate), then repeat timed runs. Every run fetches
// all rows so the timing reflects real work. The first run's result set is kept
// as the representative outcome. A SQL error is captured, never fatal, so a
// report can record it on one side and compare against the other.
//
// repeat<=0 is treated as 1, warmup<0 as 0.
func RunRepeated(ctx context.Context, db *sql.DB, sqlText string, warmup, repeat int) RepeatedResult {
	if repeat < 1 {
		repeat = 1
	}
	if warmup < 0 {
		warmup = 0
	}
	r := RepeatedResult{Status: "ok"}
	common.LogInteractionSQL(sqlText)

	samples := make([]float64, 0, repeat)
	var captured bool
	for i := 0; i < warmup+repeat; i++ {
		timed := i >= warmup
		start := time.Now()
		cols, rows, err := runOnce(ctx, db, sqlText)
		elapsed := time.Since(start)
		if err != nil {
			r.Status = "error"
			if r.ErrorText == "" {
				r.ErrorText = cleanErr(err)
			}
			continue
		}
		if timed {
			samples = append(samples, float64(elapsed.Microseconds())/1000)
			r.Runs++
		}
		if !captured {
			r.Columns = cols
			r.Rows = rows
			captured = true
		}
	}
	r.Stats = statsFromDurations(samples)
	return r
}

// runOnce performs one query and returns all rows normalised for comparison.
func runOnce(ctx context.Context, db *sql.DB, sqlText string) ([]string, [][]any, error) {
	rows, err := db.QueryContext(ctx, common.TagSQL(sqlText))
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}
	raw := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}
	var out [][]any
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, nil, err
		}
		row := make([]any, len(cols))
		for i, v := range raw {
			row[i] = normalizeCell(v)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return cols, out, nil
}

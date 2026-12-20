package sqlfuzz

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/imex/internal/common"
)

// RepeatedResult is the outcome of running one SQL against one database with
// warm-up and timed repeats. It carries a single representative outcome (from
// the first successful run) plus timing statistics over the repeats. SELECT
// outcomes carry Columns/Rows; DML outcomes carry RowsAffected (nil when the
// statement is not a DML or the driver cannot report a count).
type RepeatedResult struct {
	Status       string // "ok" or "error"
	ErrorText    string
	Kind         StatementKind // select / insert / update / delete
	Columns      []string
	Rows         [][]any
	RowsAffected *int64
	Stats        ElapsedStats
	Runs         int // number of successful timed runs the stats are based on
}

// ClassifySQL reports the statement kind from the leading SQL keyword, ignoring
// leading whitespace, line comments (-- ...) and block comments (/* ... */).
// Optimiser hints (/*+ ... */) are block comments too and are skipped the same
// way. WITH is treated as SELECT (read-only); INSERT/UPDATE/DELETE are writes.
// Anything unrecognised falls back to SELECT, the read-only path, which is the
// safe default (QueryContext on a non-row statement errors and is recorded,
// never writes).
func ClassifySQL(sqlText string) StatementKind {
	s := strings.TrimSpace(sqlText)
	for {
		switch {
		case strings.HasPrefix(s, "--"):
			if i := strings.IndexByte(s, '\n'); i >= 0 {
				s = strings.TrimSpace(s[i+1:])
				continue
			}
			return StmtSelect
		case strings.HasPrefix(s, "/*"):
			if i := strings.Index(s, "*/"); i >= 0 {
				s = strings.TrimSpace(s[i+2:])
				continue
			}
			return StmtSelect
		}
		break
	}
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return StmtSelect
	}
	switch StatementKind(strings.ToLower(fields[0])) {
	case StmtInsert:
		return StmtInsert
	case StmtUpdate:
		return StmtUpdate
	case StmtDelete:
		return StmtDelete
	default:
		return StmtSelect
	}
}

// effectiveRuns resolves the warmup/repeat schedule for a statement. In the
// default rollback mode every statement keeps the requested schedule. In commit
// mode a DML mutates the data, so repeating it would change the affected-row
// count and break comparability: it runs exactly once (warmup=0, repeat=1).
// SELECT is read-only and keeps the schedule in both modes.
func effectiveRuns(kind StatementKind, warmup, repeat int, commit bool) (int, int) {
	if commit && kind.IsDML() {
		return 0, 1
	}
	return warmup, repeat
}

// RunRepeated executes sqlText against db: warmup untimed runs first (so a cold
// plan or cache does not dominate), then repeat timed runs. Every run fetches
// all rows (SELECT) or drives the write (DML) so timing reflects real work. The
// first run's outcome is kept as the representative result. A SQL error is
// captured, never fatal, so a report can record it on one side and compare
// against the other.
//
// By default (commit=false) DML statements run inside a transaction that is
// ALWAYS rolled back, so each repeat sees the same starting data (stable
// affected-row counts) and neither database is mutated. With commit=true the
// DML transaction is committed instead; because a commit mutates the data and
// makes affected-row counts non-idempotent, DML then runs exactly once and
// warmup/repeat are ignored for it. SELECT is read-only and keeps the schedule
// in both modes. repeat<1 is treated as 1, warmup<0 as 0.
func RunRepeated(ctx context.Context, db *sql.DB, sqlText string, warmup, repeat int, commit bool) RepeatedResult {
	if repeat < 1 {
		repeat = 1
	}
	if warmup < 0 {
		warmup = 0
	}
	kind := ClassifySQL(sqlText)
	warmup, repeat = effectiveRuns(kind, warmup, repeat, commit)
	r := RepeatedResult{Status: "ok", Kind: kind}
	common.LogInteractionSQL(sqlText)

	samples := make([]float64, 0, repeat)
	var captured bool
	for i := 0; i < warmup+repeat; i++ {
		timed := i >= warmup
		start := time.Now()
		out, err := runOnce(ctx, db, sqlText, kind, commit)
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
			r.Columns = out.Columns
			r.Rows = out.Rows
			r.RowsAffected = out.RowsAffected
			captured = true
		}
	}
	r.Stats = statsFromDurations(samples)
	return r
}

// runOutcome is one execution's representative data for comparison.
type runOutcome struct {
	Columns      []string
	Rows         [][]any
	RowsAffected *int64
}

// runOnce performs one execution. SELECT uses QueryContext and returns all rows
// normalised for comparison. DML uses a dedicated transaction with ExecContext
// and a deferred Rollback: the affected-row count is captured, and the
// transaction is either rolled back (default) or committed (commit=true).
func runOnce(ctx context.Context, db *sql.DB, sqlText string, kind StatementKind, commit bool) (runOutcome, error) {
	if kind.IsDML() {
		return runOnceDML(ctx, db, sqlText, commit)
	}
	cols, rows, err := runOnceQuery(ctx, db, sqlText)
	if err != nil {
		return runOutcome{}, err
	}
	return runOutcome{Columns: cols, Rows: rows}, nil
}

// runOnceQuery performs one query and returns all rows normalised for comparison.
func runOnceQuery(ctx context.Context, db *sql.DB, sqlText string) ([]string, [][]any, error) {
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

// runOnceDML drives one write statement inside a transaction. The affected-row
// count is read before commit/rollback so the caller can compare it across the
// two databases. By default the transaction is rolled back so nothing is
// persisted and repeating the statement is safe and idempotent. With commit=true
// the transaction is committed instead, persisting the write. The deferred
// Rollback is kept on both paths: after a successful Commit it is a harmless
// ErrTxDone, on any error path it still releases the transaction.
func runOnceDML(ctx context.Context, db *sql.DB, sqlText string, commit bool) (runOutcome, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return runOutcome{}, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx, common.TagSQL(sqlText))
	if err != nil {
		return runOutcome{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return runOutcome{}, err
	}
	if commit {
		if err := tx.Commit(); err != nil {
			return runOutcome{}, err
		}
	}
	return runOutcome{RowsAffected: &n}, nil
}

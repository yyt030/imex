package sqlfuzz

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/imex/internal/common"
)

// RunSQL executes one SQL on a database, returning all rows as text-normalised
// cells plus the wall-clock duration. It never fails the whole run on a SQL
// error: the error is captured in Result so both sides can be compared (an
// error on one side and success on the other is itself a finding).
func RunSQL(ctx context.Context, db *sql.DB, sqlText string) Result {
	r := Result{SQL: sqlText}
	common.LogInteractionSQL(sqlText)
	start := time.Now()
	rows, err := db.QueryContext(ctx, common.TagSQL(sqlText))
	r.Elapsed = time.Since(start)
	if err != nil {
		r.Err = err
		r.ErrText = cleanErr(err)
		return r
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		r.Err = err
		r.ErrText = cleanErr(err)
		return r
	}
	r.Columns = cols
	raw := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			r.Err = err
			r.ErrText = cleanErr(err)
			return r
		}
		row := make([]any, len(cols))
		for i, v := range raw {
			row[i] = normalizeCell(v)
		}
		r.Rows = append(r.Rows, row)
	}
	if err := rows.Err(); err != nil {
		r.Err = err
		r.ErrText = cleanErr(err)
	}
	return r
}

// CompareOrdered compares two results row by row, in order. This is stricter
// than compare --data's order-independent digest: it also flags row order and
// column-name differences, which is what "逐行有序比对" asks for. Null is kept
// distinct from any string, and numeric/temporal spellings are normalised so
// equivalent values across engines do not create false diffs.
func CompareOrdered(left, right Result) (same bool, diff *RowDiff) {
	// An error is identified by a non-empty ErrText (RunSQL always fills it
	// when Err is set, and tests can set the text alone). Both sides errored
	// with the same text: equal. Differing error status: a real finding.
	if left.ErrText != "" || right.ErrText != "" {
		same = (left.ErrText == right.ErrText)
		if !same {
			diff = &RowDiff{Left: "ERROR: " + left.ErrText, Right: "ERROR: " + right.ErrText}
		}
		return same, diff
	}
	if len(left.Columns) != len(right.Columns) {
		diff = &RowDiff{Left: fmt.Sprintf("%d columns", len(left.Columns)), Right: fmt.Sprintf("%d columns", len(right.Columns))}
		return false, diff
	}
	for i := range left.Columns {
		if !strings.EqualFold(left.Columns[i], right.Columns[i]) {
			diff = &RowDiff{Col: i, Column: left.Columns[i], Left: left.Columns[i], Right: right.Columns[i]}
			return false, diff
		}
	}
	if len(left.Rows) != len(right.Rows) {
		diff = &RowDiff{Left: fmt.Sprintf("%d rows", len(left.Rows)), Right: fmt.Sprintf("%d rows", len(right.Rows))}
		return false, diff
	}
	for ri := range left.Rows {
		for ci := range left.Rows[ri] {
			lv := cellString(left.Rows[ri][ci])
			rv := cellString(right.Rows[ri][ci])
			if lv != rv {
				col := ""
				if ci < len(left.Columns) {
					col = left.Columns[ci]
				}
				return false, &RowDiff{Row: ri + 1, Col: ci + 1, Column: col, Left: lv, Right: rv}
			}
		}
	}
	return true, nil
}

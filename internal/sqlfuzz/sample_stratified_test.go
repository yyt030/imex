package sqlfuzz

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"
)

type sampleQueryCall struct {
	query string
	args  []any
}

type fakeSampleQuerier struct {
	calls   []sampleQueryCall
	respond func(sampleQueryCall) (sampleRows, error)
}

func (q *fakeSampleQuerier) QueryContext(_ context.Context, query string, args ...any) (sampleRows, error) {
	call := sampleQueryCall{query: query, args: append([]any(nil), args...)}
	q.calls = append(q.calls, call)
	return q.respond(call)
}

type fakeSampleRows struct {
	cols []string
	rows [][]any
	pos  int
}

func newFakeSampleRows(cols []string, rows ...[]any) *fakeSampleRows {
	return &fakeSampleRows{cols: cols, rows: rows, pos: -1}
}

func (r *fakeSampleRows) Columns() ([]string, error) { return append([]string(nil), r.cols...), nil }
func (r *fakeSampleRows) ColumnTypes() ([]*sql.ColumnType, error) {
	return nil, nil
}
func (r *fakeSampleRows) Next() bool {
	r.pos++
	return r.pos < len(r.rows)
}
func (r *fakeSampleRows) Scan(dest ...any) error {
	if r.pos < 0 || r.pos >= len(r.rows) {
		return fmt.Errorf("scan outside result set")
	}
	row := r.rows[r.pos]
	if len(dest) != len(row) {
		return fmt.Errorf("scan got %d destinations for %d columns", len(dest), len(row))
	}
	for i, d := range dest {
		p, ok := d.(*any)
		if !ok {
			return fmt.Errorf("destination %d has type %T, want *any", i, d)
		}
		*p = row[i]
	}
	return nil
}
func (r *fakeSampleRows) Err() error   { return nil }
func (r *fakeSampleRows) Close() error { return nil }

func TestSampleWithOptionsStratified(t *testing.T) {
	fullCols := []string{"account_id", "amount", "note"}
	q := &fakeSampleQuerier{}
	q.respond = func(call sampleQueryCall) (sampleRows, error) {
		switch {
		case call.query == "SELECT * FROM `orders` LIMIT 1":
			return newFakeSampleRows(fullCols), nil
		case strings.Contains(call.query, "SELECT DISTINCT `account_id`") &&
			strings.Contains(call.query, "LIMIT 8"):
			return newFakeSampleRows([]string{"account_id"},
				[]any{"BIG"}, []any{"SMALL"}), nil
		case strings.Contains(call.query, "WHERE `account_id` = ?") && len(call.args) == 1 && call.args[0] == "BIG":
			return newFakeSampleRows(fullCols,
				[]any{"BIG", 100, "a"}, []any{"BIG", 200, "b"}), nil
		case strings.Contains(call.query, "WHERE `account_id` = ?") && len(call.args) == 1 && call.args[0] == "SMALL":
			return newFakeSampleRows(fullCols,
				[]any{"SMALL", 5, "c"}), nil
		default:
			return nil, fmt.Errorf("unexpected query %q args=%v", call.query, call.args)
		}
	}

	got, err := sampleWithQuerier(context.Background(), q, "mysql", SampleOptions{
		Tables:         []string{"orders"},
		Rows:           2,
		StratifyBy:     []string{"account_id"},
		StratifyGroups: 8,
	})
	if err != nil {
		t.Fatalf("sampleWithQuerier: %v", err)
	}
	if len(q.calls) != 4 {
		t.Fatalf("want 4 queries (meta + groups + 2 strata), got %d: %+v", len(q.calls), q.calls)
	}
	if !equalStrings(got.ColumnNames, fullCols) {
		t.Errorf("ColumnNames = %v, want %v", got.ColumnNames, fullCols)
	}
	for col, want := range map[string][]string{
		"account_id": {"BIG", "SMALL"},
		"amount":     {"100", "200", "5"},
		"note":       {"a", "b", "c"},
	} {
		if !equalStrings(got.Columns[col], want) {
			t.Errorf("Columns[%q] = %v, want %v", col, got.Columns[col], want)
		}
	}
}

func TestSampleWithOptionsHeadUnchanged(t *testing.T) {
	q := &fakeSampleQuerier{}
	q.respond = func(call sampleQueryCall) (sampleRows, error) {
		if call.query != "SELECT * FROM `users` LIMIT 50" {
			return nil, fmt.Errorf("unexpected query %q", call.query)
		}
		return newFakeSampleRows([]string{"id", "name"},
			[]any{1, "alice"}, []any{2, "bob"}), nil
	}

	got, err := sampleWithQuerier(context.Background(), q, "mysql", SampleOptions{
		Tables: []string{"users"},
	})
	if err != nil {
		t.Fatalf("sampleWithQuerier: %v", err)
	}
	if len(q.calls) != 1 {
		t.Fatalf("head sampling must issue one query, got %d", len(q.calls))
	}
	if !equalStrings(got.Columns["name"], []string{"alice", "bob"}) {
		t.Errorf("head sampling pools changed: %v", got.Columns["name"])
	}
}

func TestSampleWithOptionsStratifyColumnMissing(t *testing.T) {
	q := &fakeSampleQuerier{}
	q.respond = func(call sampleQueryCall) (sampleRows, error) {
		return newFakeSampleRows([]string{"id"}), nil
	}

	_, err := sampleWithQuerier(context.Background(), q, "mysql", SampleOptions{
		Tables:         []string{"users"},
		StratifyBy:     []string{"account_id"},
		StratifyGroups: 4,
	})
	if err == nil || !strings.Contains(err.Error(), `stratify column "account_id" not found`) {
		t.Fatalf("want missing stratify column error, got %v", err)
	}
}

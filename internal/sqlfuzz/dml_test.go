package sqlfuzz

import (
	"math/rand"
	"testing"
)

// TestClassifySQL verifies the leading-keyword detection used to route DML
// through the rollback transaction and SELECT through the query path.
func TestClassifySQL(t *testing.T) {
	cases := []struct {
		sql  string
		want StatementKind
	}{
		{"SELECT * FROM users", StmtSelect},
		{"  select * from users", StmtSelect},
		{"WITH x AS (SELECT 1) SELECT * FROM x", StmtSelect},
		{"/* hint */ INSERT INTO t VALUES (1)", StmtInsert},
		{"-- lead\nUPDATE t SET a = 1", StmtUpdate},
		{"DELETE FROM t WHERE id = 1", StmtDelete},
		{"/* comment */\n/*+ hint */ insert into t values (1)", StmtInsert},
		{"", StmtSelect},
		{"SHOW TABLES", StmtSelect}, // unknown -> safe read-only path
	}
	for _, c := range cases {
		got := ClassifySQL(c.sql)
		if got != c.want {
			t.Errorf("ClassifySQL(%q) = %s, want %s", c.sql, got, c.want)
		}
	}
}

func i64p(v int64) *int64 { return &v }

// TestEffectiveRunsCommitMode verifies --commit forces DML to a single execution
// while SELECT keeps the warmup/repeat schedule in both modes.
func TestEffectiveRunsCommitMode(t *testing.T) {
	cases := []struct {
		name                string
		kind                StatementKind
		warmup, rep         int
		commit              bool
		wantWarmup, wantRep int
	}{
		{"select rollback keeps schedule", StmtSelect, 2, 5, false, 2, 5},
		{"select commit keeps schedule", StmtSelect, 2, 5, true, 2, 5},
		{"insert rollback keeps schedule", StmtInsert, 2, 5, false, 2, 5},
		{"insert commit runs once", StmtInsert, 2, 5, true, 0, 1},
		{"update commit runs once", StmtUpdate, 1, 3, true, 0, 1},
		{"delete commit runs once", StmtDelete, 1, 3, true, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, r := effectiveRuns(c.kind, c.warmup, c.rep, c.commit)
			if w != c.wantWarmup || r != c.wantRep {
				t.Errorf("effectiveRuns(%s, %d, %d, %v) = (%d, %d), want (%d, %d)",
					c.kind, c.warmup, c.rep, c.commit, w, r, c.wantWarmup, c.wantRep)
			}
		})
	}
}

// TestCompareDMLRowsAffected verifies DML cases are compared by affected-row
// count: equal counts are SAME, different counts are DIFF with the
// rows-affected cause, and a nil-vs-value mismatch is also a diff.
func TestCompareDMLRowsAffected(t *testing.T) {
	mk := func(id string, affected *int64, status string) ReportCase {
		return ReportCase{ID: id, Seq: 1, Kind: StmtUpdate, Status: status, RowsAffected: affected,
			ElapsedMS: ElapsedStats{Avg: 1}}
	}
	cases := []struct {
		name string
		l, r ReportCase
		same bool
		kind DiffKind
	}{
		{"equal", mk("u", i64p(3), "ok"), mk("u", i64p(3), "ok"), true, DiffKindNone},
		{"different", mk("u", i64p(3), "ok"), mk("u", i64p(2), "ok"), false, DiffKindRowsAffected},
		{"nil-vs-value", mk("u", nil, "ok"), mk("u", i64p(0), "ok"), false, DiffKindRowsAffected},
		{"both-nil", mk("u", nil, "ok"), mk("u", nil, "ok"), true, DiffKindNone},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := CompareReportsWithOptions([]ReportCase{c.l}, []ReportCase{c.r}, CompareOptions{})
			if len(res.Entries) != 1 {
				t.Fatalf("entries = %d", len(res.Entries))
			}
			e := res.Entries[0]
			if e.Same != c.same {
				t.Errorf("Same = %v, want %v (diff kind %s)", e.Same, c.same, e.DiffKind)
			}
			if e.DiffKind != c.kind {
				t.Errorf("DiffKind = %s, want %s", e.DiffKind, c.kind)
			}
		})
	}
}

// TestCompareDMLVsSelectStatus verifies a DML/error status mismatch still takes
// the existing status path (affected counts are only compared for two ok DMLs).
func TestCompareDMLStatusWins(t *testing.T) {
	l := ReportCase{ID: "u", Seq: 1, Kind: StmtUpdate, Status: "ok", RowsAffected: i64p(3)}
	r := ReportCase{ID: "u", Seq: 1, Kind: StmtUpdate, Status: "error", Error: "boom"}
	res := CompareReportsWithOptions([]ReportCase{l}, []ReportCase{r}, CompareOptions{})
	if res.Entries[0].Same {
		t.Errorf("expected DIFF for status mismatch")
	}
	if res.Entries[0].DiffKind != DiffKindOneSidedErr {
		t.Errorf("DiffKind = %s, want one-sided-error", res.Entries[0].DiffKind)
	}
}

// TestGenerateDMLFiles verifies all DML kinds generate executable SQL via the
// file-producing engine, with one manifest entry per statement.
func TestGenerateDMLFiles(t *testing.T) {
	m, err := ParseMapper([]byte(dmlMapper))
	if err != nil {
		t.Fatalf("ParseMapper: %v", err)
	}
	dir := t.TempDir()
	rng := rand.New(rand.NewSource(7))
	entries, err := GenerateFilesWithMode(dir, rng, nil, m.Statements, GenModeRandom, 1, false, 0)
	if err != nil {
		t.Fatalf("GenerateFilesWithMode: %v", err)
	}
	if len(entries) != 4 {
		t.Fatalf("entries = %d, want 4", len(entries))
	}
	g := NewGenerator(rand.New(rand.NewSource(7)), nil)
	wantKind := map[string]StatementKind{
		"addUser": StmtInsert, "renameUser": StmtUpdate, "delUser": StmtDelete, "getUsers": StmtSelect,
	}
	for _, st := range m.Statements {
		sql, err := g.Generate(st)
		if err != nil {
			t.Fatalf("Generate(%s): %v", st.ID, err)
		}
		if got := ClassifySQL(sql); got != wantKind[st.ID] {
			t.Errorf("generated %s classified as %s, want %s (sql=%s)", st.ID, got, wantKind[st.ID], sql)
		}
	}
}

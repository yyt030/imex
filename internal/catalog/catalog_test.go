package catalog

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func obj(kind, schema, name, def string, attrs map[string]string) Object {
	return Object{Kind: kind, Schema: schema, Name: name, Definition: def, DefSHA256: DefHash(def), Attrs: attrs}
}

func TestSnapshotWriteReadRoundTrip(t *testing.T) {
	snap := &Snapshot{
		Meta: Meta{Engine: "mysql", Schema: "db", Kinds: []string{"tables", "views"}},
		Objects: []Object{
			obj("table", "db", "z", "CREATE TABLE z (a INT);\n", map[string]string{"engine": "InnoDB"}),
			obj("view", "db", "a", "CREATE VIEW a AS SELECT 1;\n", nil),
		},
	}
	path := filepath.Join(t.TempDir(), "snap.jsonl")
	if err := Write(path, snap); err != nil {
		t.Fatal(err)
	}
	got, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Meta.Engine != "mysql" || got.Meta.Schema != "db" {
		t.Errorf("meta mismatch: %+v", got.Meta)
	}
	if len(got.Objects) != 2 {
		t.Fatalf("objects = %d, want 2", len(got.Objects))
	}
	// Sorted by key: table < view (kind string), so first object is the table.
	if got.Objects[0].Name != "z" || got.Objects[1].Name != "a" {
		t.Errorf("sort order wrong: %s, %s", got.Objects[0].Name, got.Objects[1].Name)
	}
	if got.Objects[0].DefSHA256 != DefHash(snap.Objects[0].Definition) {
		t.Errorf("hash not persisted")
	}
}

func TestSnapshotByteIdenticalForSameInput(t *testing.T) {
	snap := &Snapshot{Meta: Meta{Engine: "mysql"}, Objects: []Object{
		obj("table", "db", "b", "CREATE TABLE b (x INT);\n", map[string]string{"a": "1", "b": "2"}),
		obj("table", "db", "a", "CREATE TABLE a (y INT);\n", nil),
	}}
	d := t.TempDir()
	p1, p2 := filepath.Join(d, "1.jsonl"), filepath.Join(d, "2.jsonl")
	if err := Write(p1, snap); err != nil {
		t.Fatal(err)
	}
	// Reverse input order; Write must sort, so bytes stay identical.
	snap2 := &Snapshot{Meta: Meta{Engine: "mysql"}, Objects: []Object{snap.Objects[1], snap.Objects[0]}}
	if err := Write(p2, snap2); err != nil {
		t.Fatal(err)
	}
	b1, _ := os.ReadFile(p1)
	b2, _ := os.ReadFile(p2)
	if !bytes.Equal(b1, b2) {
		t.Errorf("snapshots not byte-identical:\n%s\n---\n%s", b1, b2)
	}
}
func TestCompareSnapshotsClassifiesAllChanges(t *testing.T) {
	left := &Snapshot{Meta: Meta{Source: "before"}, Objects: []Object{
		obj("table", "db", "same", "CREATE TABLE same (a INT);\n", map[string]string{"engine": "InnoDB"}),
		obj("table", "db", "gone", "CREATE TABLE gone (a INT);\n", nil),
		obj("view", "db", "drift", "CREATE VIEW drift AS SELECT 1;\n", nil),
		obj("table", "db", "attr", "CREATE TABLE attr (a INT);\n", map[string]string{"collation": "utf8mb4_general_ci"}),
		obj("table", "db", "volatile", "CREATE TABLE volatile (a INT);\n", map[string]string{"rows": "10"}),
	}}
	right := &Snapshot{Meta: Meta{Source: "after"}, Objects: []Object{
		obj("table", "db", "same", "CREATE TABLE SAME (a INT);\n", map[string]string{"engine": "InnoDB"}), // case only → still same
		obj("table", "db", "new", "CREATE TABLE new (a INT);\n", nil),
		obj("view", "db", "drift", "CREATE VIEW drift AS SELECT 2;\n", nil), // body changed
		obj("table", "db", "attr", "CREATE TABLE attr (a INT);\n", map[string]string{"collation": "utf8mb4_0900_ai_ci"}),
		obj("table", "db", "volatile", "CREATE TABLE volatile (a INT);\n", map[string]string{"rows": "9999"}), // ignored
	}}

	rep := CompareSnapshots(left, right)
	if rep.Same {
		t.Fatal("expected differences")
	}
	if rep.Counts.Added != 1 || rep.Counts.Removed != 1 || rep.Counts.DefChanged != 1 || rep.Counts.AttrsChanged != 1 {
		t.Errorf("counts = %+v", rep.Counts)
	}
	if rep.Counts.Same != 2 { // "same" and "volatile"
		t.Errorf("same = %d, want 2", rep.Counts.Same)
	}
	if rep.Counts.Diff != 4 {
		t.Errorf("diff = %d, want 4", rep.Counts.Diff)
	}
	// Find the attr change and assert the exact diff.
	for _, c := range rep.Changes {
		if c.Name == "attr" {
			if c.Change != ChangeAttrsChanged || len(c.AttrDiffs) != 1 || c.AttrDiffs[0].Key != "collation" {
				t.Errorf("attr change wrong: %+v", c)
			}
		}
		if c.Name == "drift" && c.Change != ChangeDefChanged {
			t.Errorf("drift change = %s, want def-changed", c.Change)
		}
	}
}

func TestCompareSnapshotsIdentical(t *testing.T) {
	objects := []Object{obj("table", "db", "a", "CREATE TABLE a (x INT);\n", map[string]string{"engine": "InnoDB"})}
	rep := CompareSnapshots(&Snapshot{Objects: objects}, &Snapshot{Objects: objects})
	if !rep.Same || rep.Counts.Diff != 0 {
		t.Errorf("expected identical, got %+v", rep.Counts)
	}
}

func TestRenderContainsClassification(t *testing.T) {
	left := &Snapshot{Objects: []Object{obj("table", "db", "gone", "CREATE TABLE gone (a INT);\n", nil)}}
	right := &Snapshot{Objects: []Object{obj("table", "db", "new", "CREATE TABLE new (a INT);\n", nil)}}
	rep := CompareSnapshots(left, right)
	var b bytes.Buffer
	if err := Render(&b, rep, false); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{"[ADDED]", "[REMOVED]", "new", "gone", "Catalogs differ"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
}

func TestMetaMissingObjectLines(t *testing.T) {
	// A hand-written snapshot with only object lines is still readable.
	path := filepath.Join(t.TempDir(), "min.jsonl")
	line := `{"type":"object","object":{"kind":"table","name":"t","definition":"CREATE TABLE t (a INT);\n"}}`
	if err := os.WriteFile(path, []byte(line+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	snap, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Objects) != 1 || snap.Objects[0].Name != "t" {
		t.Errorf("minimal snapshot misread: %+v", snap.Objects)
	}
}

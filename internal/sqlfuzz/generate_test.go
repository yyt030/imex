package sqlfuzz

import (
	"math/rand"
	"strings"
	"testing"
)

func testSampler() *Sampler {
	return &Sampler{
		Columns: map[string][]string{
			"id":   {"1", "2", "3"},
			"name": {"alice", "bob"},
			"age":  {"18", "25", "40"},
		},
		ColumnNames: []string{"id", "name", "age"},
		TypeFamily: map[string]string{
			"id": "integer", "name": "string", "age": "integer",
		},
	}
}

func TestGenerateProducesValidSelect(t *testing.T) {
	m, err := ParseMapper([]byte(sampleMapper))
	if err != nil {
		t.Fatal(err)
	}
	st := m.Selects[0]
	gen := NewGenerator(rand.New(rand.NewSource(42)), testSampler())
	for i := 0; i < 30; i++ {
		sql, err := gen.Generate(st)
		if err != nil {
			t.Fatalf("generate %d: %v", i, err)
		}
		if !strings.Contains(strings.ToUpper(sql), "SELECT") {
			t.Fatalf("generated SQL is not a SELECT: %q", sql)
		}
		if !strings.Contains(sql, "FROM users") {
			t.Fatalf("missing FROM users: %q", sql)
		}
		// Placeholders must all have been replaced with concrete values.
		if strings.Contains(sql, "#{") || strings.Contains(sql, "${") {
			t.Fatalf("unresolved placeholder in: %q", sql)
		}
		// The <include> fragment must have expanded.
		if !strings.Contains(sql, "id, name, age") {
			t.Fatalf("include not expanded in: %q", sql)
		}
		// Trimming must not leave a dangling "WHERE AND".
		upper := strings.ToUpper(sql)
		if strings.Contains(upper, "WHERE AND") || strings.Contains(upper, "WHERE\nAND") {
			t.Fatalf("bad WHERE trimming: %q", sql)
		}
	}
}

func TestGenerateDeterministicWithSeed(t *testing.T) {
	m, _ := ParseMapper([]byte(sampleMapper))
	genA := NewGenerator(rand.New(rand.NewSource(7)), testSampler())
	genB := NewGenerator(rand.New(rand.NewSource(7)), testSampler())
	for i := 0; i < 10; i++ {
		a, _ := genA.Generate(m.Selects[0])
		b, _ := genB.Generate(m.Selects[0])
		if a != b {
			t.Fatalf("seed not deterministic at %d:\nA=%q\nB=%q", i, a, b)
		}
	}
}

func TestGenerateForeachDistinctItems(t *testing.T) {
	m, _ := ParseMapper([]byte(sampleMapper))
	st := m.Selects[1] // SELECT * FROM users WHERE id IN <foreach>#{id}</foreach>
	gen := NewGenerator(rand.New(rand.NewSource(3)), testSampler())
	sql, err := gen.Generate(st)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sql, "IN") || !strings.Contains(strings.ToUpper(sql), "SELECT") {
		t.Fatalf("foreach SQL malformed: %q", sql)
	}
	// The foreach emits at least one parenthesised value.
	if !strings.Contains(sql, "(") || !strings.Contains(sql, ")") {
		t.Fatalf("foreach open/close missing: %q", sql)
	}
}

func TestGenerateSubstitutionIsColumnName(t *testing.T) {
	sampler := testSampler()
	gen := NewGenerator(rand.New(rand.NewSource(11)), sampler)
	// A raw ${...} must resolve to a real column name, not a random literal.
	got := gen.substitutionValue("orderBy")
	if got != "id" && got != "name" && got != "age" && got != "ASC" && got != "DESC" {
		t.Fatalf("substitution = %q, not a safe candidate", got)
	}
}

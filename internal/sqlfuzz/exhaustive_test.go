package sqlfuzz

import (
	"math/rand"
	"strings"
	"testing"
)

// mapper with a dynamic <include refid="${...}"> for the rejection test.
const dynamicRefidMapper = `<?xml version="1.0" encoding="UTF-8"?>
<mapper namespace="x">
  <sql id="a">SELECT 1</sql>
  <select id="s">SELECT * FROM t <include refid="${frag}"/></select>
</mapper>`

// mapper with <foreach> whose body contains an <if>: the nested if must bound
// to the node once (not multiply per iteration), so decisions stay stable.
const foreachNestedIfMapper = `<?xml version="1.0" encoding="UTF-8"?>
<mapper namespace="x">
  <select id="s">SELECT * FROM t WHERE id IN
    <foreach collection="ids" item="id" open="(" close=")" separator=",">
      <if test="id != null">#{id}</if>
    </foreach>
  </select>
</mapper>`

func TestExhaustivePlanCounts(t *testing.T) {
	m, err := ParseMapper([]byte(sampleMapper))
	if err != nil {
		t.Fatal(err)
	}
	// selectUsers: 2 <if> + 1 <choose>(2 branches) = 2*2*2 = 8.
	// ${orderBy} carries "by" -> column semantics, not a direction decision.
	p0, err := buildExhaustivePlan(m.Selects[0], 5)
	if err != nil {
		t.Fatal(err)
	}
	if p0.total != 8 {
		t.Fatalf("selectUsers plan total = %d, want 8", p0.total)
	}
	if len(p0.points) != 3 {
		t.Fatalf("selectUsers decision points = %d, want 3", len(p0.points))
	}
	// selectById: 1 <foreach> with foreachItems=5 -> 5.
	p1, err := buildExhaustivePlan(m.Selects[1], 5)
	if err != nil {
		t.Fatal(err)
	}
	if p1.total != 5 {
		t.Fatalf("selectById plan total = %d, want 5", p1.total)
	}
}

func TestExhaustiveDecisionsAreUnique(t *testing.T) {
	m, _ := ParseMapper([]byte(sampleMapper))
	plan, _ := buildExhaustivePlan(m.Selects[0], 5)
	seen := map[string]bool{}
	for i := int64(0); i < plan.total; i++ {
		combo := plan.combinationAt(i)
		// Serialize the assignment deterministically for uniqueness check.
		var key strings.Builder
		for _, p := range plan.points {
			key.WriteString(string(rune('0' + combo[p.node])))
		}
		if seen[key.String()] {
			t.Fatalf("duplicate decision assignment at i=%d: %s", i, key.String())
		}
		seen[key.String()] = true
	}
	if len(seen) != 8 {
		t.Fatalf("unique assignments = %d, want 8", len(seen))
	}
}

func TestExhaustiveGenerateCoversBothIfBranches(t *testing.T) {
	m, _ := ParseMapper([]byte(sampleMapper))
	st := m.Selects[0]
	gen := NewGenerator(rand.New(rand.NewSource(1)), testSampler())
	plan, _ := buildExhaustivePlan(st, 5)
	var withName, withoutName, orderByAge, orderById int
	for i := int64(0); i < plan.total; i++ {
		gen.SetExhaustive(plan.combinationAt(i))
		sql, err := gen.Generate(st)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(sql, "name =") {
			withName++
		} else {
			withoutName++
		}
		if strings.Contains(strings.ToUpper(sql), "ORDER BY AGE") {
			orderByAge++
		} else if strings.Contains(strings.ToUpper(sql), "ORDER BY ID") {
			orderById++
		}
	}
	if withName == 0 || withoutName == 0 {
		t.Fatalf("if branch not fully covered: withName=%d withoutName=%d", withName, withoutName)
	}
	if orderByAge == 0 || orderById == 0 {
		t.Fatalf("choose branch not fully covered: age=%d id=%d", orderByAge, orderById)
	}
}

func TestExhaustiveDeterministicWithSeed(t *testing.T) {
	m, _ := ParseMapper([]byte(sampleMapper))
	st := m.Selects[0]
	plan, _ := buildExhaustivePlan(st, 5)
	run := func(seed int64) []string {
		gen := NewGenerator(rand.New(rand.NewSource(seed)), testSampler())
		var out []string
		for i := int64(0); i < plan.total; i++ {
			gen.SetExhaustive(plan.combinationAt(i))
			sql, _ := gen.Generate(st)
			out = append(out, sql)
		}
		return out
	}
	a := run(777)
	b := run(777)
	if len(a) != len(b) {
		t.Fatal("length mismatch")
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("not deterministic at %d:\nA=%q\nB=%q", i, a[i], b[i])
		}
	}
}

func TestExhaustiveRejectsDynamicRefid(t *testing.T) {
	m, err := ParseMapper([]byte(dynamicRefidMapper))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := buildExhaustivePlan(m.Selects[0], 5); err == nil {
		t.Fatal("expected error for dynamic <include refid>, got nil")
	} else if !strings.Contains(err.Error(), "exhaustive mode does not support") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExhaustiveForeachNestedIfBoundOnce(t *testing.T) {
	m, err := ParseMapper([]byte(foreachNestedIfMapper))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := buildExhaustivePlan(m.Selects[0], 5)
	if err != nil {
		t.Fatal(err)
	}
	// 1 <foreach> (5) x 1 nested <if> (2) = 10 combinations.
	if plan.total != 10 {
		t.Fatalf("nested-if plan total = %d, want 10", plan.total)
	}
	gen := NewGenerator(rand.New(rand.NewSource(9)), testSampler())
	for i := int64(0); i < plan.total; i++ {
		gen.SetExhaustive(plan.combinationAt(i))
		sql, err := gen.Generate(m.Selects[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(strings.ToUpper(sql), "SELECT") {
			t.Fatalf("bad SQL: %q", sql)
		}
	}
}

func TestParseGenMode(t *testing.T) {
	for _, s := range []string{"random", "exhaustive", " random "} {
		if _, err := ParseGenMode(s); err != nil {
			t.Errorf("ParseGenMode(%q) unexpected error: %v", s, err)
		}
	}
	if _, err := ParseGenMode("bogus"); err == nil {
		t.Error("ParseGenMode(bogus) should fail")
	}
}

func TestGenerateFilesWithModeMaxShapesGuard(t *testing.T) {
	m, _ := ParseMapper([]byte(sampleMapper))
	rng := rand.New(rand.NewSource(1))
	dir := t.TempDir()
	// selectUsers needs 8 combos; cap at 4 must fail.
	_, err := GenerateFilesWithMode(dir, rng, testSampler(), m.Selects[:1], GenModeExhaustive, 10, false, 4)
	if err == nil {
		t.Fatal("expected --max-shapes guard to fail")
	}
	if !strings.Contains(err.Error(), "exceed --max-shapes") {
		t.Fatalf("unexpected error: %v", err)
	}
	// Cap 0 disables the guard: should succeed and emit 8 files.
	entries, err := GenerateFilesWithMode(t.TempDir(), rand.New(rand.NewSource(1)), testSampler(), m.Selects[:1], GenModeExhaustive, 10, false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 8 {
		t.Fatalf("entries = %d, want 8", len(entries))
	}
}

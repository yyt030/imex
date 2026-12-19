package sqlfuzz

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
)

// GenMode selects how `sqlfuzz generate` explores a mapper's dynamic shapes.
type GenMode string

const (
	// GenModeRandom draws IterationsPerID shapes per statement from the seeded
	// RNG (the historical behaviour). Dynamic <include refid> is allowed.
	GenModeRandom GenMode = "random"
	// GenModeExhaustive enumerates every branch combination of the dynamic
	// tags. Dynamic <include refid> is rejected. Combination count is capped.
	GenModeExhaustive GenMode = "exhaustive"
)

// ParseGenMode validates a --gen-mode value.
func ParseGenMode(s string) (GenMode, error) {
	switch GenMode(strings.TrimSpace(s)) {
	case GenModeRandom:
		return GenModeRandom, nil
	case GenModeExhaustive:
		return GenModeExhaustive, nil
	default:
		return "", fmt.Errorf("unknown gen-mode %q (want random or exhaustive)", s)
	}
}

// GenerateFiles expands each selected statement IterationsPerID times with the
// seeded RNG and writes one <id>.<seq>.sql file per shape. It returns the
// manifest entries (with SHA-256 of the SQL text) so the caller persists them.
// It is the random-mode entry point and keeps the original signature.
//
// When dedup is true, shapes whose SQL text repeats within one id are dropped,
// keeping first-seen order and renumbering the surviving files consecutively.
// A fixed seed makes the whole directory byte-for-byte reproducible.
func GenerateFiles(dir string, rng *rand.Rand, sampler *Sampler, stmts []*Statement, iterationsPerID int, dedup bool) ([]ManifestEntry, error) {
	return GenerateFilesWithMode(dir, rng, sampler, stmts, GenModeRandom, iterationsPerID, dedup, 0)
}

// GenerateFilesWithMode is the shared generation engine. In random mode it
// emits IterationsPerID RNG-driven shapes per statement; in exhaustive mode it
// enumerates every branch combination, bounded by maxShapes (>0 required).
// Both modes share the same file naming, dedup and manifest semantics.
func GenerateFilesWithMode(dir string, rng *rand.Rand, sampler *Sampler, stmts []*Statement, mode GenMode, iterationsPerID int, dedup bool, maxShapes int) ([]ManifestEntry, error) {
	if iterationsPerID < 1 {
		iterationsPerID = 1
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create output dir %s: %w", dir, err)
	}
	gen := NewGenerator(rng, sampler)
	var entries []ManifestEntry
	for _, st := range stmts {
		id := safeID(st.ID)
		seen := map[string]bool{}
		seq := 0

		// Build the ordered list of decision assignments for this statement.
		var assignments []map[*Node]int
		if mode == GenModeExhaustive {
			plan, err := buildExhaustivePlan(st, gen.foreachItems)
			if err != nil {
				return nil, fmt.Errorf("exhaustive plan %s: %w", st.ID, err)
			}
			if maxShapes > 0 && plan.total > int64(maxShapes) {
				return nil, fmt.Errorf("exhaustive plan %s: %d combinations exceed --max-shapes %d; narrow with --select-id or raise the limit", st.ID, plan.total, maxShapes)
			}
			assignments = make([]map[*Node]int, 0, plan.total)
			for i := int64(0); i < plan.total; i++ {
				assignments = append(assignments, plan.combinationAt(i))
			}
		} else {
			// Random mode: IterationsPerID nil assignments mean "use RNG".
			assignments = make([]map[*Node]int, iterationsPerID)
		}

		for idx, assignment := range assignments {
			if assignment != nil {
				gen.SetExhaustive(assignment)
			} else {
				gen.SetRandom()
			}
			sql, err := gen.Generate(st)
			if err != nil {
				return nil, fmt.Errorf("generate %s #%d: %w", st.ID, idx+1, err)
			}
			if dedup {
				if seen[sql] {
					continue
				}
				seen[sql] = true
			}
			seq++
			name := fmt.Sprintf("%s.%s.sql", id, seqName(seq))
			path := filepath.Join(dir, name)
			// One SQL per file, trailing newline for a clean text stream.
			if err := os.WriteFile(path, []byte(sql+"\n"), 0644); err != nil {
				return nil, fmt.Errorf("write %s: %w", path, err)
			}
			entries = append(entries, ManifestEntry{
				ID:        st.ID,
				Seq:       seq,
				File:      name,
				Seed:      0, // filled by caller with the effective seed
				SQLSHA256: Sha256Text(sql),
			})
		}
	}
	return entries, nil
}

// safeID strips characters that would be awkward or unsafe in a file name,
// keeping the mapper's id readable. Empty ids become "select".
func safeID(id string) string {
	id = strings.TrimSpace(id)
	var b strings.Builder
	for _, r := range id {
		if r == '_' || r == '-' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "select"
	}
	return out
}

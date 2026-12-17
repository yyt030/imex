package sqlfuzz

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
)

// GeneratedFile is one SQL file produced by GenerateFiles, paired with the
// statement id and sequence it belongs to.
type GeneratedFile struct {
	ID   string
	Seq  int
	SQL  string
	Path string
}

// GenerateFiles expands each selected statement IterationsPerID times with the
// seeded RNG and writes one <id>.<seq>.sql file per shape. It returns the
// manifest entries (with SHA-256 of the SQL text) so the caller persists them.
//
// When dedup is true, shapes whose SQL text repeats within one id are dropped,
// keeping first-seen order and renumbering the surviving files consecutively.
// A fixed seed makes the whole directory byte-for-byte reproducible.
func GenerateFiles(dir string, rng *rand.Rand, sampler *Sampler, stmts []*Statement, iterationsPerID int, dedup bool) ([]ManifestEntry, error) {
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
		for i := 0; i < iterationsPerID; i++ {
			sql, err := gen.Generate(st)
			if err != nil {
				return nil, fmt.Errorf("generate %s #%d: %w", st.ID, i+1, err)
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

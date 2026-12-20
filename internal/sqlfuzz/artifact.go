package sqlfuzz

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ManifestEntry is one line of manifest.jsonl produced by `sqlfuzz generate`.
// It is the stable cross-stage identity of a generated SQL file: cmp aligns
// the two run reports on (ID, Seq) and falls back to SQLSHA256.
type ManifestEntry struct {
	ID        string `json:"id"`
	Seq       int    `json:"seq"`
	File      string `json:"file"`
	Seed      int64  `json:"seed"`
	SQLSHA256 string `json:"sql_sha256"`
}

// ElapsedStats is the timing summary run records for one statement over its
// timed repeats, in milliseconds. Avg/Min/Median/Max/P95 are all wall-clock ms.
// Median is the 50th percentile: for an even sample count it is the mean of the
// two middle values.
type ElapsedStats struct {
	Avg    float64 `json:"avg"`
	Min    float64 `json:"min"`
	Median float64 `json:"median"`
	Max    float64 `json:"max"`
	P95    float64 `json:"p95"`
}

// ReportCase is one line of a *.report.jsonl produced by `sqlfuzz run`.
// Rows carry normalised cells (string or null) so NULL stays distinct from an
// empty string; DigestOnly mode leaves Rows empty and fills RowsDigest.
// For DML statements (INSERT/UPDATE/DELETE) Rows is empty and RowsAffected
// carries the driven row count instead; Kind records the statement type.
// Both fields are omitempty so SELECT-era reports stay byte-compatible.
type ReportCase struct {
	ID           string        `json:"id"`
	Seq          int           `json:"seq"`
	SQLSHA256    string        `json:"sql_sha256"`
	SQL          string        `json:"sql"`
	Kind         StatementKind `json:"kind,omitempty"`
	Status       string        `json:"status"` // "ok" or "error"
	ElapsedMS    ElapsedStats  `json:"elapsed_ms"`
	Columns      []string      `json:"columns,omitempty"`
	Rows         [][]any       `json:"rows,omitempty"`
	RowsDigest   string        `json:"rows_digest,omitempty"`
	RowsAffected *int64        `json:"rows_affected,omitempty"`
	Error        string        `json:"error,omitempty"`
}

// WriteManifest writes manifest.jsonl into dir. Entries keep their order.
func WriteManifest(dir string, entries []ManifestEntry) error {
	return writeJSONLines(filepath.Join(dir, "manifest.jsonl"), entries)
}

// ReadManifest reads manifest.jsonl from dir.
func ReadManifest(dir string) ([]ManifestEntry, error) {
	var entries []ManifestEntry
	if err := readJSONLines(filepath.Join(dir, "manifest.jsonl"), &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// WriteReport writes a run report as JSONL (one case per line) to path.
func WriteReport(path string, cases []ReportCase) error {
	return writeJSONLines(path, cases)
}

// ReadReport reads a run report JSONL from path.
func ReadReport(path string) ([]ReportCase, error) {
	var cases []ReportCase
	if err := readJSONLines(path, &cases); err != nil {
		return nil, err
	}
	return cases, nil
}

// writeJSONLines marshals each value on its own line with a trailing newline.
func writeJSONLines[T any](path string, values []T) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	for _, v := range values {
		b, err := json.Marshal(v)
		if err != nil {
			f.Close()
			return err
		}
		if _, err := w.Write(b); err != nil {
			f.Close()
			return err
		}
		if err := w.WriteByte('\n'); err != nil {
			f.Close()
			return err
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// readJSONLines decodes a JSONL file line by line, skipping blank lines.
func readJSONLines[T any](path string, dst *[]T) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var v T
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			return fmt.Errorf("%s line: %w", path, err)
		}
		*dst = append(*dst, v)
	}
	return sc.Err()
}

// SQLFileNames returns the SQL files in dir sorted by name, so a run is
// deterministic regardless of filesystem iteration order.
func SQLFileNames(dir string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

// Sha256Text returns the hex SHA-256 of s, used as the stable SQL identity.
func Sha256Text(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// statsFromDurations folds a set of millisecond samples into ElapsedStats.
func statsFromDurations(ms []float64) ElapsedStats {
	if len(ms) == 0 {
		return ElapsedStats{}
	}
	sorted := append([]float64(nil), ms...)
	sort.Float64s(sorted)
	sum := 0.0
	for _, v := range sorted {
		sum += v
	}
	p95idx := int(float64(len(sorted))*0.95) - 1
	if p95idx < 0 {
		p95idx = 0
	}
	if p95idx >= len(sorted) {
		p95idx = len(sorted) - 1
	}
	median := sorted[len(sorted)/2]
	if len(sorted)%2 == 0 {
		median = (sorted[len(sorted)/2-1] + sorted[len(sorted)/2]) / 2
	}
	return ElapsedStats{
		Avg:    sum / float64(len(sorted)),
		Min:    sorted[0],
		Median: median,
		Max:    sorted[len(sorted)-1],
		P95:    sorted[p95idx],
	}
}

// RowsDigest hashes the normalised header+rows into a compact identity for
// --digest-only reports. NULL and empty string hash differently.
func RowsDigest(columns []string, rows [][]any) string {
	b, _ := json.Marshal(struct {
		Columns []string `json:"c"`
		Rows    [][]any  `json:"r"`
	}{columns, rows})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// IDSeqFromFileName derives (id, seq) from a <id>.<seq>.sql file name, used by
// run when a manifest is not present. seq is 0 when it cannot be parsed.
func IDSeqFromFileName(base string) (string, int) {
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	idx := strings.LastIndex(stem, ".")
	if idx > 0 {
		seq := 0
		if _, err := fmt.Sscanf(stem[idx+1:], "%d", &seq); err == nil {
			return stem[:idx], seq
		}
	}
	return stem, 0
}

// seqName formats a per-id sequence number as a zero-padded file stem.
func seqName(seq int) string { return fmt.Sprintf("%03d", seq) }

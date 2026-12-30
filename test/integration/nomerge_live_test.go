package integration

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/imex/internal/config"
)

// TestLive_NoMergeExportsStandaloneParts drives --no-merge against a live
// server. Each shard must land as its own complete file (header included and,
// with --compress, its own frame), no manifest may be written, and every part
// must import back into an empty table without a merge step.
func TestLive_NoMergeExportsStandaloneParts(t *testing.T) {
	env := newLiveEnv(t)
	dir := t.TempDir()

	src := env.liveTable(t, "nmsrc")
	env.exec(t, fmt.Sprintf(liveSourceDDL, src))
	const total = 60
	for i := 0; i < total; i++ {
		env.exec(t, "INSERT INTO `"+src+"` VALUES (?,?,?,?,?,?,?)",
			i+1, fmt.Sprintf("name-%03d", i), fmt.Sprintf("%d.%04d", i*1000, i),
			strings.Repeat("n", 20+i%20), "2026-01-01 00:00:00", []byte{byte(i), byte(i >> 8)}, i%3)
	}
	// Keep EXPLAIN's estimate in step with the rows so --shard-rows 10 really
	// splits the fixture into several ranges.
	env.exec(t, "ANALYZE TABLE `"+src+"`")
	wantRows := env.snapshotTable(t, src)

	cases := []struct {
		name     string
		format   string
		compress string
	}{
		{"del-none", config.FormatDel, config.CompressionNone},
		{"sql-zstd", config.FormatSQL, config.CompressionZstd},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := filepath.Join(dir, "parts."+tc.name+"."+tc.format)
			env.export(t, exportOptions{
				table:     src,
				format:    tc.format,
				output:    output,
				threads:   4,
				shardRows: 10,
				noMerge:   true,
				compress:  tc.compress,
			})

			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("--no-merge must not create the merged target %q: %v", output, err)
			}
			manifestPath := output + ".manifest"
			if _, err := os.Stat(manifestPath); !os.IsNotExist(err) {
				t.Fatalf("--no-merge must not write a manifest %q: %v", manifestPath, err)
			}

			parts := listNoMergeParts(t, dir, output)
			if len(parts) < 2 {
				t.Fatalf("expected the fixture to split into >=2 parts, got %v", parts)
			}

			// Every part shares the same run tag "<pid>.<sec36>" and uses
			// the same format as the default merge mode's temporary shards.
			prefix := filepath.Base(output) + "."
			runTag := ""
			before := make(map[string][]byte, len(parts))
			for i, name := range parts {
				rest := strings.TrimPrefix(name, prefix)
				fields := strings.Split(rest, ".")
				if len(fields) != 3 || fields[2] != strconv.Itoa(i) {
					t.Fatalf("part[%d] = %q, want %s<pid>.<sec36>.%d", i, name, prefix, i)
				}
				tag := fields[0] + "." + fields[1]
				if runTag == "" {
					runTag = tag
				} else if tag != runTag {
					t.Fatalf("part[%d] = %q has run tag %q, want %q", i, name, tag, runTag)
				}
				body, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatalf("read part %q: %v", name, err)
				}
				before[name] = body
				if tc.compress != config.CompressionNone {
					// Every part gets its own complete zstd frame, so each starts
					// with the zstd magic rather than sharing one merged frame.
					if !bytes.HasPrefix(body, []byte{0x28, 0xb5, 0x2f, 0xfd}) {
						t.Errorf("compressed part %q lacks a standalone zstd frame: % x", name, body[:min(len(body), 8)])
					}
				} else if tc.format == config.FormatDel {
					if !strings.HasPrefix(string(body), `"id","name"`) {
						t.Errorf("DEL part %q lacks its own header: %q", name, firstBytes(body, 40))
					}
				} else if !strings.HasPrefix(string(body), "INSERT INTO ") {
					t.Errorf("SQL part %q does not start with an INSERT: %q", name, firstBytes(body, 40))
				}
			}

			// A second run with --no-overwrite must refuse before truncating any
			// part, even though --output itself is absent.
			err := env.exportErr(t, exportOptions{
				table:       src,
				format:      tc.format,
				output:      output,
				threads:     4,
				shardRows:   10,
				noMerge:     true,
				noOverwrite: true,
				compress:    tc.compress,
			})
			if err == nil || !strings.Contains(err.Error(), "already exists") {
				t.Fatalf("--no-overwrite error = %v, want an already-exists refusal", err)
			}
			after := listNoMergeParts(t, dir, output)
			if strings.Join(after, ",") != strings.Join(parts, ",") {
				t.Fatalf("--no-overwrite refusal changed the part set: %v -> %v", parts, after)
			}
			for _, name := range after {
				body, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(body, before[name]) {
					t.Fatalf("--no-overwrite refusal changed existing part %q", name)
				}
			}

			// Each part must be independently importable. Import them one by one
			// into a fresh table; together they must reproduce the source exactly.
			dst := env.liveTable(t, "nmdst_"+tc.name)
			env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
			for _, name := range parts {
				env.importFile(t, importOptions{
					input:    filepath.Join(dir, name),
					format:   tc.format,
					mode:     config.ImportModeInsert,
					table:    dst,
					threads:  1,
					compress: tc.compress,
				})
			}
			gotRows := env.snapshotTable(t, dst)
			if len(gotRows) != len(wantRows) {
				t.Fatalf("imported rows = %d, want %d", len(gotRows), len(wantRows))
			}
			for i := range wantRows {
				if gotRows[i] != wantRows[i] {
					t.Fatalf("row %d differs after importing parts:\n got %s\nwant %s", i, gotRows[i], wantRows[i])
				}
			}
		})
	}
}

// listNoMergeParts returns the <output>.<pid>.<sec36>.<idx> shard
// files in dir, ordered by numeric shard index (not lexicographic file name).
func listNoMergeParts(t *testing.T, dir, output string) []string {
	t.Helper()
	prefix := filepath.Base(output) + "."
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	type part struct {
		name string
		idx  int
	}
	var parts []part
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasPrefix(name, prefix) {
			continue
		}
		fields := strings.Split(name[len(prefix):], ".")
		if len(fields) != 3 {
			continue
		}
		valid := true
		for i, f := range fields {
			if f == "" {
				valid = false
				break
			}
			for j := 0; j < len(f); j++ {
				c := f[j]
				ok := (c >= '0' && c <= '9') || (i < 2 && c >= 'a' && c <= 'z')
				if !ok {
					valid = false
					break
				}
			}
		}
		if !valid {
			continue
		}
		idx, err := strconv.Atoi(fields[2])
		if err != nil {
			continue
		}
		parts = append(parts, part{name: name, idx: idx})
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].idx < parts[j].idx })
	names := make([]string, len(parts))
	for i, p := range parts {
		names[i] = p.name
	}
	return names
}

func firstBytes(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}

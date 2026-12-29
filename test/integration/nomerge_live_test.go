package integration

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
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

			ext := "." + tc.format
			stem := strings.TrimSuffix(output, ext)
			prefix := filepath.Base(stem) + ".part"
			parts := listNoMergeParts(t, dir, prefix, ext)
			if len(parts) < 2 {
				t.Fatalf("expected the fixture to split into >=2 parts, got %v", parts)
			}

			before := make(map[string][]byte, len(parts))
			for i, name := range parts {
				if wantName := fmt.Sprintf("%s%04d%s", prefix, i, ext); name != wantName {
					t.Errorf("part[%d] = %q, want %q", i, name, wantName)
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
			after := listNoMergeParts(t, dir, prefix, ext)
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

// listNoMergeParts returns the sorted <prefix><digits><ext> file names in dir.
func listNoMergeParts(t *testing.T, dir, prefix, ext string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ext) {
			continue
		}
		middle := name[len(prefix) : len(name)-len(ext)]
		if middle == "" {
			continue
		}
		digits := true
		for i := 0; i < len(middle); i++ {
			if middle[i] < '0' || middle[i] > '9' {
				digits = false
				break
			}
		}
		if digits {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func firstBytes(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}

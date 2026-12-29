package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imex/internal/config"
)

// TestLive_NoMergeExportsStandaloneParts drives --no-merge against a live
// server. Each shard must land as its own complete file (header included and,
// with --compress, its own frame), the manifest must account for every part,
// and every part must import back into an empty table without a merge step.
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

	type manifestPart struct {
		Index int    `json:"index"`
		File  string `json:"file"`
		Rows  int64  `json:"rows"`
		Bytes int64  `json:"bytes"`
	}
	type manifest struct {
		Version  int            `json:"version"`
		Format   string         `json:"format"`
		Compress string         `json:"compress"`
		Threads  int            `json:"threads"`
		Shards   int            `json:"shards"`
		Rows     int64          `json:"rows"`
		Bytes    int64          `json:"bytes"`
		Parts    []manifestPart `json:"parts"`
	}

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
			raw, err := os.ReadFile(manifestPath)
			if err != nil {
				t.Fatalf("read manifest: %v", err)
			}
			var m manifest
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("parse manifest: %v\n%s", err, raw)
			}

			// A second run with --no-overwrite must refuse before truncating any
			// part or replacing the manifest, even though --output itself is absent.
			err = env.exportErr(t, exportOptions{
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
			afterRaw, err := os.ReadFile(manifestPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(afterRaw, raw) {
				t.Fatal("--no-overwrite refusal changed the existing manifest")
			}

			if m.Version != 1 || m.Format != tc.format || m.Compress != tc.compress || m.Threads != 4 {
				t.Errorf("manifest header = %+v", m)
			}
			if m.Shards < 2 || len(m.Parts) != m.Shards {
				t.Fatalf("manifest reports shards=%d parts=%d; fixture should split into >=2 parts", m.Shards, len(m.Parts))
			}
			if m.Rows != total {
				t.Errorf("manifest rows = %d, want %d", m.Rows, total)
			}

			ext := "." + tc.format
			stem := strings.TrimSuffix(output, ext)
			expectedNames := map[string]bool{filepath.Base(manifestPath): true}
			var bytesSum int64
			var rowsSum int64
			for i, part := range m.Parts {
				wantName := fmt.Sprintf("%s.part%04d%s", filepath.Base(stem), i, ext)
				if part.Index != i || part.File != wantName {
					t.Errorf("part[%d] = index %d file %q, want index %d file %q", i, part.Index, part.File, i, wantName)
				}
				partPath := filepath.Join(dir, part.File)
				body, err := os.ReadFile(partPath)
				if err != nil {
					t.Fatalf("read part %q: %v", part.File, err)
				}
				if int64(len(body)) != part.Bytes {
					t.Errorf("part %q bytes = %d, manifest says %d", part.File, len(body), part.Bytes)
				}
				if tc.compress != config.CompressionNone {
					// Every part gets its own complete zstd frame, so each starts
					// with the zstd magic rather than sharing one merged frame.
					if !bytes.HasPrefix(body, []byte{0x28, 0xb5, 0x2f, 0xfd}) {
						t.Errorf("compressed part %q lacks a standalone zstd frame: % x", part.File, body[:min(len(body), 8)])
					}
				} else if tc.format == config.FormatDel {
					if !strings.HasPrefix(string(body), `"id","name"`) {
						t.Errorf("DEL part %q lacks its own header: %q", part.File, firstBytes(body, 40))
					}
				} else if !strings.HasPrefix(string(body), "INSERT INTO ") {
					t.Errorf("SQL part %q does not start with an INSERT: %q", part.File, firstBytes(body, 40))
				}
				expectedNames[part.File] = true
				bytesSum += part.Bytes
				rowsSum += part.Rows
			}
			if bytesSum != m.Bytes {
				t.Errorf("manifest bytes = %d, parts sum to %d", m.Bytes, bytesSum)
			}
			if rowsSum != total {
				t.Errorf("manifest parts rows sum to %d, want %d", rowsSum, total)
			}

			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var actualNames []string
			for _, ent := range entries {
				name := ent.Name()
				if strings.HasPrefix(name, "parts."+tc.name+".") {
					actualNames = append(actualNames, name)
					if !expectedNames[name] {
						t.Errorf("unexpected file beside the no-merge set: %s", name)
					}
				}
			}
			if len(actualNames) != len(expectedNames) {
				t.Errorf("directory holds %d no-merge files (%v), manifest accounts for %d", len(actualNames), actualNames, len(expectedNames))
			}

			// Each part must be independently importable. Import them one by one
			// into a fresh table; together they must reproduce the source exactly.
			dst := env.liveTable(t, "nmdst_"+tc.name)
			env.exec(t, fmt.Sprintf("CREATE TABLE `%s` LIKE `%s`", dst, src))
			for _, part := range m.Parts {
				env.importFile(t, importOptions{
					input:    filepath.Join(dir, part.File),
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

func firstBytes(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return string(b)
}

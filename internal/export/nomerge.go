package export

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pkg/errors"

	"github.com/imex/internal/common"
)

// no-merge output naming.
//
// --output names a file in the default mode. With --no-merge it names the same
// logical dump, but the dump is written as one complete file per shard:
//
//   - <stem>.part0000<ext>, <stem>.part0001<ext>, ...
//   - <output>.manifest (JSON: ordered part list with row and byte counts)
//
// The extension stays at the end (orders.part0000.del, not orders.del.part0000)
// so file-type tools still recognise each part. Part numbers are zero-padded to
// four digits; a run with more than 9999 shards would widen naturally, but the
// CLI caps ranges at 256. Every part is standalone: it carries the DEL header
// (when enabled) and, under --compress, its own complete compression frame, so
// it can be handed to import on its own.

// splitOutputName splits --output into a stem and its extension. A name that is
// only an extension (".del") keeps the whole name as the stem, so the part name
// is ".del.part0000" rather than having an empty stem.
func splitOutputName(output string) (stem, ext string) {
	ext = filepath.Ext(output)
	stem = strings.TrimSuffix(output, ext)
	if stem == "" {
		return output, ""
	}
	return stem, ext
}

// shardPartFile returns the final path of shard idx in --no-merge mode.
func shardPartFile(output string, idx int) string {
	stem, ext := splitOutputName(output)
	return fmt.Sprintf("%s.part%04d%s", stem, idx, ext)
}

// shardManifestFile returns the manifest path that records the ordered parts.
func shardManifestFile(output string) string {
	return output + ".manifest"
}

// noMergePartFiles lists the part files that belong to output, sorted by index.
// It reads the destination directory rather than globbing so a path containing
// glob metacharacters is handled literally, and it only accepts a numeric
// suffix between the ".part" marker and the extension — a sibling such as
// "orders.part-notes.del" is not one of ours.
func noMergePartFiles(output string) []string {
	stem, ext := splitOutputName(output)
	prefix := filepath.Base(stem) + ".part"
	dir := filepath.Dir(output)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ext) {
			continue
		}
		middle := name[len(prefix) : len(name)-len(ext)]
		if middle == "" {
			continue
		}
		if !allDigits(middle) {
			continue
		}
		files = append(files, filepath.Join(dir, name))
	}
	sort.Strings(files)
	return files
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// existingNoMergeOutput returns the first output from a --no-merge run that
// already exists — a part or the manifest — so --no-overwrite can refuse before
// anything is written. Parts sort before the manifest by name, but either one
// means a previous complete run is present.
func existingNoMergeOutput(output string) (string, bool) {
	if parts := noMergePartFiles(output); len(parts) > 0 {
		return parts[0], true
	}
	manifest := shardManifestFile(output)
	if _, err := os.Stat(manifest); err == nil {
		return manifest, true
	}
	return "", false
}

// noMergePart is one entry in the manifest.
type noMergePart struct {
	Index int    `json:"index"`
	File  string `json:"file"`
	Rows  int64  `json:"rows"`
	Bytes int64  `json:"bytes"`
}

// noMergeManifest is the machine-readable description of a --no-merge result.
// It deliberately carries no shard-boundary values, which can be user data; the
// ordered part list and counts are everything a consumer needs to merge or
// import the set.
type noMergeManifest struct {
	Version  int           `json:"version"`
	Format   string        `json:"format"`
	Compress string        `json:"compress"`
	Threads  int           `json:"threads"`
	Shards   int           `json:"shards"`
	Rows     int64         `json:"rows"`
	Bytes    int64         `json:"bytes"`
	Parts    []noMergePart `json:"parts"`
}

// writeNoMergeManifest writes the manifest through a run-private staging file
// and renames it into place, so a reader never sees a half-written JSON file.
func writeNoMergeManifest(output, runTag string, manifest noMergeManifest) error {
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return errors.Wrap(err, "failed to encode no-merge manifest")
	}
	data = append(data, '\n')

	final := shardManifestFile(output)
	staging := fmt.Sprintf("%s.%s.tmp", final, runTag)
	if err := os.WriteFile(staging, data, 0o644); err != nil {
		return errors.Wrap(err, "failed to write no-merge manifest")
	}
	if err := os.Rename(staging, final); err != nil {
		_ = os.Remove(staging)
		return errors.Wrap(err, "failed to rename no-merge manifest into place")
	}
	return nil
}

// removeNoMergeOutputs removes the manifest and every part that belongs to
// output, plus this run's staging manifest. It is the failure path of a
// --no-merge run: a partial set of parts is never left looking like a complete
// dump. Missing files are ignored.
func removeNoMergeOutputs(output, runTag string) {
	candidates := append(noMergePartFiles(output), shardManifestFile(output))
	if runTag != "" {
		candidates = append(candidates, fmt.Sprintf("%s.%s.tmp", shardManifestFile(output), runTag))
	}
	for _, path := range candidates {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			common.Logger.Warn("failed to remove no-merge output", "file", path, "error", err)
		}
	}
}

// removeStaleNoMergeParts deletes part files from an earlier run that kept the
// same --output prefix but are not part of the completed run. Without this a
// smaller rerun would leave the old higher-numbered parts next to the new set.
func removeStaleNoMergeParts(output string, keep map[string]bool) {
	for _, path := range noMergePartFiles(output) {
		if keep[filepath.Base(path)] {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			common.Logger.Warn("failed to remove stale no-merge part", "file", path, "error", err)
		}
	}
}

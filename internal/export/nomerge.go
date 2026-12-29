package export

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/imex/internal/common"
)

// no-merge output naming.
//
// --output names a file in the default mode. With --no-merge it names the same
// logical dump, but the dump is written as one complete file per shard:
//
//   - <stem>.part0000<ext>, <stem>.part0001<ext>, ...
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

// existingNoMergeOutput returns the first part from a --no-merge run that
// already exists, so --no-overwrite can refuse before anything is written.
func existingNoMergeOutput(output string) (string, bool) {
	if parts := noMergePartFiles(output); len(parts) > 0 {
		return parts[0], true
	}
	return "", false
}

// removeNoMergeOutputs removes every part that belongs to output. It is the
// failure path of a --no-merge run: a partial set of parts is never left
// looking like a complete dump. Missing files are ignored.
func removeNoMergeOutputs(output string) {
	for _, path := range noMergePartFiles(output) {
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

package export

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/imex/internal/common"
)

// --no-merge output naming.
//
// Both parallel modes name every shard file with the same run tag:
//
//	<output>.<pid>.<sec36>.<idx>
//
// makeRunTag and shardTempFile own the format: the decimal pid and Base36 start
// second keep names short while staying unique to one process/run, so two
// concurrent exports aimed at the same --output never clobber each other's
// shard files. With --no-merge those files are the final standalone outputs
// instead of merge scratch: each carries its own DEL header and, under
// --compress, its own complete compression frame, so it can be handed to import
// on its own.

// noMergePartFiles lists shard files under output's directory whose names match
// "<output>.<pid>.<sec36>.<idx>". When runTag is non-empty (e.g.
// "12345.tqusak"), only that run's files are returned; otherwise files from
// every run are included, which is what --no-overwrite checks. Purely decimal
// run tags from earlier releases are a subset of Base36 and still match.
//
// It reads the directory rather than globbing so a path containing glob
// metacharacters is handled literally, and it only accepts digits for the pid
// and index and Base36 for the time segment — a sibling such as
// "orders.del.part-notes" is not one of ours.
func noMergePartFiles(output, runTag string) []string {
	dir := filepath.Dir(output)
	prefix := filepath.Base(output) + "."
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
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		rest := name[len(prefix):]
		if runTag != "" {
			if !strings.HasPrefix(rest, runTag+".") || !allDigits(rest[len(runTag)+1:]) {
				continue
			}
		} else {
			fields := strings.Split(rest, ".")
			if len(fields) != 3 || !allDigits(fields[0]) || !allBase36(fields[1]) || !allDigits(fields[2]) {
				continue
			}
		}
		files = append(files, filepath.Join(dir, name))
	}
	sort.Strings(files)
	return files
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func allBase36(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'z')) {
			return false
		}
	}
	return true
}

// existingNoMergeOutput returns a shard file left by any earlier --no-merge run
// for the same --output, so --no-overwrite can refuse before anything is written.
func existingNoMergeOutput(output string) (string, bool) {
	if parts := noMergePartFiles(output, ""); len(parts) > 0 {
		return parts[0], true
	}
	return "", false
}

// removeNoMergeOutputs removes every shard file belonging to one run's runTag.
// It is the failure path of a --no-merge run: a partial set of parts is never
// left looking like a complete dump, while concurrent runs on the same --output
// keep their files untouched.
func removeNoMergeOutputs(output, runTag string) {
	for _, path := range noMergePartFiles(output, runTag) {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			common.Logger.Warn("failed to remove no-merge output", "file", path, "error", err)
		}
	}
}

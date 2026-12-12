package cmd

import (
	"os"
	"strings"
)

// resolveCompress resolves --compress from three sources, in priority order:
//
//  1. the explicit flag value (flagVal != "" means the user passed --compress),
//  2. IMEX_COMPRESS from the environment,
//  3. fallback — "none" for export (no compression unless asked), "" for import
//     (auto: infer from a .zst suffix).
//
// Returning the raw resolved value (not a normalised bool) keeps the validator
// as the single place that decides whether a value is legal: an invalid
// IMEX_COMPRESS reaches validateCompression verbatim and becomes a usage error,
// exactly like an invalid typed --compress. An empty final result is left as-is:
// on import it is the auto/suffix signal the reader resolves later.
func resolveCompress(flagVal, fallback string) string {
	if flagVal != "" {
		return strings.TrimSpace(flagVal)
	}
	if v := strings.TrimSpace(os.Getenv("IMEX_COMPRESS")); v != "" {
		return v
	}
	return fallback
}

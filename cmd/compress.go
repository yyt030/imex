package cmd

import "strings"

// resolveCompress resolves --compress from two sources, in priority order:
//
//  1. the explicit flag value (flagVal != "" means the user passed --compress),
//  2. fallback — "none" for export (no compression unless asked), "" for import
//     (auto: infer from a .zst suffix).
//
// There is deliberately NO environment-variable override: per project policy an
// IMEX_* variable exists only when the user explicitly sanctions one, and none
// was sanctioned for --compress. Returning the raw resolved value (not a
// normalised bool) keeps the validator as the single place that decides whether
// a value is legal. An empty final result is left as-is: on import it is the
// auto/suffix signal the reader resolves later.
func resolveCompress(flagVal, fallback string) string {
	if flagVal != "" {
		return strings.TrimSpace(flagVal)
	}
	return fallback
}

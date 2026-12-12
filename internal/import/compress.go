package _import

import (
	"io"
	"strings"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/klauspost/compress/zstd"
)

// wantDecompress resolves whether the input stream needs a zstd decoder.
//
//   - "--compress zstd" (explicit) → true
//   - "--compress none" (explicit) → false
//   - "--compress "" (auto, the default) → true iff the path ends in .zst
//
// Parquet never decompresses here: it needs Stat/Seek on the container footer,
// which a decompression stream cannot provide, and its compression is a page
// codec handled by the Parquet reader itself. Passing --compress with parquet is
// rejected by the format-scope validator; this guard also covers the auto
// (suffix) path, which the validator cannot see because no flag was passed.
func wantDecompress(compress, format, path string) (bool, error) {
	if format == config.FormatParquet {
		if compress != "" && compress != config.CompressionNone {
			return false, common.Usagef("--compress cannot be used with --format parquet: %s", config.CompressParquetReason)
		}
		return false, nil
	}
	switch compress {
	case config.CompressionZstd:
		return true, nil
	case config.CompressionNone:
		return false, nil
	case "":
		return strings.HasSuffix(strings.ToLower(path), config.CompressionExt), nil
	default:
		// The validator rejects this first; keep the function total for callers
		// that build a config by hand.
		return false, common.Usagef("invalid --compress %q: must be one of %s", compress, strings.Join(config.Compressions(), ", "))
	}
}

// newDecompressor wraps r in a zstd decoder when want is true. The returned
// closer releases the decoder and MUST be called after the reader is done; it
// is safe to call it alongside (after) the file Close. On want=false the closer
// is a no-op and r is returned unchanged.
//
// A truncated or corrupt frame surfaces as a Read error to the DEL/SQL reader,
// reported with context by the caller — there is no separate integrity check.
func newDecompressor(r io.Reader, want bool) (io.Reader, func()) {
	if !want {
		return r, func() {}
	}
	dec, err := zstd.NewReader(r)
	if err != nil {
		// zstd.NewReader only fails on invalid options; ours are defaults. Keep
		// the signature total rather than aborting a run over an impossible case.
		common.Logger.Warn("zstd decompressor unavailable, reading raw bytes", "error", err.Error())
		return r, func() {}
	}
	return dec, dec.Close
}

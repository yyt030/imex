package _import

import (
	"io"
	"strings"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/klauspost/compress/snappy"
	"github.com/klauspost/compress/zstd"
)

// wantDecompress resolves which file-level decoder the DEL/SQL input needs. It
// returns config.CompressionZstd or config.CompressionSnappy to apply one, and
// "" to read the bytes verbatim:
//
//   - "--compress zstd"/"--compress snappy" (explicit) → that codec;
//   - "--compress none" (explicit) → no decoder;
//   - "--compress ”" (auto, the default) → codec implied by a .zst/.snz suffix.
//
// Parquet is accepted but ignored: its page codec is recorded in the footer and
// decoded by the Parquet reader itself, and framing the file would break Stat/
// Seek. So no file-level decoder is ever applied there, even when --compress
// names one or the path happens to end in a compressed suffix.
func wantDecompress(compress, format, path string) (string, error) {
	if format == config.FormatParquet {
		return "", nil
	}
	switch compress {
	case config.CompressionZstd, config.CompressionSnappy:
		return compress, nil
	case config.CompressionNone:
		return "", nil
	case "":
		lower := strings.ToLower(path)
		for _, ext := range config.CompressedExts {
			if strings.HasSuffix(lower, ext.Ext) {
				return ext.Codec, nil
			}
		}
		return "", nil
	default:
		// The validator rejects this first; keep the function total for callers
		// that build a config by hand.
		return "", common.Usagef("invalid --compress %q: must be one of %s", compress, strings.Join(config.Compressions(), ", "))
	}
}

// newDecompressor wraps r in a decoder for codec and returns a closer that MUST
// be called after the reader is done. It is safe to call it alongside (after)
// the file Close. On codec=="" (or an unknown value) the closer is a no-op and
// r is returned unchanged. The snappy stream reader holds no resources needing
// release, so its closer is a no-op too.
//
// A truncated or corrupt frame surfaces as a Read error to the DEL/SQL reader,
// reported with context by the caller — there is no separate integrity check.
func newDecompressor(r io.Reader, codec string) (io.Reader, func()) {
	switch codec {
	case config.CompressionZstd:
		dec, err := zstd.NewReader(r)
		if err != nil {
			// zstd.NewReader only fails on invalid options; ours are defaults. Keep
			// the signature total rather than aborting a run over an impossible case.
			common.Logger.Warn("zstd decompressor unavailable, reading raw bytes", "error", err.Error())
			return r, func() {}
		}
		return dec, dec.Close
	case config.CompressionSnappy:
		return snappy.NewReader(r), func() {}
	default:
		return r, func() {}
	}
}

package export

import (
	"io"
	"sync"

	"github.com/imex/internal/common"
	"github.com/imex/internal/config"
	"github.com/klauspost/compress/zstd"
	"github.com/pkg/errors"
)

// newCompressor wraps w in a single file-level compression frame when cfg asks
// for one. It returns the writer everything (header, rows/shards, footer) must
// go through, plus a closer that MUST be called after the footer is written:
// the closer flushes the codec's frame epilogue. The underlying w is NOT closed
// by the returned closer — the caller still owns the file and closes it after
// the compressor, so a partial frame is never left looking like a completed
// dump.
//
// With --compress none (the default) the returned closer is a no-op and every
// byte passes through unchanged, so existing dumps stay byte-for-byte.
//
// One frame for the whole stream is deliberate: parallel export writes its
// shard blocks into this same wrapper in shard order, so compressing the final
// stream is equivalent to compressing a single-threaded stream. Compressing
// per shard and concatenating would produce a different byte stream (and break
// the parallel==serial contract).
func newCompressor(w io.Writer, cfg *config.ExportConfig) (io.Writer, func() error) {
	if !config.CompressFile(cfg.Compress) {
		return w, func() error { return nil }
	}
	level := zstd.SpeedDefault
	enc, err := zstd.NewWriter(w, zstd.WithEncoderLevel(level))
	if err != nil {
		// Construction only fails on an invalid option; ours is fixed. Keep the
		// signature total: on the impossible error, pass bytes through so the
		// dump is still produced rather than aborting.
		common.Logger.Warn("zstd compressor unavailable, writing uncompressed", "error", err.Error())
		return w, func() error { return nil }
	}
	// The close must be idempotent: the success path finalizes it explicitly
	// (so the flush time is attributable), while a deferred call covers every
	// early return. Whichever runs second is a no-op.
	var once sync.Once
	var closeErr error
	closeFn := func() error {
		once.Do(func() {
			if err := enc.Close(); err != nil {
				closeErr = errors.Wrap(err, "failed to finalize zstd compression")
			}
		})
		return closeErr
	}
	return enc, closeFn
}

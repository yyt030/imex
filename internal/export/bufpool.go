package export

import (
	"bufio"
	"io"
	"sync"
)

// writerBufferSize matches the 256 KiB bufio buffer each DEL/SQL writer wraps
// its output in. Keeping the size in one place lets the pool hand the same
// buffer object to the next shard instead of allocating a fresh 256 KiB slice
// for every shard file a parallel export opens.
const writerBufferSize = 256 * 1024

var bufioWriterPool = sync.Pool{
	New: func() any {
		return bufio.NewWriterSize(io.Discard, writerBufferSize)
	},
}

// acquireBufioWriter returns a pooled 256 KiB bufio.Writer bound to w.
func acquireBufioWriter(w io.Writer) *bufio.Writer {
	bw := bufioWriterPool.Get().(*bufio.Writer)
	bw.Reset(w)
	return bw
}

// releaseBufioWriter detaches bw from its output and returns it to the pool.
// Reset clears any pending error state and empties the buffer, so the next
// owner starts clean; callers must have flushed or be done writing.
func releaseBufioWriter(bw *bufio.Writer) {
	if bw == nil {
		return
	}
	bw.Reset(io.Discard)
	bufioWriterPool.Put(bw)
}

// releaseWriter returns a writer's pooled buffers after its footer has been
// written (or the run failed and the writer is no longer needed). Writers that
// do not own pooled buffers (Parquet) do not implement it.
func releaseWriter(w Writer) {
	if r, ok := w.(interface{ Release() }); ok {
		r.Release()
	}
}

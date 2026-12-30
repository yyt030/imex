package common

import "sync"

// bytePoolClasses are the capacities the shared byte-buffer pool keeps, from
// the small per-row scratch up to one default --statement-size batch. The
// classes double as growth steps: a caller that needs more capacity asks for
// the next class instead of taking whatever growth append picked, so returned
// buffers can be matched to a class again by capacity alone.
var bytePoolClasses = [...]int{
	1 << 10,   // 1 KiB
	4 << 10,   // 4 KiB
	16 << 10,  // 16 KiB
	64 << 10,  // 64 KiB
	256 << 10, // 256 KiB
	1 << 20,   // 1 MiB
	8 << 20,   // 8 MiB
}

var bytePools [len(bytePoolClasses)]sync.Pool

// GetBytes returns a zero-length byte slice with at least n bytes of capacity,
// taken from the shared pool when n falls inside a kept class. Slices larger
// than the largest class are allocated directly and are not retained by the
// pool.
//
// The buffer is not cleared: callers must not assume its contents are zero.
// It is meant for scratch space that is overwritten before being read, such as
// SQL statement assembly or a batch of formatted row bytes.
func GetBytes(n int) []byte {
	for i, size := range bytePoolClasses {
		if n <= size {
			if v := bytePools[i].Get(); v != nil {
				return v.([]byte)[:0]
			}
			return make([]byte, 0, size)
		}
	}
	return make([]byte, 0, n)
}

// PutBytes returns a buffer obtained from GetBytes to the shared pool. Buffers
// whose capacity does not match a kept class (a slice grown by append, or one
// larger than the largest class) are left for the garbage collector instead of
// being retained, so one oversized row cannot pin a huge buffer in the pool
// forever.
func PutBytes(b []byte) {
	if cap(b) == 0 {
		return
	}
	for i, size := range bytePoolClasses {
		if cap(b) == size {
			bytePools[i].Put(b[:0])
			return
		}
	}
}

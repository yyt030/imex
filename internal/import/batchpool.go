package _import

import "sync"

// maxPooledBatchValues caps how many interface slots one retained batch-values
// buffer may hold. A single --statement-size batch of wide rows can need
// hundreds of thousands of slots; retaining one of those in the pool would pin
// tens of megabytes for the life of the process, so oversized buffers go back
// to the garbage collector instead.
const maxPooledBatchValues = 1 << 18 // 262,144 slots (~4 MiB of interfaces)

// batchValuesPool holds the flat []interface{} argument slices built from one
// parsed batch for database/sql. A 1000-row, 10-column import allocates a
// 160 KiB slice per batch; pooling it avoids that allocation on every batch,
// and the slice's lifetime already ends at commit because writeSession retains
// it only for the current transaction's replay buffer.
var batchValuesPool sync.Pool

// acquireBatchValues returns a zero-length slice with at least minCap slots.
func acquireBatchValues(minCap int) []interface{} {
	if v := batchValuesPool.Get(); v != nil {
		if b := v.([]interface{}); cap(b) >= minCap {
			return b[:0]
		}
	}
	return make([]interface{}, 0, minCap)
}

// releaseBatchValues clears every live element so the pool does not keep the
// previous batch's strings and byte slices reachable, then returns the backing
// array to the pool if it is within the retained ceiling.
func releaseBatchValues(b []interface{}) {
	if cap(b) == 0 || cap(b) > maxPooledBatchValues {
		return
	}
	clear(b)
	batchValuesPool.Put(b[:0])
}

package common

import "testing"

func TestBytePoolClassesAndOversize(t *testing.T) {
	for _, n := range []int{0, 1, 1 << 10, (1 << 10) + 1, 8 << 20, (8 << 20) + 1} {
		b := GetBytes(n)
		if cap(b) < n {
			t.Fatalf("GetBytes(%d) capacity = %d, want >= %d", n, cap(b), n)
		}
		if len(b) != 0 {
			t.Fatalf("GetBytes(%d) length = %d, want 0", n, len(b))
		}
		PutBytes(b)
	}
}

func TestBytePoolReusesMatchingCapacity(t *testing.T) {
	// A buffer from a kept class must come back when the same class is asked
	// for again; otherwise the pool is retaining nothing.
	first := GetBytes(64 << 10)
	limit := cap(first)
	PutBytes(first)
	second := GetBytes(64 << 10)
	if cap(second) != limit {
		t.Fatalf("reused capacity = %d, want %d", cap(second), limit)
	}
	PutBytes(second)
}

package cache

import "testing"

func TestLRUEntryAndByteLimits(t *testing.T) {
	var evicted []int
	c := LRU[int, string]{
		MaxEntries: 3,
		MaxBytes:   10,
		Size:       func(v string) int64 { return int64(len(v)) },
		OnEvict:    func(k int, _ string) { evicted = append(evicted, k) },
	}
	c.Put(1, "aaaa") // 4
	c.Put(2, "bbbb") // 8
	if _, ok := c.Get(1); !ok {
		t.Fatal("expected key 1")
	}
	c.Put(3, "cccc") // 12 > 10 -> evicts 2 (LRU)
	if _, ok := c.Peek(2); ok {
		t.Fatal("expected key 2 to be evicted")
	}
	if c.Len() != 2 || c.Bytes() != 8 {
		t.Fatalf("len=%d bytes=%d, want 2 and 8", c.Len(), c.Bytes())
	}
	if len(evicted) != 1 || evicted[0] != 2 {
		t.Fatalf("evicted=%v, want [2]", evicted)
	}
	c.Clear()
	if c.Len() != 0 || c.Bytes() != 0 {
		t.Fatalf("after clear: len=%d bytes=%d", c.Len(), c.Bytes())
	}
}

func TestLRUProtectedSkippedDuringEviction(t *testing.T) {
	protected := map[int]bool{1: true}
	c := LRU[int, int]{
		MaxEntries: 2,
		Protected:  func(k int) bool { return protected[k] },
	}
	c.Put(1, 10)
	c.Put(2, 20)
	c.Put(3, 30) // 1 is protected so 2 is evicted instead
	if _, ok := c.Peek(1); !ok {
		t.Fatal("protected key 1 was evicted")
	}
	if _, ok := c.Peek(2); ok {
		t.Fatal("unprotected key 2 should have been evicted")
	}
}

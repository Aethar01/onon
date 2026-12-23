// Package cache provides a generic bounded least-recently-used cache with
// optional entry limits, byte limits, protected-key hooks, and eviction
// callbacks.
package cache

// LRU holds entries in least-recently-used order. Its zero value is an empty,
// unbounded cache ready for use; configure limits and hooks on the exported
// fields before or during use.
type LRU[K comparable, V any] struct {
	MaxEntries int
	MaxBytes   int64
	Size       func(V) int64
	OnEvict    func(K, V)
	Protected  func(K) bool

	entries map[K]*item[K, V]
	// oldest and newest are the ends of the entries in the order of their
	// use, and spare one removed, to hold the next: a full cache drops an
	// entry for each it takes.
	oldest, newest, spare *item[K, V]
	bytes                 int64
}

type item[K comparable, V any] struct {
	key          K
	value        V
	size         int64
	older, newer *item[K, V]
}

func (c *LRU[K, V]) link(it *item[K, V]) {
	it.older, it.newer = c.newest, nil
	if c.newest != nil {
		c.newest.newer = it
	} else {
		c.oldest = it
	}
	c.newest = it
}

func (c *LRU[K, V]) unlink(it *item[K, V]) {
	if it.older != nil {
		it.older.newer = it.newer
	} else {
		c.oldest = it.newer
	}
	if it.newer != nil {
		it.newer.older = it.older
	} else {
		c.newest = it.older
	}
}

// drop removes it, invoking OnEvict.
func (c *LRU[K, V]) drop(it *item[K, V]) {
	c.unlink(it)
	delete(c.entries, it.key)
	c.bytes -= it.size
	key, value := it.key, it.value
	*it = item[K, V]{}
	c.spare = it
	if c.OnEvict != nil {
		c.OnEvict(key, value)
	}
}

// Get returns the value for key and marks it as most recently used.
func (c *LRU[K, V]) Get(key K) (V, bool) {
	it, ok := c.entries[key]
	if !ok {
		var zero V
		return zero, false
	}
	if it != c.newest {
		c.unlink(it)
		c.link(it)
	}
	return it.value, true
}

// Peek returns the value for key without changing its recency.
func (c *LRU[K, V]) Peek(key K) (V, bool) {
	it, ok := c.entries[key]
	if !ok {
		var zero V
		return zero, false
	}
	return it.value, true
}

// Put inserts or replaces key and marks it most recently used, evicting the
// least recently used entries if limits are exceeded.
func (c *LRU[K, V]) Put(key K, value V) {
	if c.entries == nil {
		c.entries = map[K]*item[K, V]{}
	}
	if old, ok := c.entries[key]; ok {
		c.drop(old)
	}
	it := c.spare
	c.spare = nil
	if it == nil {
		it = &item[K, V]{}
	}
	it.key, it.value = key, value
	if c.Size != nil {
		it.size = c.Size(value)
	}
	c.link(it)
	c.entries[key] = it
	c.bytes += it.size
	c.Evict()
}

// Remove deletes key if present and invokes OnEvict.
func (c *LRU[K, V]) Remove(key K) bool {
	it, ok := c.entries[key]
	if ok {
		c.drop(it)
	}
	return ok
}

// Evict removes the least recently used non-protected entries until both
// MaxEntries and MaxBytes (when positive) are satisfied.
func (c *LRU[K, V]) Evict() {
	for it := c.oldest; it != nil && c.overLimit(); {
		next := it.newer
		if c.Protected == nil || !c.Protected(it.key) {
			c.drop(it)
		}
		it = next
	}
}

func (c *LRU[K, V]) overLimit() bool {
	if c.MaxEntries > 0 && len(c.entries) > c.MaxEntries {
		return true
	}
	if c.MaxBytes > 0 && c.bytes > c.MaxBytes && len(c.entries) > 1 {
		return true
	}
	return false
}

// Clear removes every entry, invoking OnEvict for each.
func (c *LRU[K, V]) Clear() {
	if c.OnEvict != nil {
		for it := c.oldest; it != nil; it = it.newer {
			c.OnEvict(it.key, it.value)
		}
	}
	c.entries, c.oldest, c.newest, c.spare, c.bytes = nil, nil, nil, nil, 0
}

// Len returns the number of cached entries.
func (c *LRU[K, V]) Len() int { return len(c.entries) }

// Bytes returns the total tracked byte size of cached entries.
func (c *LRU[K, V]) Bytes() int64 { return c.bytes }

// Package cache provides a generic bounded least-recently-used cache with
// optional entry limits, byte limits, protected-key hooks, and eviction
// callbacks.
package cache

import "container/list"

// LRU holds entries in least-recently-used order. Its zero value is an empty,
// unbounded cache ready for use; configure limits and hooks on the exported
// fields before or during use.
type LRU[K comparable, V any] struct {
	MaxEntries int
	MaxBytes   int64
	Size       func(V) int64
	OnEvict    func(K, V)
	Protected  func(K) bool

	entries map[K]*list.Element
	order   list.List
	bytes   int64
}

type item[K comparable, V any] struct {
	key   K
	value V
	size  int64
}

// Get returns the value for key and marks it as most recently used.
func (c *LRU[K, V]) Get(key K) (V, bool) {
	elem, ok := c.entries[key]
	if !ok {
		var zero V
		return zero, false
	}
	c.order.MoveToBack(elem)
	return elem.Value.(item[K, V]).value, true
}

// Peek returns the value for key without changing its recency.
func (c *LRU[K, V]) Peek(key K) (V, bool) {
	elem, ok := c.entries[key]
	if !ok {
		var zero V
		return zero, false
	}
	return elem.Value.(item[K, V]).value, true
}

// Put inserts or replaces key and marks it most recently used, evicting the
// least recently used entries if limits are exceeded.
func (c *LRU[K, V]) Put(key K, value V) {
	if c.entries == nil {
		c.entries = map[K]*list.Element{}
	}
	if old, ok := c.entries[key]; ok {
		prev := c.order.Remove(old).(item[K, V])
		delete(c.entries, key)
		c.bytes -= prev.size
		if c.OnEvict != nil {
			c.OnEvict(prev.key, prev.value)
		}
	}
	var sz int64
	if c.Size != nil {
		sz = c.Size(value)
	}
	c.entries[key] = c.order.PushBack(item[K, V]{key: key, value: value, size: sz})
	c.bytes += sz
	c.Evict()
}

// Remove deletes key if present and invokes OnEvict.
func (c *LRU[K, V]) Remove(key K) bool {
	elem, ok := c.entries[key]
	if !ok {
		return false
	}
	prev := c.order.Remove(elem).(item[K, V])
	delete(c.entries, key)
	c.bytes -= prev.size
	if c.OnEvict != nil {
		c.OnEvict(prev.key, prev.value)
	}
	return true
}

// Evict removes the least recently used non-protected entries until both
// MaxEntries and MaxBytes (when positive) are satisfied.
func (c *LRU[K, V]) Evict() {
	for elem := c.order.Front(); elem != nil && c.overLimit(); {
		next := elem.Next()
		it := elem.Value.(item[K, V])
		if c.Protected != nil && c.Protected(it.key) {
			elem = next
			continue
		}
		c.order.Remove(elem)
		delete(c.entries, it.key)
		c.bytes -= it.size
		if c.OnEvict != nil {
			c.OnEvict(it.key, it.value)
		}
		elem = next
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
	for elem := c.order.Front(); elem != nil; elem = elem.Next() {
		it := elem.Value.(item[K, V])
		if c.OnEvict != nil {
			c.OnEvict(it.key, it.value)
		}
	}
	c.entries = nil
	c.order.Init()
	c.bytes = 0
}

// Len returns the number of cached entries.
func (c *LRU[K, V]) Len() int { return len(c.entries) }

// Bytes returns the total tracked byte size of cached entries.
func (c *LRU[K, V]) Bytes() int64 { return c.bytes }

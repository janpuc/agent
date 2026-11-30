package view

import (
	"sync"
)

// fileStamp uniquely identifies a file version by device, inode, size, nanosecond mtime and ctime
// (with size and mtime fallback off Linux) so cached projections are always validated against a
// live fstat and never serve stale content even across same-size atomic replacements.
type fileStamp struct {
	dev   uint64
	ino   uint64
	size  int64
	mtime int64
	ctime int64
}

type cacheEntry[V any] struct {
	stamp fileStamp
	val   V
}

// statCache is a bounded concurrency-safe cache validated by file (size, mtime).
type statCache[K comparable, V any] struct {
	mu      sync.RWMutex
	maxSize int
	items   map[K]cacheEntry[V]
}

func newStatCache[K comparable, V any](maxSize int) *statCache[K, V] {
	return &statCache[K, V]{maxSize: maxSize, items: make(map[K]cacheEntry[V], 64)}
}

func (c *statCache[K, V]) get(key K, stamp fileStamp) (V, bool) {
	c.mu.RLock()
	entry, ok := c.items[key]
	c.mu.RUnlock()
	if ok && entry.stamp == stamp {
		return entry.val, true
	}
	var zero V
	return zero, false
}

func (c *statCache[K, V]) set(key K, stamp fileStamp, val V) {
	c.mu.Lock()
	if len(c.items) >= c.maxSize {
		// Evict half the map cheaply to stay bounded without lock contention.
		n := 0
		half := c.maxSize / 2
		for k := range c.items {
			delete(c.items, k)
			n++
			if n >= half {
				break
			}
		}
	}
	c.items[key] = cacheEntry[V]{stamp: stamp, val: val}
	c.mu.Unlock()
}

type pageCacheKey struct {
	path   string
	before int64
	limit  int
}

type cachedVisiblePage struct {
	messages   []Message
	cursor     int64
	nextOffset int64
	hasMore    bool
}

type taskMetaLite struct {
	Status    string
	Ticket    string
	HasTicket bool
}

var (
	briefCache       = newStatCache[string, taskBriefMeta](1024)
	taskMetaCache    = newStatCache[string, taskMetaLite](1024)
	noteCache        = newStatCache[string, string](512)
	requestCache     = newStatCache[string, RequestRecord](1024)
	sessionDirCache  = newStatCache[string, string](256)
	visiblePageCache = newStatCache[pageCacheKey, cachedVisiblePage](128)
	latestModelCache = newStatCache[string, string](256)
	generationCache  = newStatCache[string, string](256)
	receiptFileCache = newStatCache[string, DeliveryReceipt](2048)
	mailboxMetaCache = newStatCache[string, string](2048)
)

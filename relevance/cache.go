package relevance

import (
	"hash/maphash"
	"strconv"
	"strings"
	"sync"
)

const (
	cacheShards        = 32
	cacheShardMask     = cacheShards - 1
	maxShortCacheBytes = 1024
	maxDescCacheBytes  = 2048

	titleCacheCap       = 32768
	mainMetricsCacheCap = 32768
	derivCacheCap       = 32768
	authorCacheCap      = 32768
	scrubAuthorCacheCap = 32768
	tagCacheCap         = 16384
	descCacheCap        = 4096
)

type cacheShard[V any] struct {
	mu    sync.RWMutex
	items map[string]V
	keys  []string
	pos   int
}

// shardedCache is a fixed-capacity, thread-safe content-keyed cache using
// FIFO ring eviction per shard so concurrent reads stay contention-free under RLock
// and total resident entries never grow unbounded.
type shardedCache[V any] struct {
	seed     maphash.Seed
	shardCap int
	shards   [cacheShards]cacheShard[V]
}

func newShardedCache[V any](totalCap int) *shardedCache[V] {
	perShard := max(1, totalCap/cacheShards)
	return &shardedCache[V]{
		seed:     maphash.MakeSeed(),
		shardCap: perShard,
	}
}

func (c *shardedCache[V]) capacity() int {
	if c == nil {
		return 0
	}
	return c.shardCap * cacheShards
}

func (c *shardedCache[V]) len() int {
	if c == nil {
		return 0
	}
	total := 0
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.RLock()
		total += len(sh.items)
		sh.mu.RUnlock()
	}
	return total
}

func (c *shardedCache[V]) get(key string) (V, bool) {
	if c == nil {
		var zero V
		return zero, false
	}
	sh := &c.shards[maphash.String(c.seed, key)&cacheShardMask]
	sh.mu.RLock()
	if sh.items == nil {
		sh.mu.RUnlock()
		var zero V
		return zero, false
	}
	v, ok := sh.items[key]
	sh.mu.RUnlock()
	return v, ok
}

func (c *shardedCache[V]) getSlice(items []string, maxBytes int) (val V, ok bool, cacheable bool) {
	if c == nil || len(items) == 0 {
		return val, false, false
	}
	if len(items) == 1 {
		s := items[0]
		if len(s) > maxBytes {
			return val, false, false
		}
		if s == "" || s[0] != 0 {
			v, hit := c.get(s)
			return v, hit, true
		}
	}
	var stackBuf [256]byte
	if n, fits, valid := encodeSliceKeyFixed(&stackBuf, items, maxBytes); valid && fits {
		idx := maphash.Bytes(c.seed, stackBuf[:n]) & cacheShardMask
		sh := &c.shards[idx]
		sh.mu.RLock()
		if sh.items == nil {
			sh.mu.RUnlock()
			return val, false, true
		}
		v, hit := sh.items[string(stackBuf[:n])]
		sh.mu.RUnlock()
		return v, hit, true
	} else if !valid {
		return val, false, false
	}

	key, valid := sliceCacheKey(items, maxBytes)
	if !valid {
		return val, false, false
	}
	v, hit := c.get(key)
	return v, hit, true
}

func (c *shardedCache[V]) setSlice(items []string, maxBytes int, val V) {
	if c == nil || len(items) == 0 {
		return
	}
	if len(items) == 1 {
		s := items[0]
		if len(s) > maxBytes {
			return
		}
		if s == "" || s[0] != 0 {
			c.set(s, val)
			return
		}
	}
	key, valid := sliceCacheKey(items, maxBytes)
	if !valid {
		return
	}
	c.set(key, val)
}

func encodeSliceKeyFixed(dst *[256]byte, items []string, maxBytes int) (n int, fits bool, valid bool) {
	total := 0
	for _, it := range items {
		total += len(it)
		if total > maxBytes {
			return 0, false, false
		}
	}
	dst[0] = 0
	n = 1
	var dec [20]byte
	for _, it := range items {
		v := len(it)
		pos := len(dec)
		for {
			pos--
			dec[pos] = byte('0' + v%10)
			v /= 10
			if v == 0 {
				break
			}
		}
		dlen := len(dec) - pos
		if n+dlen+1+len(it) > len(dst) {
			return 0, false, true
		}
		copy(dst[n:], dec[pos:])
		n += dlen
		dst[n] = ':'
		n++
		copy(dst[n:], it)
		n += len(it)
	}
	return n, true, true
}

func (c *shardedCache[V]) set(key string, val V) {
	if c == nil {
		return
	}
	sh := &c.shards[maphash.String(c.seed, key)&cacheShardMask]
	sh.mu.Lock()
	if sh.items == nil {
		sh.items = make(map[string]V)
	} else if _, exists := sh.items[key]; exists {
		sh.mu.Unlock()
		return
	}
	ownedKey := strings.Clone(key)
	c.insertLocked(sh, ownedKey, val)
	sh.mu.Unlock()
}

func (c *shardedCache[V]) insertLocked(sh *cacheShard[V], ownedKey string, val V) {
	if len(sh.keys) < c.shardCap {
		sh.keys = append(sh.keys, ownedKey)
	} else {
		evict := sh.keys[sh.pos]
		delete(sh.items, evict)
		sh.keys[sh.pos] = ownedKey
		sh.pos++
		if sh.pos >= len(sh.keys) {
			sh.pos = 0
		}
	}
	sh.items[ownedKey] = val
}

type titleNormEntry struct {
	norm         string
	compact      string
	normRunes    int
	compactRunes int
	rawTrimRunes int
}

type mainMetricsEntry struct {
	normMain         string
	compactMain      string
	normMainRunes    int
	compactMainRunes int
	hasSub           bool
	hasVol           bool
}

type authorNormEntry struct {
	normJoined         string
	normAuthors        []string
	compactAuthors     []string
	compactAuthorRunes []int
}

type tagNormEntry struct {
	norm    []string
	compact []string
}

type descNormEntry struct {
	norm    string
	compact string
}

type scorerCaches struct {
	titles       *shardedCache[titleNormEntry]
	mainMetrics  *shardedCache[mainMetricsEntry]
	derivs       *shardedCache[bool]
	authors      *shardedCache[authorNormEntry]
	scrubAuthors *shardedCache[[]string]
	tags         *shardedCache[tagNormEntry]
	descs        *shardedCache[descNormEntry]
}

func newScorerCaches() *scorerCaches {
	return &scorerCaches{
		titles:       newShardedCache[titleNormEntry](titleCacheCap),
		mainMetrics:  newShardedCache[mainMetricsEntry](mainMetricsCacheCap),
		derivs:       newShardedCache[bool](derivCacheCap),
		authors:      newShardedCache[authorNormEntry](authorCacheCap),
		scrubAuthors: newShardedCache[[]string](scrubAuthorCacheCap),
		tags:         newShardedCache[tagNormEntry](tagCacheCap),
		descs:        newShardedCache[descNormEntry](descCacheCap),
	}
}

// sliceCacheKey encodes a collision-free cache key for a string slice.
func sliceCacheKey(items []string, maxBytes int) (string, bool) {
	if len(items) == 0 {
		return "", false
	}
	if len(items) == 1 {
		s := items[0]
		if len(s) > maxBytes {
			return "", false
		}
		if s == "" || s[0] != 0 {
			return s, true
		}
	}
	total := 0
	for _, it := range items {
		total += len(it)
		if total > maxBytes {
			return "", false
		}
	}
	var b strings.Builder
	b.Grow(total + len(items)*4 + 1)
	b.WriteByte(0)
	var numBuf [20]byte
	for _, it := range items {
		b.Write(strconv.AppendInt(numBuf[:0], int64(len(it)), 10))
		b.WriteByte(':')
		b.WriteString(it)
	}
	return b.String(), true
}

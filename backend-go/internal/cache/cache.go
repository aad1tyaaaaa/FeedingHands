// Package cache provides a small, stdlib-only, concurrency-safe in-memory TTL cache
// with singleflight deduplication for cache misses.
package cache

import (
	"sync"
	"time"
)

type entry[V any] struct {
	val     V
	expires time.Time
}

type inflightCall[V any] struct {
	wg  sync.WaitGroup
	val V
	err error
}

// Store caches values by key for a fixed TTL and coalesces concurrent misses per key.
type Store[K comparable, V any] struct {
	ttl      time.Duration
	maxItems int

	mu       sync.RWMutex
	items    map[K]entry[V]
	inflight map[K]*inflightCall[V]
}

// New creates a Store with the given TTL and optional maxItems (<= 0 means default 10,000).
func New[K comparable, V any](ttl time.Duration, maxItems int) *Store[K, V] {
	if maxItems <= 0 {
		maxItems = 10000
	}
	return &Store[K, V]{
		ttl:      ttl,
		maxItems: maxItems,
		items:    make(map[K]entry[V]),
		inflight: make(map[K]*inflightCall[V]),
	}
}

// Get returns a cached value if present and unexpired.
func (s *Store[K, V]) Get(key K) (V, bool) {
	if s == nil || s.ttl <= 0 {
		var zero V
		return zero, false
	}
	now := time.Now()
	s.mu.RLock()
	e, ok := s.items[key]
	s.mu.RUnlock()
	if !ok || now.After(e.expires) {
		var zero V
		return zero, false
	}
	return e.val, true
}

// Set stores a value under key for the store's TTL.
func (s *Store[K, V]) Set(key K, val V) {
	if s == nil || s.ttl <= 0 {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) >= s.maxItems {
		// Evict expired entries first; if still full, clear to bound memory cheaply.
		for k, e := range s.items {
			if now.After(e.expires) {
				delete(s.items, k)
			}
		}
		if len(s.items) >= s.maxItems {
			clear(s.items)
		}
	}
	s.items[key] = entry[V]{val: val, expires: now.Add(s.ttl)}
}

// Delete removes key from the cache.
func (s *Store[K, V]) Delete(key K) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.items, key)
	s.mu.Unlock()
}

// Clear empties the cache.
func (s *Store[K, V]) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	clear(s.items)
	s.mu.Unlock()
}

// GetOrLoad returns a cached value or runs loader once across concurrent callers for the same key.
func (s *Store[K, V]) GetOrLoad(key K, loader func() (V, error)) (V, error) {
	if v, ok := s.Get(key); ok {
		return v, nil
	}
	if s == nil || s.ttl <= 0 {
		return loader()
	}

	s.mu.Lock()
	// Re-check under write lock in case another goroutine just populated it.
	if e, ok := s.items[key]; ok && !time.Now().After(e.expires) {
		s.mu.Unlock()
		return e.val, nil
	}
	if call, ok := s.inflight[key]; ok {
		s.mu.Unlock()
		call.wg.Wait()
		return call.val, call.err
	}
	call := &inflightCall[V]{}
	call.wg.Add(1)
	s.inflight[key] = call
	s.mu.Unlock()

	call.val, call.err = loader()

	s.mu.Lock()
	delete(s.inflight, key)
	if call.err == nil {
		if len(s.items) >= s.maxItems {
			now := time.Now()
			for k, e := range s.items {
				if now.After(e.expires) {
					delete(s.items, k)
				}
			}
			if len(s.items) >= s.maxItems {
				clear(s.items)
			}
		}
		s.items[key] = entry[V]{val: call.val, expires: time.Now().Add(s.ttl)}
	}
	s.mu.Unlock()

	call.wg.Done()
	return call.val, call.err
}

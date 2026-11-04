// Package cache is a small in-memory TTL cache. Concurrent loads of a key share
// one call, and failed loads are never cached.
package cache

import (
	"container/list"
	"context"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

// Policy says how long a value is reused. After TTL it is out of date, and for
// a further Stale it is still served while a refresh runs in the background.
type Policy struct {
	TTL   time.Duration
	Stale time.Duration
}

type entry struct {
	value      any
	expires    time.Time
	staleUntil time.Time
	position   *list.Element
}

type Cache struct {
	mu         sync.Mutex
	entries    map[string]*entry
	order      *list.List // Keys, oldest first
	maxEntries int
	loads      singleflight.Group
}

func New(maxEntries int) *Cache {
	return &Cache{entries: make(map[string]*entry), order: list.New(), maxEntries: maxEntries}
}

// Get returns the cached value for key, loading it if needed. load runs
// detached from ctx, as other callers may be sharing it.
func Get[T any](ctx context.Context, c *Cache, key string, policy Policy, load func() (T, error)) (T, error) {
	var zero T

	value, fresh, ok := c.lookup(key)
	if ok {
		if !fresh {
			c.start(key, policy, erase(load))
		}
		return value.(T), nil
	}

	select {
	case result := <-c.start(key, policy, erase(load)):
		if result.Err != nil {
			return zero, result.Err
		}
		return result.Val.(T), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
}

// Refresh reloads key now, whether or not its value is still fresh. On failure
// the existing value is kept.
func Refresh[T any](c *Cache, key string, policy Policy, load func() (T, error)) error {
	return (<-c.start(key, policy, erase(load))).Err
}

// Due reports whether key is missing or goes out of date within d
func (c *Cache) Due(key string, d time.Duration) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.entries[key]
	return !ok || !time.Now().Add(d).Before(e.expires)
}

func erase[T any](load func() (T, error)) func() (any, error) {
	return func() (any, error) { return load() }
}

func (c *Cache) start(key string, policy Policy, load func() (any, error)) <-chan singleflight.Result {
	return c.loads.DoChan(key, func() (any, error) {
		value, err := load()
		if err != nil {
			return nil, err
		}
		c.store(key, policy, value)
		return value, nil
	})
}

func (c *Cache) lookup(key string) (value any, fresh, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, found := c.entries[key]
	if !found {
		return nil, false, false
	}

	now := time.Now()
	if now.Before(e.expires) {
		return e.value, true, true
	}
	if now.Before(e.staleUntil) {
		return e.value, false, true
	}
	return nil, false, false
}

func (c *Cache) store(key string, policy Policy, value any) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if e, ok := c.entries[key]; ok {
		c.order.Remove(e.position)
	}

	now := time.Now()
	expires := now.Add(policy.TTL)
	c.entries[key] = &entry{
		value:      value,
		expires:    expires,
		staleUntil: expires.Add(policy.Stale),
		position:   c.order.PushBack(key),
	}

	for len(c.entries) > c.maxEntries {
		oldest := c.order.Front()
		delete(c.entries, c.order.Remove(oldest).(string))
	}
}

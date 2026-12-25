package api

import (
	"encoding/json"
	"maps"
	"strings"
	"sync"
	"time"

	"kaikku/internal/deezer"
)

type ttlCache struct {
	mu       sync.Mutex
	m        map[string]*ttlEntry
	sweeping bool
}

type ttlEntry struct {
	v      any
	err    error
	exp    time.Time
	loaded chan struct{}
}

func (e *ttlEntry) fresh(now time.Time) bool { return now.Before(e.exp) }

func (e *ttlEntry) loading() bool { return e.exp.IsZero() }

const (
	ttlCacheMaxEntries = 2000
	ttlCacheSweepEvery = time.Minute
)

func storedCached[T any](s *Server, key string, ttl time.Duration, load func() (T, error)) (T, error) {
	return cachedUntil(&s.cache, key, func() (T, time.Time, error) {
		var v T
		if s.DeezerCache != nil {
			if data, expires, ok := s.DeezerCache.Get("api:" + key); ok && json.Unmarshal(data, &v) == nil {
				return v, expires, nil
			}
		}
		v, err := load()
		expires := time.Now().Add(ttl)
		if err == nil && s.DeezerCache != nil {
			if data, err := json.Marshal(v); err == nil {
				s.DeezerCache.Put("api:"+key, data, expires)
			}
		}
		return v, expires, err
	})
}

func cached[T any](c *ttlCache, key string, ttl time.Duration, load func() (T, error)) (T, error) {
	return cachedUntil(c, key, func() (T, time.Time, error) {
		v, err := load()
		return v, time.Now().Add(ttl), err
	})
}

func peekCached[T any](c *ttlCache, key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok && e.fresh(time.Now()) {
		v, ok := e.v.(T)
		return v, ok
	}
	var zero T
	return zero, false
}

func (s *Server) requestsFor(keys ...string) int {
	n := 0
	for _, key := range keys {
		if !s.remembers(key) {
			n++
		}
	}
	return n
}

func (s *Server) remembers(key string) bool {
	if s.cache.has(key) {
		return true
	}
	if s.DeezerCache == nil {
		return false
	}
	_, _, ok := s.DeezerCache.Get("api:" + key)
	return ok
}

func cachedUntil[T any](c *ttlCache, key string, load func() (T, time.Time, error)) (T, error) {
	e, mine := c.entry(key)
	if mine {
		c.fill(key, e, func() (any, time.Time, error) { return load() })
	}
	<-e.loaded
	v, _ := e.v.(T)
	return v, e.err
}

func (c *ttlCache) has(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	return ok && (e.loading() || e.fresh(time.Now()))
}

func (c *ttlCache) entry(key string) (e *ttlEntry, mine bool) {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.m[key]; ok && (e.loading() || e.fresh(now)) {
		return e, false
	}
	if len(c.m) >= ttlCacheMaxEntries {
		c.dropExpired(now)
	}
	if c.m == nil || len(c.m) >= ttlCacheMaxEntries {
		c.m = map[string]*ttlEntry{}
	}
	e = &ttlEntry{err: errPanicked, loaded: make(chan struct{})}
	c.m[key] = e
	c.sweepLater()
	return e, true
}

func (c *ttlCache) fill(key string, e *ttlEntry, load func() (any, time.Time, error)) {
	var v any
	var exp time.Time
	err := errPanicked
	defer func() {
		c.mu.Lock()
		e.v, e.exp, e.err = v, exp, err
		if err != nil && c.m[key] == e {
			delete(c.m, key)
		}
		c.mu.Unlock()
		close(e.loaded)
	}()
	v, exp, err = load()
}

func (c *ttlCache) sweepLater() {
	if !c.sweeping {
		c.sweeping = true
		time.AfterFunc(ttlCacheSweepEvery, c.sweep)
	}
}

func (c *ttlCache) sweep() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dropExpired(time.Now())
	c.sweeping = false
	if len(c.m) > 0 {
		c.sweepLater()
	}
}

func (c *ttlCache) dropExpired(now time.Time) {
	maps.DeleteFunc(c.m, func(_ string, e *ttlEntry) bool { return !e.loading() && !e.fresh(now) })
}

func (c *ttlCache) forget(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.m {
		if strings.HasPrefix(k, prefix) {
			delete(c.m, k)
		}
	}
}

func cloneAlbums(in []deezer.Album) []deezer.Album {
	out := make([]deezer.Album, len(in))
	for i, a := range in {
		a.Contributors = append([]deezer.ArtistRef(nil), a.Contributors...)
		out[i] = a
	}
	return out
}

func cloneTracks(in []deezer.Track) []deezer.Track {
	out := make([]deezer.Track, len(in))
	for i, t := range in {
		t.Contributors = append([]deezer.ArtistRef(nil), t.Contributors...)
		out[i] = t
	}
	return out
}

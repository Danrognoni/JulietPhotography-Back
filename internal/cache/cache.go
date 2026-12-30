package cache

import (
	"sync"
	"time"
)

const (
	BucketPhotos        = "photos"
	BucketAlbums        = "albums"
	BucketServices      = "services"
	BucketProfile       = "profile"
	BucketCoverPhoto    = "coverPhoto"
	BucketSiteContent   = "siteContent"
	BucketPhysical      = "physicalPhotos"
	BucketPhysicalStore = "physicalStoreConfig"
)

type entry struct {
	value     any
	expiresAt time.Time
}

type Store struct {
	mu      sync.RWMutex
	ttl     time.Duration
	maxSize int
	buckets map[string]map[string]entry
}

func New(ttl time.Duration, maxSize int) *Store {
	if ttl <= 0 {
		ttl = 20 * time.Minute
	}
	if maxSize <= 0 {
		maxSize = 1000
	}
	return &Store{
		ttl:     ttl,
		maxSize: maxSize,
		buckets: make(map[string]map[string]entry),
	}
}

func (s *Store) Get(bucket, key string) (any, bool) {
	s.mu.RLock()
	b, ok := s.buckets[bucket]
	if !ok {
		s.mu.RUnlock()
		return nil, false
	}
	item, found := b[key]
	s.mu.RUnlock()
	if !found {
		return nil, false
	}
	if time.Now().After(item.expiresAt) {
		s.mu.Lock()
		if b2, ok2 := s.buckets[bucket]; ok2 {
			delete(b2, key)
		}
		s.mu.Unlock()
		return nil, false
	}
	return item.value, true
}

func (s *Store) Set(bucket, key string, val any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.buckets[bucket]
	if !ok {
		b = make(map[string]entry)
		s.buckets[bucket] = b
	}
	if len(b) >= s.maxSize {
		now := time.Now()
		for k, e := range b {
			if now.After(e.expiresAt) {
				delete(b, k)
			}
		}
		if len(b) >= s.maxSize {
			b = make(map[string]entry)
			s.buckets[bucket] = b
		}
	}
	b[key] = entry{
		value:     val,
		expiresAt: time.Now().Add(s.ttl),
	}
}

func (s *Store) Evict(buckets ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range buckets {
		delete(s.buckets, b)
	}
}

func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buckets = make(map[string]map[string]entry)
}

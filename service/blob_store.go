package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	errBlobTooLarge = errors.New("service: blob exceeds maximum size")
	errStoreClosed  = errors.New("service: blob store is closed")
)

type blobEntry struct {
	id        string
	data      []byte
	expiresAt time.Time
}

type blobStore struct {
	maxBlobBytes  int
	maxTotalBytes int64
	ttl           time.Duration
	now           func() time.Time

	mu         sync.Mutex
	closed     bool
	totalBytes int64
	headIndex  int
	entries    map[string]int // stable absolute positions
	order      []blobEntry
}

func newBlobStore(maxBlobBytes int, maxTotalBytes int64, ttl time.Duration) *blobStore {
	return &blobStore{
		maxBlobBytes:  maxBlobBytes,
		maxTotalBytes: maxTotalBytes,
		ttl:           ttl,
		now:           time.Now,
		entries:       make(map[string]int),
	}
}

func (s *blobStore) Put(data []byte) (string, error) {
	if len(data) > s.maxBlobBytes {
		return "", errBlobTooLarge
	}

	id, err := newUUIDv4()
	if err != nil {
		return "", err
	}
	copied := append([]byte(nil), data...)

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errStoreClosed
	}

	now := s.now()
	s.evictExpiredLocked(now)

	incoming := int64(len(copied))
	if incoming > s.maxTotalBytes {
		return "", errBlobTooLarge
	}
	for (s.totalBytes+incoming > s.maxTotalBytes || len(s.order) >= 10000) && len(s.order) > 0 {
		s.dropHeadLocked()
	}

	idx := s.headIndex + len(s.order)
	s.order = append(s.order, blobEntry{
		id:        id,
		data:      copied,
		expiresAt: now.Add(s.ttl),
	})
	s.entries[id] = idx
	s.totalBytes += incoming
	return id, nil
}

func (s *blobStore) Get(id string) ([]byte, bool) {
	if id == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, false
	}
	now := s.now()
	s.evictExpiredLocked(now)

	idx, ok := s.entries[id]
	if !ok {
		return nil, false
	}
	entry := s.order[idx-s.headIndex]
	if !now.Before(entry.expiresAt) {
		return nil, false
	}
	return append([]byte(nil), entry.data...), true
}

func (s *blobStore) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	for i := range s.order {
		clear(s.order[i].data)
	}
	s.order = nil
	s.entries = nil
	s.totalBytes = 0
}

func (s *blobStore) evictExpiredLocked(now time.Time) {
	for len(s.order) > 0 && !now.Before(s.order[0].expiresAt) {
		s.dropHeadLocked()
	}
}

func (s *blobStore) dropHeadLocked() {
	if len(s.order) == 0 {
		return
	}
	head := s.order[0]
	delete(s.entries, head.id)
	s.totalBytes -= int64(len(head.data))
	clear(head.data)

	s.order[0] = blobEntry{}
	s.order = s.order[1:]
	s.headIndex++
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("service: generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80

	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:]), nil
}

package apitoken

import (
	"math"
	"sync"
	"time"
)

// Limiter is a bounded, in-process sliding-window counter (OWASP API4:2023
// Unrestricted Resource Consumption). Each key gets `limit` requests per
// `window`; the table holds at most `capacity` keys and evicts the stalest
// when full, so a flood of distinct keys cannot grow memory without bound.
type Limiter struct {
	mu       sync.Mutex
	limit    int
	window   time.Duration
	capacity int
	now      func() time.Time
	buckets  map[string][]time.Time
}

// NewLimiter builds a limiter. now may be nil (wall clock).
func NewLimiter(limit int, window time.Duration, capacity int, now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{limit: limit, window: window, capacity: capacity, now: now, buckets: map[string][]time.Time{}}
}

// Allow counts one request for key. It returns 0 when admitted, or the whole
// seconds the caller must wait.
func (l *Limiter) Allow(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	hits := l.buckets[key]
	kept := hits[:0]
	for _, hit := range hits {
		if hit.After(cutoff) {
			kept = append(kept, hit)
		}
	}
	if len(kept) >= l.limit {
		l.buckets[key] = kept
		wait := kept[0].Add(l.window).Sub(now)
		return max(1, int(math.Ceil(wait.Seconds())))
	}
	if _, exists := l.buckets[key]; !exists && len(l.buckets) >= l.capacity {
		l.evict(cutoff)
	}
	l.buckets[key] = append(kept, now)
	return 0
}

// Peek reports, without counting, whether key is currently over its budget.
func (l *Limiter) Peek(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)
	live := 0
	var oldest time.Time
	for _, hit := range l.buckets[key] {
		if hit.After(cutoff) {
			if live == 0 {
				oldest = hit
			}
			live++
		}
	}
	if live < l.limit {
		return 0
	}
	return max(1, int(math.Ceil(oldest.Add(l.window).Sub(now).Seconds())))
}

// evict drops expired buckets, then the stalest live one if still full. A
// bucket at its limit is a caller being throttled: it goes only when every
// live bucket is at its limit, so a flood of new keys cannot reset it.
func (l *Limiter) evict(cutoff time.Time) {
	var stalest, stalestFull string
	var stalestAt, stalestFullAt time.Time
	for key, hits := range l.buckets {
		if len(hits) == 0 || !hits[len(hits)-1].After(cutoff) {
			delete(l.buckets, key)
			continue
		}
		last := hits[len(hits)-1]
		live := 0
		for _, hit := range hits {
			if hit.After(cutoff) {
				live++
			}
		}
		if live >= l.limit {
			if stalestFull == "" || last.Before(stalestFullAt) {
				stalestFull, stalestFullAt = key, last
			}
			continue
		}
		if stalest == "" || last.Before(stalestAt) {
			stalest, stalestAt = key, last
		}
	}
	if len(l.buckets) < l.capacity {
		return
	}
	if stalest == "" {
		stalest = stalestFull
	}
	if stalest != "" {
		delete(l.buckets, stalest)
	}
}

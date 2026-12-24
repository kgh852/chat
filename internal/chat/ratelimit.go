package chat

import (
	"sync"
	"time"
)

type rateLimit struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu    sync.Mutex
	start time.Time
	used  map[string][]time.Time
}

func newRateLimit(limit int, window time.Duration, now func() time.Time) *rateLimit {
	return &rateLimit{limit: limit, window: window, now: now, start: now(), used: map[string][]time.Time{}}
}

func (r *rateLimit) take(key string) (refund func(), ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	r.sweep(now)
	recent := r.recent(key, now)
	if len(recent) >= r.limit {
		return nil, false
	}
	r.used[key] = append(recent, now)
	return func() { r.giveBack(key, now) }, true
}

func (r *rateLimit) recent(key string, now time.Time) []time.Time {
	times := r.used[key]
	for len(times) > 0 && now.Sub(times[0]) >= r.window {
		times = times[1:]
	}
	return times
}

func (r *rateLimit) sweep(now time.Time) {
	if now.Sub(r.start) < r.window {
		return
	}
	r.start = now
	for key := range r.used {
		if len(r.recent(key, now)) == 0 {
			delete(r.used, key)
		}
	}
}

func (r *rateLimit) giveBack(key string, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, t := range r.used[key] {
		if t.Equal(at) {
			r.used[key] = append(r.used[key][:i:i], r.used[key][i+1:]...)
			return
		}
	}
}

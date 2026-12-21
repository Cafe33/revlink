package main

import (
	"context"
	"log"
	"sync/atomic"
	"time"
)

type poolSizer struct{ floor, ceiling, goal, quiet int }

func poolFor(n int, managed bool) poolSizer {
	maxReady := n
	if managed && n > 1 {
		maxReady = max(n, 48)
	}
	return poolSizer{n, maxReady, n, 0}
}

// Changes at most once per 250 ms. Only successful demand can grow the pool.
// Let already authenticated spares retire naturally, never cut active streams.
func (s *poolSizer) adjust(ready, active int, opened uint64) int {
	need := min(s.ceiling, s.floor+active/8+int(min(opened, 32))*2)
	if opened > 0 && ready < s.goal/2 {
		need = max(need, min(s.ceiling, s.goal+8))
	}
	switch {
	case need > s.goal:
		s.goal = min(need, s.goal+8)
		s.quiet = 0
	case need <= s.goal-2:
		s.quiet++
		if s.quiet >= 40 {
			s.goal = max(need, s.goal-4)
			s.quiet = 0
		}
	default:
		s.quiet = 0
	}
	return s.goal
}
func (s poolSizer) manage(ctx context.Context, goal, ready *atomic.Int64, active chan struct{}, opened *atomic.Uint64) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var prev uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			n := opened.Load()
			want := s.adjust(int(ready.Load()), len(active), n-prev)
			if constrained.Load() {
				want = min(8, s.floor)
			}
			want = min(want, max(min(8, s.floor), cap(active)-len(active)))
			goal.Store(int64(want))
			prev = n
		}
	}
}
func waitForDemand(ctx context.Context, worker int, goal *atomic.Int64) bool {
	if worker < int(goal.Load()) {
		return ctx.Err() == nil
	}
	tick := time.NewTicker(150*time.Millisecond + time.Duration(worker%11)*time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
			if worker < int(goal.Load()) {
				return true
			}
		}
	}
}
func pulse(ctx context.Context, f func()) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			f()
		}
	}
}
func missNotice(n uint64) {
	if n == 1 || n%100 == 0 {
		log.Printf("No ready Bridge socket for client (total %d)", n)
	}
}

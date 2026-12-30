package main

import "time"

const fresh460 = int64(60 * time.Second)

func (l *lane) record460(us, now int64) {
	old := l.delay.Load()
	if old > 0 && now-l.sampled.Load() < fresh460 {
		us = (3*old + us) / 4
	}
	l.delay.Store(us)
	l.sampled.Store(now)
}
func prefer460(a []*lane, now int64) {
	best := 0
	var score, base int64
	for i, l := range a {
		age := now - l.sampled.Load()
		d := l.delay.Load()
		if age < 0 || age >= fresh460 || d <= 0 || l.streak.Load() != 0 {
			if i == 0 {
				return
			}
			continue
		}
		cost := d * (16 + int64(max(0, l.pending.Load()))) / 16
		if i == 0 {
			base = cost
		}
		if i == 0 || cost < score {
			best = i
			score = cost
		}
	}
	if best > 0 && base-score >= max(int64(5000), base/5) {
		winner := a[best]
		copy(a[1:best+1], a[:best])
		a[0] = winner
	}
}

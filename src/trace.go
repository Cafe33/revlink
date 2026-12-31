package main

import (
	"fmt"
	"time"
)

type rateTrace struct {
	total          int64
	start, elapsed time.Duration
	bytes, count   int
	peak, last     float64
}

func (r *rateTrace) observe(t time.Duration, n int) {
	r.bytes += n
	d := t - r.start
	if d < 500*time.Millisecond {
		return
	}
	r.last = float64(r.bytes) * 8 / 1e6 / d.Seconds()
	r.peak = max(r.peak, r.last)
	r.count++
	r.bytes = 0
	r.start = t
}
func (s sample) detail(phase string) string {
	if s.parallel != nil {
		return fmt.Sprintf("%s %s %d streams DL %.1f UL %.1f Mbps | %s | %.2fs/%.2fs | %.1f/%.1f MB", phase, pretty(s), s.parallel.streams, s.Down, s.Up, s.parallel.loadText(), s.parallel.down.Seconds(), s.parallel.up.Seconds(), s.Down*s.parallel.down.Seconds()/8, s.Up*s.parallel.up.Seconds()/8)
	}
	tr := s.trace
	summary := fmt.Sprintf("%s %s  DOWN %.1f UP %.1f Mbps  DL %.2fs", phase, pretty(s), s.Down, s.Up, tr.elapsed.Seconds())
	if tr.count < 2 {
		return summary + "  short sample"
	}
	return summary + fmt.Sprintf("  DL peak %.1f last %.1f Mbps (%d windows >=0.5s)", tr.peak, tr.last, tr.count)
}

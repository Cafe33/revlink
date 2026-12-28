package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Short bursts always
// bypass bulk scheduling. Yield at most once per quantum under contention.
var urgent atomic.Int64

// Bulk writers join the FIFO of a buffered channel under contention. Each
// turn grants one write. Never let a stalled peer hold up the whole process.
var bulkSlots = make(chan struct{}, max(4, min(32, runtime.GOMAXPROCS(0)*2)))

func bulkTurn(slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
	}
	timer := time.NewTimer(500 * time.Microsecond)
	defer timer.Stop()
	select {
	case slots <- struct{}{}:
		return true
	case <-timer.C:
		return false
	}
}

type burstQueue struct {
	bytes int
	turn  bool
	last  time.Time
}

func (q *burstQueue) classify(n int, now time.Time) bool {
	q.turn = false
	if now.Sub(q.last) > 40*time.Millisecond {
		q.bytes = 0
	}
	q.last = now
	q.bytes += n
	if n <= 2048 || q.bytes <= 16384 {
		return true
	}
	if q.bytes >= 128<<10 {
		q.turn = true
		q.bytes = 16385
		if urgent.Load() > 0 && inFlight.Load() > int64(cap(bulkSlots)) {
			runtime.Gosched()
		}
	}
	return false
}
func trafficBusy() bool {
	read := func() int64 {
		var n int64
		for _, line := range strings.Split(readText("/proc/net/dev"), "\n") {
			f := strings.Fields(line)
			if len(f) < 10 || f[0] == "lo:" {
				continue
			}
			for _, idx := range []int{1, 9} {
				v, _ := strconv.ParseInt(f[idx], 10, 64)
				n += v
			}
		}
		return n
	}
	prev := read()
	time.Sleep(200 * time.Millisecond)
	return read()-prev > 250000
}
func hostWorkers() int {
	entries, _ := os.ReadDir("/proc")
	n := 0
	for _, d := range entries {
		if _, e := strconv.Atoi(d.Name()); e != nil {
			continue
		}
		if strings.TrimSpace(readText("/proc/"+d.Name()+"/comm")) == "revlink" {
			n++
		}
	}
	return max(1, n)
}
func shareScratch(limit, ram int64, n int) int64 {
	if ram <= 0 || n <= 1 {
		return limit
	}
	return min(limit, max(512<<10, ram/16/int64(n)))
}

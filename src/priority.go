package main

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Short bursts always
// bypass bulk scheduling. Yield at most once per quantum under contention.
var urgent atomic.Int64

// Bulk writers join the FIFO of a buffered channel under contention. Each
// turn grants one write. Never let a stalled peer hold up the whole process.
var bulkSlots = make(chan struct{}, max(4, min(32, runtime.GOMAXPROCS(0)*2)))
var busyThreshold atomic.Int64

func thresholdForCPU(cpu int) int64 { return int64(max(4, min(cap(bulkSlots), cpu*2))) }
func bulkBusyThreshold() int64 {
	if n := busyThreshold.Load(); n > 0 {
		return n
	}
	return int64(cap(bulkSlots))
}

// A timeout is needed only for a contended bulk writer; reuse stopped timers
// under Go's synchronous timer-channel semantics to avoid allocation churn.
var bulkTimers = sync.Pool{New: func() any {
	t := time.NewTimer(time.Hour)
	t.Stop()
	return t
}}

func bulkTurn(slots chan struct{}) bool {
	select {
	case slots <- struct{}{}:
		return true
	default:
	}
	timer := bulkTimers.Get().(*time.Timer)
	timer.Reset(500 * time.Microsecond)
	select {
	case slots <- struct{}{}:
		// Stop/drain before pooling, including legacy asynchronous timer mode.
		if !timer.Stop() {
			<-timer.C
		}
		bulkTimers.Put(timer)
		return true
	case <-timer.C:
		bulkTimers.Put(timer)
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
		if urgent.Load() > 0 && inFlight.Load() > bulkBusyThreshold() {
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
		if isRevlinkWorker(strings.TrimSpace(readText("/proc/" + d.Name() + "/comm"))) {
			n++
		}
	}
	return max(1, n)
}

// Linux comm truncates versioned executable names at 15 bytes.
func isRevlinkWorker(name string) bool {
	return name == "revlink" || strings.HasPrefix(name, "revlink-v")
}
func shareScratch(limit, ram int64, n int) int64 {
	if ram <= 0 || n <= 1 {
		return limit
	}
	return min(limit, max(512<<10, ram/16/int64(n)))
}

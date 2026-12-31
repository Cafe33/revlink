package main

import (
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const mib = 1 << 20

var scratchLimit atomic.Int64
var constrained atomic.Bool
var inFlight atomic.Int64
var totalBytes atomic.Uint64
var readyCeiling = 48

func memoryBytes() int64 {
	var n int64
	for _, line := range strings.Split(readText("/proc/meminfo"), "\n") {
		if v := strings.Fields(line); len(v) > 1 && v[0] == "MemTotal:" {
			x, _ := strconv.ParseInt(v[1], 10, 64)
			n = x * 1024
			break
		}
	}
	for _, p := range []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"} {
		if x, e := strconv.ParseInt(readText(p), 10, 64); e == nil && x > 0 && (n == 0 || x < n) {
			n = x
		}
	}
	return n
}
func limits454(n int64, cpu int) (int64, int) {
	if n <= 0 {
		n = 2048 * mib
	}
	budget := max(int64(2*mib), min(n/128, int64(32*mib)))
	ceiling := min(32, 16+cpu*8, int(8+budget/(512<<10)))
	return budget, ceiling
}

// processLimit is the soft heap target for one tunnel process. Every tunnel
// runs as its own service, so the share stays small: 1/8 of RAM, at most 256 MiB.
func processLimit(ram int64) int64 {
	return max(int64(32*mib), min(ram/8, int64(256*mib)))
}
func init() { scratchLimit.Store(64 * mib) }

// Reduce scheduler contention on shared hosts. Respect explicit operator settings.
func workerWidth(cpu, processes int) int {
	if processes < 3 || cpu < 2 {
		return max(1, cpu)
	}
	return min(cpu, max(1, (2*cpu+processes-1)/processes))
}
func resources454() {
	cpu := runtime.GOMAXPROCS(0)
	auto := os.Getenv("GOMAXPROCS") == "" && runtime.GOOS == "linux"
	tune := func(workers int) {
		if auto {
			if n := workerWidth(cpu, workers); n != runtime.GOMAXPROCS(0) {
				runtime.GOMAXPROCS(n)
			}
		}
	}
	if auto {
		tune(hostWorkers())
	}
	ram := memoryBytes()
	_, lowMemErr := os.Stat(stateRoot + "/low-ram.enabled")
	smallVM = os.Getenv("REVLINK_LOW_RAM") == "1" || (lowMemErr == nil && os.Getenv("REVLINK_LOW_RAM") != "0")
	if smallVM && os.Getenv("REVLINK_QUIET_SHRINK") == "" {
		quiet460 = true
	}
	limit, slots := limits454(ram, runtime.GOMAXPROCS(0))
	readyCeiling = slots
	scratchLimit.Store(limit)
	if ram > 0 && os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(processLimit(ram))
	}
	if os.Getenv("GOGC") == "" {
		// Allow more allocation between collections on larger hosts, retaining the soft limit.
		gc := 50
		if ram >= 4*1024*mib {
			gc = 85
		}
		debug.SetGCPercent(gc)
	}
	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		var prev uint64
		var priorCPU int64
		var steps, idle int
		for range tick.C {
			var ms runtime.MemStats
			runtime.ReadMemStats(&ms)
			// After 30 s with no streams, hand unused heap back to the kernel.
			if inFlight.Load() == 0 {
				idle++
			} else {
				idle = 0
			}
			if idle == 6 && ms.HeapIdle-ms.HeapReleased > 4*mib {
				debug.FreeOSMemory()
			}
			cap := debug.SetMemoryLimit(-1)
			used := int64(ms.Sys - ms.HeapReleased)
			if used > cap-cap/4 {
				constrained.Store(true)
			} else if used < cap/2 {
				constrained.Store(false)
			}
			if steps%6 == 0 {
				base, _ := limits454(ram, runtime.GOMAXPROCS(0))
				workers := hostWorkers()
				tune(workers)
				limit = shareScratch(base, ram, workers)
			}
			target := limit
			if constrained.Load() {
				target = max(mib, limit/4)
			}
			scratchLimit.Store(target)
			steps++
			if steps%6 == 0 && (inFlight.Load() > 0 || prev != totalBytes.Load()) {
				bytes := totalBytes.Load()
				cpu := cpuMicros()
				ratio := float64(0)
				if bytes > prev && cpu > priorCPU {
					ratio = float64(cpu-priorCPU) * 1000 / float64(bytes-prev)
				}
				log.Printf("Resources active=%d scratch_KiB=%d budget_KiB=%d heap_KiB=%d relay_bytes=%d process_cpu_s_per_GB=%.3f", inFlight.Load(), largeInUse.Load()/1024, target/1024, ms.HeapAlloc/1024, bytes-prev, ratio)
				prev, priorCPU = bytes, cpu
			} else if steps%6 == 0 {
				prev, priorCPU = totalBytes.Load(), cpuMicros()
			}
		}
	}()
}

package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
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
	if runtime.GOOS == "linux" {
		n = minPositive(n, cgroupMemoryLimit("/sys/fs/cgroup", readText("/proc/self/cgroup")))
	}
	return n
}
func minPositive(a, b int64) int64 {
	if b <= 0 {
		return a
	}
	if a <= 0 || b < a {
		return b
	}
	return a
}

// A systemd service can have its own cgroup limit below the host or root
// cgroup limit. Walk ancestors and ignore unlimited or malformed values.
func cgroupMemoryLimit(root, membership string) int64 {
	var limit int64
	walk := func(base, rel, filename string) {
		dir := filepath.Join(base, strings.TrimPrefix(filepath.Clean("/"+rel), "/"))
		for {
			if v, e := strconv.ParseInt(strings.TrimSpace(readText(filepath.Join(dir, filename))), 10, 64); e == nil && v > 0 && v < 1<<60 {
				limit = minPositive(limit, v)
			}
			if dir == base {
				break
			}
			dir = filepath.Dir(dir)
		}
	}
	walk(root, "", "memory.max")
	walk(filepath.Join(root, "memory"), "", "memory.limit_in_bytes")
	for _, line := range strings.Split(membership, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		if parts[0] == "0" && parts[1] == "" {
			walk(root, parts[2], "memory.max")
		}
		for _, c := range strings.Split(parts[1], ",") {
			if c == "memory" {
				walk(filepath.Join(root, "memory"), parts[2], "memory.limit_in_bytes")
			}
		}
	}
	return limit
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

// Keep the aggregate soft target proportional to the number of local
// tunnel services, without forcing a single busy service below 32 MiB.
func sharedProcessLimit(ram int64, workers int, low bool) int64 {
	target := processLimit(ram)
	if ram <= 0 {
		return target
	}
	share := ram / 2 / int64(max(1, workers))
	if low {
		share = min(share, int64(128*mib))
	}
	return max(int64(32*mib), min(target, share))
}

func init() { scratchLimit.Store(64 * mib) }

// Reduce scheduler contention on shared hosts. Respect explicit operator settings.
func workerWidth(cpu, processes int) int {
	if processes < 3 || cpu < 2 {
		return max(1, cpu)
	}
	return min(cpu, max(1, (2*cpu+processes-1)/processes))
}

// Reduce GC CPU while busy only with ample measured headroom; restore the
// conservative baseline when pressure returns or activity disappears.
func gcTarget(base int, active, used, limit int64, pressure bool) int {
	if pressure || active < 16 || limit <= 0 || limit >= 1<<60 || used >= limit/2 {
		return base
	}
	return min(100, base+25)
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
	workers := hostWorkers()
	if auto {
		tune(workers)
	}
	busyThreshold.Store(thresholdForCPU(runtime.GOMAXPROCS(0)))
	ram := memoryBytes()
	_, lowMemErr := os.Stat(stateRoot + "/low-ram.enabled")
	lowRAM := os.Getenv("REVLINK_LOW_RAM")
	smallVM = lowRAM == "1" || (lowRAM != "0" && (lowMemErr == nil || (ram > 0 && ram <= 1024*mib)))
	if smallVM && os.Getenv("REVLINK_QUIET_SHRINK") == "" {
		quiet460 = true
	}
	limit, slots := limits454(ram, runtime.GOMAXPROCS(0))
	readyCeiling = slots
	limit = shareScratch(limit, ram, workers)
	scratchLimit.Store(limit)
	autoMemory := ram > 0 && os.Getenv("GOMEMLIMIT") == ""
	if autoMemory {
		debug.SetMemoryLimit(sharedProcessLimit(ram, workers, smallVM))
	}
	autoGC := os.Getenv("GOGC") == ""
	baseGC := 50
	if ram >= 4*1024*mib {
		baseGC = 85
	}
	if autoGC {
		debug.SetGCPercent(baseGC)
	}

	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		var prev uint64
		var priorCPU int64
		var steps, idle, candidateTicks int
		currentGC := baseGC
		samples := []metrics.Sample{
			{Name: "/memory/classes/total:bytes"},
			{Name: "/memory/classes/heap/released:bytes"},
			{Name: "/memory/classes/heap/free:bytes"},
			{Name: "/memory/classes/heap/objects:bytes"},
		}
		for range tick.C {
			metrics.Read(samples)
			used := int64(samples[0].Value.Uint64() - samples[1].Value.Uint64())
			freeHeap := samples[2].Value.Uint64()
			liveHeap := samples[3].Value.Uint64()
			// After 30 s with no streams, hand unused heap back to the kernel.
			if inFlight.Load() == 0 {
				idle++
			} else {
				idle = 0
			}
			if idle == 6 && freeHeap > 4*mib && (smallVM || constrained.Load()) {
				debug.FreeOSMemory()
			}
			cap := debug.SetMemoryLimit(-1)
			if used > cap-cap/4 {
				constrained.Store(true)
			} else if used < cap/2 {
				constrained.Store(false)
			}
			if steps%6 == 0 {
				base, _ := limits454(ram, runtime.GOMAXPROCS(0))
				workers := hostWorkers()
				tune(workers)
				busyThreshold.Store(thresholdForCPU(runtime.GOMAXPROCS(0)))
				if autoMemory {
					target := sharedProcessLimit(ram, workers, smallVM)
					if target != debug.SetMemoryLimit(-1) {
						debug.SetMemoryLimit(target)
					}
				}
				limit = shareScratch(base, ram, workers)
			}
			if autoGC {
				next := gcTarget(baseGC, inFlight.Load(), used, debug.SetMemoryLimit(-1), constrained.Load())
				if next < currentGC {
					debug.SetGCPercent(next)
					currentGC = next
					candidateTicks = 0
				} else if next > currentGC {
					candidateTicks++
					if candidateTicks >= 3 {
						debug.SetGCPercent(next)
						currentGC = next
						candidateTicks = 0
					}
				} else {
					candidateTicks = 0
				}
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
				log.Printf("Resources active=%d scratch_KiB=%d budget_KiB=%d heap_KiB=%d relay_bytes=%d process_cpu_s_per_GB=%.3f", inFlight.Load(), largeInUse.Load()/1024, target/1024, liveHeap/1024, bytes-prev, ratio)
				prev, priorCPU = bytes, cpu
			} else if steps%6 == 0 {
				prev, priorCPU = totalBytes.Load(), cpuMicros()
			}
		}
	}()
}

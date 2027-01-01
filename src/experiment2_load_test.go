package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func experimentStreams(t *testing.T) int {
	n, e := strconv.Atoi(os.Getenv("REVLINK_BENCH_STREAMS"))
	if e != nil || n < 1 {
		t.Skip("set REVLINK_BENCH_STREAMS")
	}
	return n
}
func benchRSS() uint64 {
	for _, line := range strings.Split(readText("/proc/self/status"), "\n") {
		f := strings.Fields(line)
		if len(f) > 1 && f[0] == "VmRSS:" {
			v, _ := strconv.ParseUint(f[1], 10, 64)
			return v * 1024
		}
	}
	return 0
}
func TestExperiment2QueueLoad(t *testing.T) {
	n := experimentStreams(t)
	debug.FreeOSMemory()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	q := make([]*edgeBatch, n)
	p := bytes.Repeat([]byte{77}, 256)
	for i := range q {
		q[i] = newEdgeBatch()
		if _, e := q[i].Write(p); e != nil {
			t.Fatal(e)
		}
	}
	debug.FreeOSMemory()
	runtime.ReadMemStats(&after)
	pinned := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	for _, x := range q {
		if got, e := io.ReadFull(x, make([]byte, len(p))); e != nil || got != len(p) {
			t.Fatal(got, e)
		}
	}
	ready := make(chan struct{})
	var wg sync.WaitGroup
	var bad atomic.Int64
	for _, x := range q {
		wg.Add(2)
		go func(q *edgeBatch) {
			defer wg.Done()
			<-ready
			defer q.finish(nil)
			for range 128 {
				if k, e := q.Write(p); e != nil || k != len(p) {
					bad.Add(1)
					return
				}
			}
		}(x)
		go func(q *edgeBatch) {
			defer wg.Done()
			<-ready
			b := make([]byte, len(p))
			for range 128 {
				if k, e := io.ReadFull(q, b); e != nil || k != len(p) || !bytes.Equal(b, p) {
					bad.Add(1)
					q.Close()
					return
				}
			}
		}(x)
	}
	cpu := cpuMicros()
	start := time.Now()
	close(ready)
	wg.Wait()
	dur := time.Since(start)
	for _, x := range q {
		x.Close()
	}
	if bad.Load() != 0 {
		t.Fatal("corrupt data", bad.Load())
	}
	fmt.Printf("QUEUE streams=%d pinned_KiB=%d cpu_ms=%.2f Mbps=%.2f errors=%d\n", n, pinned/1024, float64(cpuMicros()-cpu)/1000, float64(n*128*len(p))*8e-6/dur.Seconds(), bad.Load())
}
func localPair(l net.Listener) (net.Conn, net.Conn, error) {
	c, e := net.DialTimeout("tcp", l.Addr().String(), 3*time.Second)
	if e != nil {
		return nil, nil, e
	}
	s, e := l.Accept()
	if e != nil {
		c.Close()
		return nil, nil, e
	}
	return c, s, nil
}
func TestExperiment2TCPLoad(t *testing.T) {
	n := experimentStreams(t)
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	debug.FreeOSMemory()
	initial := benchRSS()
	clients := make([]net.Conn, n)
	var workers sync.WaitGroup
	for i := range clients {
		x, a, e := localPair(l)
		if e != nil {
			t.Fatal(e)
		}
		b, y, e := localPair(l)
		if e != nil {
			t.Fatal(e)
		}
		clients[i] = x
		workers.Add(2)
		go func() {
			defer workers.Done()
			defer a.Close()
			defer b.Close()
			relayMode(ctx, true, a, b, 0, nil, nil)
		}()
		go func() { defer workers.Done(); defer y.Close(); io.Copy(y, y) }()
	}
	defer func() {
		for _, c := range clients {
			c.Close()
		}
		cancel()
		workers.Wait()
	}()
	time.Sleep(100 * time.Millisecond)
	debug.FreeOSMemory()
	idle := benchRSS()
	startCh := make(chan struct{})
	stop := make(chan struct{})
	var peak atomic.Uint64
	peak.Store(idle)
	go func() {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				if v := benchRSS(); v > peak.Load() {
					peak.Store(v)
				}
			}
		}
	}()
	var wg sync.WaitGroup
	var bad, total atomic.Int64
	lat := make([]time.Duration, n)
	for i, c := range clients {
		wg.Add(1)
		go func(i int, c net.Conn) {
			defer wg.Done()
			defer c.Close()
			<-startCh
			c.SetDeadline(time.Now().Add(20 * time.Second))
			size, loops := 256, 32
			if i%10 == 0 {
				size, loops = 16384, 128
			}
			p := bytes.Repeat([]byte{byte(i%251 + 1)}, size)
			b := make([]byte, size)
			for j := 0; j < loops; j++ {
				begin := time.Now()
				k, e := c.Write(p)
				if e != nil || k != size {
					bad.Add(1)
					return
				}
				k, e = io.ReadFull(c, b)
				if e != nil || k != size || !bytes.Equal(b, p) {
					bad.Add(1)
					return
				}
				if size == 256 {
					lat[i] += time.Since(begin)
				}
				total.Add(int64(size))
			}
			if size == 256 {
				lat[i] /= time.Duration(loops)
			}
		}(i, c)
	}
	cpu := cpuMicros()
	start := time.Now()
	close(startCh)
	wg.Wait()
	dur := time.Since(start)
	close(stop)
	used := cpuMicros() - cpu
	if v := benchRSS(); v > peak.Load() {
		peak.Store(v)
	}
	if bad.Load() != 0 {
		t.Fatal("echo errors", bad.Load())
	}
	var small []time.Duration
	for _, v := range lat {
		if v > 0 {
			small = append(small, v)
		}
	}
	sort.Slice(small, func(i, j int) bool { return small[i] < small[j] })
	p95 := time.Duration(0)
	if len(small) > 0 {
		p95 = small[(len(small)-1)*95/100]
	}
	fmt.Printf("TCP streams=%d initial_KiB=%d idle_KiB=%d peak_KiB=%d idle_delta_KiB=%d peak_delta_KiB=%d CPU_ms=%.2f Mbps=%.2f small_mean_p95_ms=%.3f verified_bytes=%d errors=%d\n", n, initial/1024, idle/1024, peak.Load()/1024, int64(idle-initial)/1024, int64(peak.Load()-initial)/1024, float64(used)/1000, float64(total.Load())*8e-6/dur.Seconds(), float64(p95)/float64(time.Millisecond), total.Load(), bad.Load())
}

func BenchmarkExperiment2BulkTurn(b *testing.B) {
	slots := make(chan struct{}, 1)
	slots <- struct{}{}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if bulkTurn(slots) {
			b.Fatal("overflow")
		}
	}
}

func BenchmarkExperiment2RPCRead(b *testing.B) {
	for _, size := range []int{256, 1200, 16384} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			var wire bytes.Buffer
			payload := bytes.Repeat([]byte{9}, size)
			if _, e := (rpcWriter{&wire}).Write(payload); e != nil {
				b.Fatal(e)
			}
			var src bytes.Reader
			r := rpcReader{r: &src}
			out := make([]byte, size)
			b.SetBytes(int64(size))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				src.Reset(wire.Bytes())
				r.left = 0
				n, e := io.ReadFull(&r, out)
				if e != nil || n != size {
					b.Fatal(n, e)
				}
			}
		})
	}
}

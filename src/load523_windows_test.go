package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestLoad523(t *testing.T) {
	if os.Getenv("LOAD523") != "1" {
		t.Skip("opt in")
	}
	if os.Getenv("PRESSURE523") == "1" {
		old := scratchLimit.Swap(6764 << 10)
		pressure := constrained.Swap(true)
		defer scratchLimit.Store(old)
		defer constrained.Store(pressure)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	k := filepath.Join(root, "keys")
	if e := initKeys([]string{"--dir", k}); e != nil {
		t.Fatal(e)
	}
	b, e := freshSplit()
	if e != nil {
		t.Fatal(e)
	}
	addr := func(n int) string { return "127.0.0.1:" + strconv.Itoa(n) }
	target, e := net.Listen("tcp4", addr(0))
	if e != nil {
		t.Fatal(e)
	}
	defer target.Close()
	dest := target.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, e := target.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	p := pair{IP: "127.0.0.1", Base: b, Pin: readText(filepath.Join(k, "pin.txt")), Token: readText(filepath.Join(k, "token")), Until: time.Now().Unix() + 160}
	input := b + 5
	g := groupConfig{Ports: []int{input}}
	for i := 2; i <= 3; i++ {
		bad, e := net.Listen("tcp4", addr(b+i))
		if e != nil {
			t.Fatal(e)
		}
		defer bad.Close()
		go func() {
			for {
				c, e := bad.Accept()
				if e != nil {
					return
				}
				c.Close()
			}
		}()
		g.Entries = append(g.Entries, startData{Mode: "tcp", Args: []string{"direct-client", "--dir", k, "--connect", addr(b + i), "--ports", strconv.Itoa(input), "--warm", "0", "--control", "internal"}})
	}
	g.Entries = append(g.Entries, startData{Mode: "tcp", Args: []string{"portal", "--link", addr(p.port("tcp", true)), "--ports", fmt.Sprintf("%d:%d", input, dest), "--dir", k, "--control", "internal"}})
	if e := persist(filepath.Join(root, "routes.json"), g); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- groupEntry(ctx, root) }()
	select {
	case e := <-done:
		t.Fatal(e)
	case <-time.After(200 * time.Millisecond):
	}
	l, e := p.runReverse(ctx, selection{Mode: "tcp", Reverse: true, Pin: p.Pin, Peer: "127.0.0.1", Session: p.Token, Ports: []int{dest}}, root, "127.0.0.1")
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()

	const total = 256
	type result struct {
		lat time.Duration
		err error
	}
	out := make(chan result, total)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	cpu := loadCPU()
	start := time.Now()
	for i := range total {
		if i%8 == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		go func() {
			now := time.Now()
			c, e := net.DialTimeout("tcp4", addr(input), 3*time.Second)
			if e != nil {
				out <- result{0, e}
				return
			}
			defer c.Close()
			c.SetDeadline(now.Add(15 * time.Second))
			n := 512
			loops := 16
			if i%4 == 0 {
				n = 32768
				loops = 128
			}
			data := bytes.Repeat([]byte{byte(i)}, n)
			got := make([]byte, n)
			var first time.Duration
			for j := 0; j < loops; j++ {
				if _, e = c.Write(data); e == nil {
					_, e = io.ReadFull(c, got)
				}
				if e != nil || !bytes.Equal(got, data) {
					out <- result{0, fmt.Errorf("echo failed %v", e)}
					return
				}
				if j == 0 {
					first = time.Since(now)
				}
			}
			out <- result{first, nil}
		}()
	}
	var lat []time.Duration
	for range total {
		x := <-out
		if x.err != nil {
			t.Error(x.err)
		} else {
			lat = append(lat, x.lat)
		}
	}
	elapsed := time.Since(start)
	seconds := loadCPU() - cpu
	runtime.ReadMemStats(&after)
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	if len(lat) == total {
		t.Logf("LOAD523 cpu=%.3f elapsed=%.3f Mbps=%.1f p95ms=%.2f allocMiB=%.2f GC=%d", seconds, elapsed.Seconds(), 257.5*8*1.048576/elapsed.Seconds(), float64(lat[243])/1e6, float64(after.TotalAlloc-before.TotalAlloc)/1048576, after.NumGC-before.NumGC)
	}
}
func loadCPU() float64 {
	h, _ := syscall.GetCurrentProcess()
	var a, b, k, u syscall.Filetime
	if e := syscall.GetProcessTimes(h, &a, &b, &k, &u); e != nil {
		panic(e)
	}
	return float64((uint64(k.HighDateTime)+uint64(u.HighDateTime))<<32+uint64(k.LowDateTime)+uint64(u.LowDateTime)) * 1e-7
}

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func pinLab(n uintptr) {
	h, _ := syscall.GetCurrentProcess()
	v, _, e := syscall.NewLazyDLL("kernel32.dll").NewProc("SetProcessAffinityMask").Call(uintptr(h), n)
	if v == 0 {
		panic(e)
	}
}
func TestIranSide(t *testing.T) {
	if os.Getenv("LABDIR") == "" {
		t.Skip()
	}
	pinLab(5)
	runtime.GOMAXPROCS(2)
	resources454()
	debug.SetMemoryLimit(256 << 20)
	r := os.Getenv("LABDIR")
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() { io.Copy(io.Discard, os.Stdin); stop() }()
	if e := groupEntry(ctx, r); e != nil && ctx.Err() == nil {
		t.Fatal(e)
	}
}
func cost(hs []syscall.Handle) (float64, float64) {
	var sum, rss uint64
	mem := syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	for _, h := range hs {
		var a, b, k, u syscall.Filetime
		if e := syscall.GetProcessTimes(h, &a, &b, &k, &u); e != nil {
			panic(e)
		}
		sum += (uint64(k.HighDateTime)+uint64(u.HighDateTime))<<32 + uint64(k.LowDateTime) + uint64(u.LowDateTime)
		var arr [12]uintptr
		arr[0] = unsafe.Sizeof(arr)
		mem.Call(uintptr(h), uintptr(unsafe.Pointer(&arr)), arr[0])
		rss += uint64(arr[2])
	}
	return float64(sum) * 1e-7, float64(rss) / 1048576
}
func TestServerLab(t *testing.T) {
	pinLab(250)
	runtime.GOMAXPROCS(6)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log.SetOutput(io.Discard)
	root, e := os.MkdirTemp(".", "lab-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(root)
	const N = 12
	const M = 160
	var handles []syscall.Handle
	ports := make([]string, N)
	addr := func(n int) string { return fmt.Sprint("127.0.0.1:", n) }
	reserve := func() int {
		l, e := net.Listen("tcp4", addr(0))
		if e != nil {
			panic(e)
		}
		defer l.Close()
		return l.Addr().(*net.TCPAddr).Port
	}
	var peers []func()
	for i := range N {
		r := filepath.Join(root, strconv.Itoa(i))
		os.Mkdir(r, 0700)
		k := filepath.Join(r, "keys")
		if e := initKeys([]string{"--dir", k}); e != nil {
			t.Fatal(e)
		}
		dst, e := net.Listen("tcp4", addr(0))
		if e != nil {
			t.Fatal(e)
		}
		defer dst.Close()
		dest := dst.Addr().(*net.TCPAddr).Port
		go func() {
			for {
				c, e := dst.Accept()
				if e != nil {
					return
				}
				go func() { defer c.Close(); io.Copy(c, c) }()
			}
		}()
		input := reserve()
		ports[i] = addr(input)
		port := reserve()
		p := pair{IP: "127.0.0.1", Base: port - 1, Pin: readText(filepath.Join(k, "pin.txt")), Token: readText(filepath.Join(k, "token")), Until: time.Now().Unix() + 300}
		mapping := fmt.Sprintf("%d:%d", input, dest)
		rev := startData{Mode: "tcp", Args: []string{"portal", "--link", addr(port), "--ports", mapping, "--dir", k, "--control", "internal"}}
		dp := reserve()
		dr := startData{Mode: "tcp", Args: []string{"direct-client", "--dir", k, "--connect", addr(dp), "--ports", strconv.Itoa(dest), "--listen-map", mapping, "--control", "internal"}}
		g := groupConfig{Ports: []int{input}, Entries: []startData{dr, rev}}
		if i%2 == 1 {
			g.Entries = []startData{rev, dr}
		}
		if e := persist(filepath.Join(r, "routes.json"), g); e != nil {
			t.Fatal(e)
		}
		ready := make(chan struct{})
		go func() {
			if e := servePrepared(ctx, []string{"--dir", k, "--link", addr(dp), "--ports", strconv.Itoa(dest)}, ready); e != nil && ctx.Err() == nil {
				fmt.Println("peer error", e)
			}
		}()
		select {
		case <-ready:
		case <-time.After(2 * time.Second):
			t.Fatal("server error")
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestIranSide$", "-test.timeout=150s")
		cmd.Env = append(os.Environ(), "LABDIR="+r)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		stdin, _ := cmd.StdinPipe()
		if e := cmd.Start(); e != nil {
			t.Fatal(e)
		}
		defer func() { stdin.Close(); cmd.Wait() }()
		h, e := syscall.OpenProcess(0x410, false, uint32(cmd.Process.Pid))
		if e != nil {
			t.Fatal(e)
		}
		handles = append(handles, h)
		defer syscall.CloseHandle(h)
		peers = append(peers, func() {
			_, e := p.runReverse(ctx, selection{Mode: "tcp", Reverse: true, Pin: p.Pin, Peer: "127.0.0.1", Session: p.Token, Ports: []int{dest}}, r, "127.0.0.1")
			if e != nil {
				t.Fatal(e)
			}
		})
	}
	time.Sleep(500 * time.Millisecond)
	for _, f := range peers {
		f()
	}
	time.Sleep(time.Second)
	var wg sync.WaitGroup
	cs := make([]net.Conn, N*M)
	defer func() {
		for _, c := range cs {
			if c != nil {
				c.Close()
			}
		}
	}()
	errch := make(chan error, len(cs))
	t0 := time.Now()
	cpu0, _ := cost(handles)
	for i := range cs {
		if i%12 == 0 {
			time.Sleep(14 * time.Millisecond)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, e := net.DialTimeout("tcp4", ports[i%N], 3*time.Second)
			if e != nil {
				errch <- e
				return
			}
			cs[i] = c
			c.(*net.TCPConn).SetLinger(0)
			c.SetDeadline(time.Now().Add(14 * time.Second))
			buf := []byte{byte(i)}
			if _, e = c.Write(buf); e == nil {
				_, e = io.ReadFull(c, buf)
			}
			if e != nil || buf[0] != byte(i) {
				errch <- fmt.Errorf("setup %v", e)
			}
		}()
	}
	wg.Wait()
	cpu1, rss := cost(handles)
	fmt.Printf("SETUP count=%d errors=%d wall=%.2f cpu=%.3f rss=%.1f\n", len(cs), len(errch), time.Since(t0).Seconds(), cpu1-cpu0, rss)
	if len(errch) > 0 {
		t.Fatal(<-errch)
	}
	for trial := 0; trial < 6; trial++ {
		time.Sleep(350 * time.Millisecond)
		paced := true
		lat := make([]time.Duration, len(cs))
		start := make(chan struct{})
		var begin time.Time
		var size int
		for i, c := range cs {
			bulk := (i/N)%10 == 0
			n, loops := 512, 8
			if bulk {
				n = 32768
				loops = 48
			}
			if paced {
				n = 512
				loops = 10
				if bulk {
					n = []int{32768, 4096, 1024, 1024, 4096, 32768}[trial]
					loops = 327680 / n
				}
			}
			size += n * loops
			wg.Add(1)
			go func() {
				defer wg.Done()
				data := bytes.Repeat([]byte{byte(i)}, n)
				got := make([]byte, n)
				<-start
				c.SetDeadline(begin.Add(30 * time.Second))
				for j := 0; j < loops; j++ {
					if paced {
						interval := 5 * time.Second / time.Duration(loops)
						time.Sleep(time.Until(begin.Add(time.Duration(j)*interval + time.Duration((i*73)%250)*interval/250)))
					}
					now := time.Now()
					_, e := c.Write(data)
					if e == nil {
						_, e = io.ReadFull(c, got)
					}
					if e != nil || !bytes.Equal(got, data) {
						errch <- fmt.Errorf("traffic %v", e)
						return
					}
					if !bulk && j == 2 {
						lat[i] = time.Since(now)
					}
				}
			}()
		}
		prev, _ := cost(handles)
		begin = time.Now()
		close(start)
		wg.Wait()
		dur := time.Since(begin).Seconds()
		after, mem := cost(handles)
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		fmt.Printf("RESULT trial=%d paced=%t Mbps=%.2f cpuSec=%.3f cpuPct=%.2f p95ms=%.3f rss=%.1f errors=%d\n", trial, paced, float64(size)*8e-6/dur, after-prev, (after-prev)*100/dur, float64(lat[len(lat)-1-1728/20])/1e6, mem, len(errch))
		if len(errch) > 0 {
			t.Fatal(<-errch)
		}
	}
}

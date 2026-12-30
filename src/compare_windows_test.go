package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

type zeroSource struct{}

func (zeroSource) Read(p []byte) (int, error) { return len(p), nil }

func TestHTTP4532Load(t *testing.T) {
	mode := os.Getenv("RV_MODE")
	if mode == "" {
		t.Skip("set RV_MODE and RV_DIR")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	const dataSize = 16 << 20
	const streams = 32
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(35 * time.Second))
				var cmd [1]byte
				if _, e := io.ReadFull(c, cmd[:]); e != nil {
					return
				}
				switch cmd[0] {
				case 'M':
					var req [1]byte
					for {
						if _, e := io.CopyN(c, zeroSource{}, 256<<10); e != nil {
							return
						}
						if _, e := io.ReadFull(c, req[:]); e != nil {
							return
						}
					}
				case 'B':
					serveSample(c, mode)
				case 'D':
					io.CopyN(c, zeroSource{}, dataSize)
				case 'U':
					if _, e := io.CopyN(io.Discard, c, dataSize); e != nil {
						return
					}
					c.Write([]byte("K"))
				case 'p':
					io.CopyN(c, zeroSource{}, 1024)
				}
			}()
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	keys := filepath.Join(t.TempDir(), "keys")
	if err := initKeys([]string{"--dir", keys}); err != nil {
		t.Fatal(err)
	}
	base, err := freshBase()
	if err != nil {
		t.Fatal(err)
	}
	link := fmt.Sprintf("127.0.0.1:%d", base+1)
	port := strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	in := "127.0.0.2:" + port
	server, client := portal, bridge
	sa := []string{"--dir", keys, "--ports", port, "--link", link, "--transport", mode}
	ca := []string{"--dir", keys, "--ports", port, "--connect", link, "--transport", mode}
	if os.Getenv("RV_DIR") == "direct" {
		server, client = serveDirect, dialDirect
		ca = append(ca, "--bind", "127.0.0.2")
	} else {
		sa = append(sa, "--bind", "127.0.0.2")
	}
	errs := make(chan error, 64)
	serverCmd, clientCmd := "portal", "bridge"
	if os.Getenv("RV_DIR") == "direct" {
		serverCmd, clientCmd = "direct-server", "direct-client"
	}
	run := func(side, subcommand string, fn func(context.Context, []string) error, args []string) {
		go func() {
			if os.Getenv("RV_PEER_SIDE") != side {
				errs <- fn(ctx, args)
				return
			}
			cmd := exec.CommandContext(ctx, os.Getenv("RV_PEER_BIN"), append([]string{subcommand}, args...)...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			errs <- cmd.Run()
		}()
	}
	run("listener", serverCmd, server, sa)
	time.Sleep(150 * time.Millisecond)
	run("dialer", clientCmd, client, ca)
	transact := func(cmd byte) error {
		c, e := net.DialTimeout("tcp4", in, 4*time.Second)
		if e != nil {
			return e
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(30 * time.Second))
		if _, e = c.Write([]byte{cmd}); e != nil {
			return e
		}
		switch cmd {
		case 'D':
			_, e = io.CopyN(io.Discard, c, dataSize)
		case 'U':
			if _, e = io.CopyN(c, zeroSource{}, dataSize); e == nil {
				var ack [1]byte
				_, e = io.ReadFull(c, ack[:])
				if e == nil && ack[0] != 'K' {
					return fmt.Errorf("incorrect ack")
				}
			}
		case 'p':
			_, e = io.CopyN(io.Discard, c, 1024)
		}
		return e
	}
	time.Sleep(850 * time.Millisecond)
	if err := transact('p'); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("BENCH_FULL") == "1" {
		r, e := parallelCapacity(sample{}, 72, func() (net.Conn, error) {
			c, e := net.DialTimeout("tcp4", in, 4*time.Second)
			if e != nil {
				return nil, e
			}
			c.SetDeadline(time.Now().Add(25 * time.Second))
			if e = putByte(c, 'B'); e != nil {
				c.Close()
				return nil, e
			}
			return c, nil
		})
		if e != nil {
			t.Fatal(e)
		}
		fmt.Printf("CAPACITY %s %s down=%.2f up=%.2f\n", os.Getenv("RV_DIR"), mode, r.Down, r.Up)
		return
	}
	if os.Getenv("RAM_LOAD") == "1" {
		const count = 128
		cs := make([]net.Conn, count)
		for i := range cs {
			c, e := net.DialTimeout("tcp4", in, 4*time.Second)
			if e != nil {
				t.Fatal(e)
			}
			cs[i] = c
			defer c.Close()
			c.SetDeadline(time.Now().Add(25 * time.Second))
		}
		start := time.Now()
		cpu := loadCPU()
		for round := 0; round < 6; round++ {
			var wg sync.WaitGroup
			for _, c := range cs {
				wg.Go(func() {
					if _, e := c.Write([]byte("M")); e != nil {
						t.Error(e)
						return
					}
					if _, e := io.CopyN(io.Discard, c, 256<<10); e != nil {
						t.Error(e)
					}
				})
			}
			wg.Wait()
			if t.Failed() {
				return
			}
		}
		dur := time.Since(start)
		cpu = loadCPU() - cpu
		time.Sleep(250 * time.Millisecond)
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		fmt.Printf("RAMLOAD %s rate=%.2f cpu=%.3f heap=%.2f rss=%.2f scratch=%.2f\n", mode, 192*8*1.048576/dur.Seconds(), cpu, float64(m.HeapAlloc)/1048576, rss(), float64(largeInUse.Load())/1048576)
		return
	}
	cpu0 := loadCPU()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	peaks := make(chan uint64, 1)
	stop := make(chan struct{})
	go func() {
		s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		peak := before.HeapAlloc
		for {
			select {
			case <-tick.C:
				metrics.Read(s)
				peak = max(peak, s[0].Value.Uint64())
			case <-stop:
				peaks <- peak
				return
			}
		}
	}()
	start := time.Now()
	var bulk, probe sync.WaitGroup
	bulk.Add(streams)
	for i := 0; i < streams; i++ {
		go func() {
			defer bulk.Done()
			cmd := byte('D')
			if i%2 == 1 {
				cmd = 'U'
			}
			if e := transact(cmd); e != nil {
				errs <- e
			}
		}()
	}
	lat := make([]time.Duration, 40)
	for w := 0; w < 4; w++ {
		probe.Go(func() {
			for n := 0; n < 10; n++ {
				t0 := time.Now()
				if e := transact('p'); e != nil {
					errs <- e
				}
				lat[w*10+n] = time.Since(t0)
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
	bulk.Wait()
	elapsed := time.Since(start)
	probe.Wait()
	close(stop)
	peak := <-peaks
	cpu := loadCPU() - cpu0
	runtime.ReadMemStats(&after)
	select {
	case e := <-errs:
		t.Fatal(e)
	default:
	}
	slices.Sort(lat)
	fmt.Printf("MEASURE %s %s rate=%.2f latency=%.2f cpu=%.3f heap=%.2f rss=%.2f alloc=%.2f\n", os.Getenv("RV_DIR"), mode, float64(dataSize*streams*8)/elapsed.Seconds()/1e6, float64(lat[37])/float64(time.Millisecond), cpu, float64(peak)/(1<<20), rss(), float64(after.TotalAlloc-before.TotalAlloc)/(1<<20))
}

func rss() float64 {
	h, _ := syscall.GetCurrentProcess()
	var mem struct {
		Size, Faults uint32
		Peak         uintptr
		Rest         [9]uintptr
	}
	mem.Size = uint32(unsafe.Sizeof(mem))
	ok, _, _ := syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo").Call(uintptr(h), uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size))
	if ok == 0 {
		panic("memory")
	}
	return float64(mem.Peak) / 1048576
}

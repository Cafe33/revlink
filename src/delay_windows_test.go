package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestDelay84(t *testing.T) {
	if os.Getenv("REVLINK_LOCAL_BENCH") != "1" {
		t.Skip("optional loopback benchmark")
	}
	if r, _, err := syscall.NewLazyDLL("kernel32.dll").NewProc("SetProcessAffinityMask").Call(^uintptr(0), 5); r == 0 {
		t.Fatal(err)
	}
	for _, mode := range []string{"http", "https", "tcp", "wss"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dir := t.TempDir() + "/keys"
			if err := initKeys([]string{"--dir", dir}); err != nil {
				t.Fatal(err)
			}
			b, e := net.Listen("tcp4", "127.0.0.1:0")
			if e != nil {
				t.Fatal(e)
			}
			defer b.Close()
			port := strconv.Itoa(b.Addr().(*net.TCPAddr).Port)
			base, e := freshBase()
			if e != nil {
				t.Fatal(e)
			}
			addr := fmt.Sprintf("127.0.0.1:%d", base+1)
			args := []string{"--dir", dir, "--ports", port, "--transport", mode}
			done := make(chan error, 2)
			go func() { done <- serveDirect(ctx, append(args, "--link", addr)) }()
			time.Sleep(90 * time.Millisecond)
			proxy := delayProxy(t, addr)
			go func() {
				done <- dialDirect(ctx, append(args, "--connect", proxy, "--bind", "127.0.0.2", "--warm", "0"))
			}()
			time.Sleep(120 * time.Millisecond)
			var total, failed atomic.Int64
			startCh := make(chan struct{})
			var x, y net.Conn
			for i := 0; i < 32; i++ {
				c, e := net.DialTimeout("tcp4", "127.0.0.2:"+port, time.Second)
				if e != nil {
					t.Fatal(e)
				}
				defer c.Close()
				b.(*net.TCPListener).SetDeadline(time.Now().Add(4 * time.Second))
				c.Write([]byte{1})
				d, e := b.Accept()
				if e != nil {
					t.Fatal(e)
				}
				defer d.Close()
				if i == 0 {
					x, y = c, d
				}
				d.SetReadDeadline(time.Now().Add(3 * time.Second))
				if _, e = io.ReadFull(d, make([]byte, 1)); e != nil {
					t.Fatal(e)
				}
				d.SetReadDeadline(time.Time{})
				if os.Getenv("REVLINK_UPLOAD") == "1" {
					c, d = d, c
				}
				go func() {
					p := make([]byte, 65536)
					<-startCh
					for {
						if _, e := d.Write(p); e != nil {
							return
						}
					}
				}()
				go func() {
					p := make([]byte, 65536)
					for {
						<-startCh
						n, e := c.Read(p)
						total.Add(int64(n))
						if e != nil {
							failed.Add(1)
							return
						}
					}
				}()
			}
			y.SetDeadline(time.Now().Add(5 * time.Second))
			x.SetDeadline(time.Now().Add(5 * time.Second))
			p := []byte{2}
			a := time.Now()
			for j := 0; j < 5; j++ {
				x.Write(p)
				if _, err := io.ReadFull(y, p); err != nil {
					t.Fatal(err)
				}
				y.Write(p)
				if _, err := io.ReadFull(x, p); err != nil {
					t.Fatal(err)
				}
			}
			t.Logf("RTT %s %.2f", mode, time.Since(a).Seconds()*200)
			x.SetDeadline(time.Time{})
			y.SetDeadline(time.Time{})
			cpu := loadCPU()
			last := time.Now()
			close(startCh)
			for i := 1; i <= 15; i++ {
				time.Sleep(time.Second)
				n := total.Swap(0)
				dt := time.Since(last).Seconds()
				last = time.Now()
				u := loadCPU()
				t.Logf("RATE %s %d %.1f %.2f %d", mode, i, float64(n)*8e-6/dt, (u-cpu)*50/dt, failed.Load())
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				t.Logf("HEAP %.2f", float64(m.HeapAlloc)/1048576)
				cpu = u
			}
			if failed.Load() > 0 {
				t.Error("early close")
			}
		})
	}
}

func delayProxy(t *testing.T, addr string) string {
	l, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { l.Close() })
	type block struct {
		p   []byte
		due time.Time
	}
	pool := sync.Pool{New: func() any { return make([]byte, 32768) }}
	pipe := func(a, b net.Conn) {
		q := make(chan block, 128)
		stop := make(chan struct{})
		go func() {
			defer close(q)
			for {
				p := pool.Get().([]byte)
				n, e := a.Read(p)
				if e != nil {
					return
				}
				select {
				case q <- block{p[:n], time.Now().Add(42 * time.Millisecond)}:
				case <-stop:
					return
				}
			}
		}()
		defer close(stop)
		defer a.Close()
		defer b.Close()
		for v := range q {
			time.Sleep(time.Until(v.due))
			if _, e := b.Write(v.p); e != nil {
				return
			}
			pool.Put(v.p[:cap(v.p)])
		}
	}
	go func() {
		for {
			a, e := l.Accept()
			if e != nil {
				return
			}
			b, e := net.Dial("tcp4", addr)
			if e != nil {
				a.Close()
				continue
			}
			go pipe(a, b)
			go pipe(b, a)
		}
	}()
	return l.Addr().String()
}

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestSteady(t *testing.T) {
	if os.Getenv("REVLINK_LOCAL_BENCH") != "1" {
		t.Skip("optional loopback benchmark")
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
			go func() { done <- dialDirect(ctx, append(args, "--connect", addr, "--bind", "127.0.0.2", "--warm", "0")) }()
			time.Sleep(120 * time.Millisecond)
			var total, failed atomic.Int64
			startCh := make(chan struct{})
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
				d.SetReadDeadline(time.Now().Add(3 * time.Second))
				if _, e = io.ReadFull(d, make([]byte, 1)); e != nil {
					t.Fatal(e)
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
						n, e := c.Read(p)
						total.Add(int64(n))
						if e != nil {
							failed.Add(1)
							return
						}
					}
				}()
			}
			cpu := loadCPU()
			last := time.Now()
			close(startCh)
			for i := 1; i <= 35; i++ {
				time.Sleep(time.Second)
				n := total.Swap(0)
				dt := time.Since(last).Seconds()
				last = time.Now()
				u := loadCPU()
				t.Logf("RATE %s %d %.1f %.2f %d", mode, i, float64(n)*8e-6/dt, (u-cpu)*50/dt, failed.Load())
				cpu = u
			}
			if failed.Load() > 0 {
				t.Error("early close")
			}
		})
	}
}

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestDirectPayload(t *testing.T) {
	if os.Getenv("REVLINK_LOCAL_BENCH") != "1" {
		t.Skip("optional loopback benchmark")
	}
	for _, mode := range []string{"tcp", "wss", "https", "grpc"} {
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
			c, e := net.DialTimeout("tcp4", "127.0.0.2:"+port, time.Second)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			b.(*net.TCPListener).SetDeadline(time.Now().Add(5 * time.Second))
			d, e := b.Accept()
			if e != nil {
				t.Fatal(e)
			}
			defer d.Close()
			c.SetDeadline(time.Now().Add(25 * time.Second))
			d.SetDeadline(time.Now().Add(25 * time.Second))
			block := make([]byte, 128<<10)
			for _, src := range []net.Conn{c, d} {
				dst := c
				side := "down"
				if src == c {
					dst = d
					side = "up"
				}
				const size = 64 << 20
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				start := time.Now()
				ch := make(chan error, 1)
				go func() {
					for range size / len(block) {
						if _, e := src.Write(block); e != nil {
							ch <- e
							return
						}
					}
					ch <- nil
				}()
				if _, e := io.CopyN(io.Discard, dst, size); e != nil {
					t.Fatal(e)
				}
				if e := <-ch; e != nil {
					t.Fatal(e)
				}
				dur := time.Since(start)
				runtime.ReadMemStats(&after)
				t.Logf("PAYLOAD %s %s %.1f Mbps %.1f MiB allocated", mode, side, size*8/1e6/dur.Seconds(), float64(after.TotalAlloc-before.TotalAlloc)/(1<<20))
			}
			c.Close()
			d.Close()
			cancel()
			<-done
			<-done
		})
	}
}

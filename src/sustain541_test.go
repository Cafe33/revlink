package main

import (
	"context"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestSustain541(t *testing.T) {
	if os.Getenv("REVLINK_SUSTAIN") != "1" {
		t.Skip()
	}
	ctx, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	var bytes atomic.Int64
	for range 32 {
		a, b := net.Pipe()
		c, d := net.Pipe()
		defer b.Close()
		defer d.Close()
		go relay(ctx, a, c, 5*time.Second, nil, nil)
		go func() {
			p := make([]byte, 65536)
			for {
				if _, e := b.Write(p); e != nil {
					return
				}
			}
		}()
		go func() {
			p := make([]byte, 65536)
			for {
				if _, e := io.ReadFull(d, p); e != nil {
					return
				}
				bytes.Add(65536)
			}
		}()
	}
	prev := time.Now()
	for range 12 {
		time.Sleep(time.Second)
		v := bytes.Swap(0)
		t.Logf("%.0f Mbps", float64(v)*8/time.Since(prev).Seconds()/1e6)
		prev = time.Now()
		if v == 0 {
			t.Fatal("stalled")
		}
	}
}

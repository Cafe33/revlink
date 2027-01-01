package main

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestDomainOnly(t *testing.T) {
	var mu sync.Mutex
	got := map[string]bool{}
	ips := collectEdges(context.Background(), "tunnel.example.org", func(_ context.Context, n, h string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		if n != "ip4" || got[h] {
			t.Error(n, h)
		}
		got[h] = true
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("104.17.111.184"), netip.MustParseAddr("2606:4700::1")}, nil
	}, false)
	if len(got) != 1 || !got["tunnel.example.org"] || !slices.Equal(ips, []string{"104.17.111.184"}) {
		t.Fatal(got, ips)
	}
	if !slices.Equal(prioritize([]string{"a", "b", "c"}, []string{"d", "c", "b"}), []string{"c", "b", "a"}) {
		t.Fatal("rank")
	}
}
func TestEdgeSlowFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	d := linkDialer{edgePort: "443"}
	a, b := net.Pipe()
	defer b.Close()
	done := make(chan struct{})
	c, e := d.fastTCP(ctx, []string{"104.17.111.184", "104.17.110.184"}, func(cx context.Context, n, addr string) (net.Conn, error) {
		if addr == "104.17.111.184:443" {
			<-cx.Done()
			close(done)
			return nil, cx.Err()
		}
		return a, nil
	})
	if e != nil || c != a || d.edgeStart.Load() != 1 {
		t.Fatal(e)
	}
	c.Close()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("loser not cancelled")
	}
}

func TestArvanAlternateDNSFastFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	d := linkDialer{edgePort: "2083"}
	a, b := net.Pipe()
	defer b.Close()
	start := time.Now()
	c, e := d.fastTCP(ctx, []string{"185.143.233.235", "185.143.234.235"}, func(cx context.Context, _, addr string) (net.Conn, error) {
		if addr == "185.143.233.235:2083" {
			<-cx.Done()
			return nil, cx.Err()
		}
		return a, nil
	})
	if e != nil || c != a || d.edgeStart.Load() != 1 || time.Since(start) > 800*time.Millisecond {
		t.Fatal(e, c, d.edgeStart.Load(), time.Since(start))
	}
	c.Close()
}

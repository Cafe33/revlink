package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIranDNS454(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "hi", "https://abc.org", "abc.org:80", "::1", "1.1.1.999"} {
		if _, _, e := iranAddress(context.Background(), s, nil); e == nil {
			t.Fatal(s)
		}
	}
	var d dnsConfirm
	for i, next := range []string{"1.1.1.1", "", "1.1.1.1", "10.0.0.1", "1.1.1.1", "1.1.1.1"} {
		if d.change("2.2.2.2", "3.3.3.3", next) != (i == 5) {
			t.Fatal(i)
		}
	}
	lookup := func(context.Context, string, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("1.1.1.1"), net.ParseIP("1.0.0.1")}, nil
	}
	if _, _, e := iranAddress(context.Background(), "test.example.org", lookup); e == nil {
		t.Fatal("multi A")
	}
}
func TestIranReconnect454(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	root := t.TempDir()
	var calls atomic.Int32
	resolve := func(_ context.Context, network, name string) ([]net.IP, error) {
		if name != "ir.example.org." || network != "ip4" {
			t.Fatal(name)
		}
		ip := "1.1.1.1"
		if calls.Add(1) > 1 {
			ip = "2.2.2.2"
		}
		return []net.IP{net.ParseIP(ip)}, nil
	}
	var seen []string
	e := followIran(ctx, pair{Iran: "1.1.1.1", IP: "3.3.3.3"}, root, "", "IR.example.org", time.Millisecond*10, resolve, func(c context.Context, p pair, a, b string) error {
		seen = append(seen, p.Iran)
		if len(seen) == 2 {
			return nil
		}
		<-c.Done()
		return nil
	})
	data, _ := os.ReadFile(filepath.Join(root, "pair.json"))
	if e != nil || strings.Join(seen, ",") != "1.1.1.1,2.2.2.2" || !strings.Contains(string(data), "2.2.2.2") {
		t.Fatal(e, seen)
	}
}
func TestResourceLimits454(t *testing.T) {
	for _, mb := range []int64{0, 64, 256, 1024, 32768} {
		n, s := limits454(mb*mib, 2)
		if n < 2*mib || n > 32*mib || s > 32 || s < 8 {
			t.Fatal(n, s)
		}
	}
	for mb, want := range map[int64]int64{0: 32, 128: 32, 1024: 128, 4096: 256, 32768: 256} {
		if got := processLimit(mb * mib); got != want*mib {
			t.Fatal(mb, got/mib, want)
		}
	}
}

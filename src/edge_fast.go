package main

import (
	"context"
	"crypto/tls"

	"errors"
	"fmt"
	"net"
	"net/netip"

	"sync"
	"time"
)

var edgeSessions = tls.NewLRUClientSessionCache(32)

type lookupFn func(context.Context, string, string) ([]netip.Addr, error)

func collectEdges(ctx context.Context, host string, lookup lookupFn, verbose bool) []string {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, e := lookup(c, "ip4", host)
	if e != nil {
		if verbose {
			fmt.Println("DNS:", e)
		}
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, a := range ips {
		a = a.Unmap()
		ip := a.String()
		if !a.Is4() || seen[ip] || !cdnAddr(net.JoinHostPort(ip, "443")) {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
		if len(out) == 16 {
			break
		}
	}
	if verbose {
		fmt.Printf("  %s / %d proxied IPv4 addresses\n", host, len(out))
	}
	return out
}
func edgeSources(ctx context.Context, h, _ string) []string {
	return collectEdges(ctx, h, net.DefaultResolver.LookupNetIP, true)
}

type dnsEntry struct {
	sync.Mutex
	list    []string
	until   time.Time
	pending chan struct{}
}

var edgeDNS sync.Map

func liveEdges(ctx context.Context, h string) ([]string, error) {
	v, _ := edgeDNS.LoadOrStore(h, new(dnsEntry))
	cache := v.(*dnsEntry)
	cache.Lock()
	if time.Now().Before(cache.until) {
		list := cache.list
		cache.Unlock()
		return requireEdges(list)
	}
	if cache.pending == nil {
		cache.pending = make(chan struct{})
		go func() {
			list := collectEdges(context.Background(), h, net.DefaultResolver.LookupNetIP, false)
			cache.Lock()
			defer cache.Unlock()
			cache.list = list
			ttl := 60 * time.Second
			if len(list) == 0 {
				ttl = 4 * time.Second
			}
			cache.until = time.Now().Add(ttl)
			close(cache.pending)
			cache.pending = nil
		}()
	}
	done := cache.pending
	cache.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-done:
	}
	cache.Lock()
	list := cache.list
	cache.Unlock()
	return requireEdges(list)
}
func requireEdges(list []string) ([]string, error) {
	if len(list) == 0 {
		return nil, errors.New("hostname does not resolve to a supported CDN IPv4")
	}
	return list, nil
}
func prioritize(list, rank []string) []string {
	out := make([]string, 0, len(list))
	seen := map[string]bool{}
	for _, x := range list {
		seen[x] = true
	}
	for _, v := range [][]string{rank, list} {
		for _, x := range v {
			if seen[x] {
				out = append(out, x)
				delete(seen, x)
			}
		}
	}
	return out
}

type dialEdge func(context.Context, string, string) (net.Conn, error)

func (d *linkDialer) fastTCP(ctx context.Context, ips []string, dial dialEdge) (net.Conn, error) {
	if _, err := requireEdges(ips); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
		idx  int
	}
	results := make(chan result)
	start := int(d.edgeStart.Load()) % len(ips)
	sent, active := 0, 0
	launch := func() {
		idx := (start + sent) % len(ips)
		sent++
		active++
		go func() {
			addr := net.JoinHostPort(ips[idx], d.edgePort)
			var c net.Conn
			var err error
			if !cdnAddr(addr) {
				err = errors.New("invalid edge address")
			} else {
				budget := 1800 * time.Millisecond
				if len(ips) == 1 {
					budget = 4 * time.Second
				}
				child, stop := context.WithTimeout(ctx, budget)
				c, err = dial(child, "tcp4", addr)
				stop()
			}
			select {
			case results <- result{c, err, idx}:
			case <-ctx.Done():
				if c != nil {
					c.Close()
				}
			}
		}()
	}
	launch()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var last error
	for active > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
			if active < 2 && sent < len(ips) {
				launch()
			}
		case r := <-results:
			active--
			if r.err == nil {
				d.edgeStart.Store(uint32(r.idx))
				return r.conn, nil
			}
			last = r.err
			if sent < len(ips) {
				launch()
			}
		}
	}
	return nil, last
}

package main

import (
	"context"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type lookup4 func(context.Context, string, string) ([]net.IP, error)

func iranAddress(ctx context.Context, input string, lookup lookup4) (string, string, error) {
	input = strings.TrimSpace(input)
	if publicIran(input) {
		return input, "", nil
	}
	name, e := domain(input)
	if e != nil || strings.Trim(name, "0123456789.") == "" {
		return "", "", errors.New("use a public IPv4 or hostname without a port, path or scheme")
	}
	d, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, e := lookup(d, "ip4", name+".")
	if e != nil {
		return "", "", e
	}
	current := ""
	for _, v := range ips {
		ip := v.String()
		if v.To4() == nil || !publicIran(ip) || current != "" && current != ip {
			return "", "", errors.New("DNS must point to a single public Iran IPv4 (DNS only)")
		}
		current = ip
	}
	if current == "" {
		return "", "", errors.New("no public A record")
	}
	return current, name, nil
}

type dnsConfirm struct{ candidate string }

func (d *dnsConfirm) change(old, self, next string) bool {
	if !publicIran(next) || next == self || next == old {
		d.candidate = ""
		return false
	}
	if d.candidate == next {
		d.candidate = ""
		return true
	}
	d.candidate = next
	return false
}
func followIran(ctx context.Context, p pair, root, host, name string, interval time.Duration, lookup lookup4, start func(context.Context, pair, string, string) error) error {
	var d dnsConfirm
	resolve := func() string {
		ip, domain, e := iranAddress(ctx, name, lookup)
		if e != nil || domain == "" || ip == p.IP || ip == host {
			return ""
		}
		return ip
	}
	// Refresh immediately at startup. Never widen the firewall on DNS failure.
	if ip := resolve(); ip != "" && ip != p.Iran {
		if ip == resolve() {
			p.Iran = ip
			if e := persist(filepath.Join(root, "pair.json"), p); e != nil {
				return e
			}
		}
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for ctx.Err() == nil {
		child, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func(pairing pair) { done <- start(child, pairing, root, host) }(p)
		changed := false
		for !changed {
			select {
			case <-ctx.Done():
				stop()
				<-done
				return nil
			case e := <-done:
				stop()
				return e
			case <-tick.C:
				next := resolve()
				if !d.change(p.Iran, p.IP, next) {
					continue
				}
				updated := p
				updated.Iran = next
				if e := persist(filepath.Join(root, "pair.json"), updated); e != nil {
					log.Print("DNS state update failed: ", e)
					continue
				}
				log.Printf("Iran DNS %s changed %s -> %s; refreshing this tunnel", name, p.Iran, next)
				stop()
				<-done
				p = updated
				changed = true
			}
		}
		stop()
	}
	return nil
}
func startIranAgent(ctx context.Context, p pair, root, host string) error {
	raw, e := os.ReadFile(filepath.Join(root, "iran-host"))
	if os.IsNotExist(e) {
		return runAgent(ctx, p, root, host)
	}
	if e != nil {
		return e
	}
	name, e := domain(string(raw))
	if e != nil || !p.Split {
		return errors.New("bad iran-host configuration")
	}
	return followIran(ctx, p, root, host, name, 30*time.Second, net.DefaultResolver.LookupIP, runAgent)
}

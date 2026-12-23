package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"
)

func tlsProbe(ctx context.Context, addr string, cfg *tls.Config) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	t := time.Now()
	d := tls.Dialer{Config: cfg}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	if len(cfg.EncryptedClientHelloConfigList) > 0 && !c.(*tls.Conn).ConnectionState().ECHAccepted {
		return 0, errors.New("ECH not accepted")
	}
	return float64(time.Since(t).Microseconds()) / 1000, nil
}
func tlsRank(ctx context.Context, ips []string, cfg *tls.Config, probe func(context.Context, string, *tls.Config) (float64, error), ports ...string) []edgeScore {
	port := "443"
	if len(ports) > 0 {
		port = ports[0]
	}
	scores := make([]edgeScore, len(ips))
	faults := make([]error, len(ips))
	var wg sync.WaitGroup
	for k := range min(4, len(ips)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := k; j < len(ips) && ctx.Err() == nil; j += 4 {
				ip := ips[j]
				addr := net.JoinHostPort(ip, port)
				if !edgeAddr(addr) {
					continue
				}
				var times []float64
				for range 3 {
					if ctx.Err() != nil {
						return
					}
					ms, err := probe(ctx, addr, cfg)
					if err != nil {
						faults[j] = err
						continue
					}
					times = append(times, ms)
				}
				sort.Float64s(times)
				s := edgeScore{ip: ip, good: len(times)}
				if len(times) > 0 {
					s.median = (times[(len(times)-1)/2] + times[len(times)/2]) / 2
					s.jitter = times[len(times)-1] - times[0]
				}
				scores[j] = s
			}
		}()
	}
	wg.Wait()
	orderEdges(scores)
	fmt.Println("  IP                                       OK    TCP+TLS ms    range ms")
	var best []edgeScore
	for _, s := range scores {
		if s.ip == "" {
			continue
		}
		if s.good >= 2 {
			best = append(best, s)
			fmt.Printf("  %-39s %d/3   %9.1f   %9.1f\n", s.ip, s.good, s.median, s.jitter)
		} else {
			for i, ip := range ips {
				if ip == s.ip {
					fmt.Printf("  %-39s %d/3   FAIL  %v\n", ip, s.good, faults[i])
					break
				}
			}
		}
	}
	if len(best) > 0 {
		fmt.Println("  Best TLS candidate:", best[0].ip)
	}
	return best
}
func independent(ctx context.Context, host string, ech, compare bool) error {
	h, e := domain(host)
	if e != nil || net.ParseIP(h) != nil {
		return errors.New("enter a DNS hostname only")
	}
	fmt.Println("  DNS sources / verified TLS to", h, "on 443 / no changes")
	ips := edgeSources(ctx, h, "443")
	if len(ips) == 0 {
		return errors.New("no Cloudflare addresses returned")
	}
	cfg := &tls.Config{ServerName: h, MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}}
	ok := false
	if !ech || compare {
		fmt.Println("  TLS 1.3 / ECH OFF")
		ok = len(tlsRank(ctx, ips, cfg, tlsProbe)) > 0
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if ech || compare {
		fmt.Println("  TLS 1.3 / ECH required")
		list, err := edgeECH(ctx, h)
		if err != nil {
			if ok && compare {
				fmt.Println("  ECH unavailable:", err)
				return nil
			}
			return err
		}
		secure := cfg.Clone()
		secure.EncryptedClientHelloConfigList = list
		ok = len(tlsRank(ctx, ips, secure, tlsProbe)) > 0 || ok
	}
	if !ok {
		return errors.New("no verified TLS candidate passed twice")
	}
	return ctx.Err()
}

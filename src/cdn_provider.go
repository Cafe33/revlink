package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"
)

// Only disable gRPC when all supported DNS IPv4 answers are Arvan,
// never when the provider is Cloudflare, mixed, unknown, or DNS failed.
func isArvanAddresses(ips []string) bool {
	if len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		a := net.JoinHostPort(ip, "443")
		if !cdnAddr(a) || edgeAddr(a) {
			return false
		}
	}
	return true
}
func isArvanHostname(ctx context.Context, host string) bool {
	if host == "" {
		return false
	}
	ips, err := liveEdges(ctx, host)
	return err == nil && isArvanAddresses(ips)
}
func (p pair) cdnHost(v probe, domainName string) string {
	if v.rev {
		if v.m != v.transport() {
			return p.IranCDN2
		}
		return p.IranCF
	}
	if domainName != "" {
		return domainName
	}
	if p.cloud() {
		return p.IP
	}
	return ""
}
func (p pair) filterArvan(todo []probe, domainName string, isArvan func(string) bool) ([]probe, []string) {
	var result []probe
	var disabled []string
	known := map[string]bool{}
	checked := map[string]bool{}
	reported := map[string]bool{}
	for _, v := range todo {
		if v.transport() == "cf-grpc" {
			host := p.cdnHost(v, domainName)
			if host != "" {
				if !checked[host] {
					known[host] = isArvan(host)
					checked[host] = true
				}
				if known[host] {
					if !reported[host] {
						disabled = append(disabled, host)
						reported[host] = true
					}
					continue
				}
			}
		}
		result = append(result, v)
	}
	return result, disabled
}
func (p pair) cdnProbePlan(ctx context.Context, domainName string) ([]probe, []string) {
	return p.filterArvan(p.probes(domainName), domainName, func(host string) bool { return isArvanHostname(ctx, host) })
}

// Preserve the allowed subset (including any dual-CDN reservations).
// This only changes order of measurement; never short-circuits the benchmark.
func arvanPortOrder(ports []int) []int {
	out := make([]int, 0, len(ports))
	for _, wanted := range []int{2096, 2083, 2087, 2053, 8443, 443} {
		for _, p := range ports {
			if p == wanted {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

// Arvan reverse WSS: run the actual selected benchmark profile directly on
// each eligible port in priority order. Once an authenticated measurement
// has returned useful throughput, stop. Do not scout all six ports and then
// repeat dead ports. A retest only measures its previously selected port.
func testArvanReversePorts(ctx context.Context, ports []int, prior *sample, ticks byte, try func(context.Context, int, byte) (sample, error)) (sample, error) {
	return firstWorkingCDNPort(ctx, ports, 0, "cf-ws", true, prior, ticks, try)
}

func firstWorkingCDNPort(ctx context.Context, ports []int, preferred int, mode string, reverse bool, prior *sample, ticks byte, try func(context.Context, int, byte) (sample, error)) (sample, error) {
	var faults []error
	ordered := arvanPortOrder(ports)
	for i, port := range ordered {
		if preferred != 0 && port == preferred {
			copy(ordered[1:i+1], ordered[:i])
			ordered[0] = preferred
			break
		}
	}
	for _, port := range ordered {
		if !reverse && mode == "cf-grpc" && port != 443 {
			continue
		}
		if ctx.Err() != nil {
			return sample{}, ctx.Err()
		}
		if prior != nil && port != prior.Edge {
			continue
		}
		child, cancel := context.WithTimeout(ctx, 30*time.Second)
		r, err := try(child, port, ticks)
		expired := child.Err()
		cancel()
		if ctx.Err() != nil {
			return sample{}, ctx.Err()
		}
		if err == nil && expired == nil && r.score() > 0 {
			r.Edge, r.Mode, r.Reverse = port, mode, reverse
			return r, nil
		}
		if err == nil {
			err = expired
		}
		if err == nil {
			err = errors.New("no throughput")
		}
		faults = append(faults, fmt.Errorf("%d: %w", port, err))
		if deniedEdge(err) {
			break
		}
	}
	if len(faults) == 0 {
		return sample{}, errors.New("no compatible HTTPS port")
	}
	return sample{}, errors.Join(faults...)
}

// In CDN-only quick selection, gRPC is eligible only if Cloudflare is
// positively identified. DNS failure or mixed answers must not cause an
// Arvan gRPC benchmark. WSS remains available for unknown providers.
func isCloudflareHostname(ctx context.Context, host string) bool {
	if host == "" {
		return false
	}
	ips, err := liveEdges(ctx, host)
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if !edgeAddr(net.JoinHostPort(ip, "443")) {
			return false
		}
	}
	return true
}

func (p pair) fastCDNPlan(todo []probe, domainName string, isCF func(string) bool) []probe {
	var first, ws, grpc []probe
	checked := map[string]bool{}
	known := map[string]bool{}
	for _, v := range todo {
		host := p.cdnHost(v, domainName)
		switch v.transport() {
		case "cf-ws":
			if p.cdnControl.Host != "" && v.rev && host == p.cdnControl.Host {
				first = append(first, v)
			} else {
				ws = append(ws, v)
			}
		case "cf-grpc":
			if !checked[host] {
				known[host] = isCF(host)
				checked[host] = true
			}
			if known[host] {
				grpc = append(grpc, v)
			}
		}
	}
	return append(append(first, ws...), grpc...)
}

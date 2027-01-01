package main

import (
	"context"
	"net"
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

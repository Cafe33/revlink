package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Known alternate Arvan edge, verified with the user's own CDN hostname,
// valid HTTPS, and an actual response from the configured RevLink origin.
// It is only a candidate; public TLS and pinned inner TLS are always checked.
const arvanVerifiedAlternate = "185.143.234.5"
const arvanOtherAlternate = "185.143.233.5"

// Optional operator-supplied provider-approved alternate addresses. Limit
// the list and never enumerate or scan an entire provider address range.
func configuredArvanAlternates() []string {
	b, e := os.ReadFile(filepath.Join(stateRoot, "arvan-edge-ips.txt"))
	if e != nil || len(b) > 4096 {
		return nil
	}
	return strings.Fields(string(b))
}
func withArvanAlternates(dns, extra []string) []string {
	if !isArvanAddresses(dns) {
		return dns
	}
	seen := map[string]bool{}
	for _, ip := range dns {
		seen[ip] = true
	}
	alternate := []string{}
	for _, ip := range append([]string{arvanVerifiedAlternate, arvanOtherAlternate}, extra...) {
		if len(alternate) >= 8 {
			break
		}
		parsed := net.ParseIP(ip)
		if parsed == nil || parsed.To4() == nil {
			continue
		}
		ip = parsed.To4().String()
		if seen[ip] || !isArvanAddresses([]string{ip}) {
			continue
		}
		seen[ip] = true
		alternate = append(alternate, ip)
	}
	if len(alternate) == 0 {
		return dns
	}
	// Start DNS normally. If it stalls, try the known alternate before waiting
	// for every DNS address. Remaining original DNS addresses retain priority
	// over additional configured alternates.
	out := append([]string{}, dns[0], alternate[0])
	out = append(out, dns[1:]...)
	return append(out, alternate[1:]...)
}
func (d *linkDialer) edgeCandidates(ctx context.Context) ([]string, error) {
	// A diagnostic with explicitly selected addresses remains isolated.
	if len(d.pick.IPs) > 0 {
		return requireEdges(d.pick.IPs)
	}
	dns, err := liveEdges(ctx, d.edgeHost)
	if err != nil {
		return nil, err
	}
	if d.mode == "cf-ws" {
		dns = withArvanAlternates(dns, configuredArvanAlternates())
	}
	return requireEdges(prioritize(dns, d.preferred))
}

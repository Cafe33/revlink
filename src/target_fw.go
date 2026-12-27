package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
)

// Auto-authorize only an existing wildcard Xray customer listener.
// Loopback-only services and other programs still require an explicit grant.
func xrayTarget(out string, n int) bool {
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[0] != "LISTEN" {
			continue
		}
		addr := f[3]
		port := ":" + strconv.Itoa(n)
		if addr != "*"+port && addr != "0.0.0.0"+port {
			continue
		}
		if strings.Count(line, "pid=") == 1 && (strings.Contains(line, "(\"xray\",pid=") || strings.Contains(line, "(\"xray-linux-amd6\",pid=") || strings.Contains(line, "(\"xray-linux-arm6\",pid=")) {
			return true
		}
	}
	return false
}
func customerTarget(n int) bool {
	if !validPort(n) || n == 22 {
		return false
	}
	out, e := command("ss", "-H", "-lntp", "sport = :"+strconv.Itoa(n))
	return e == nil && xrayTarget(out, n)
}
func (v *livePorts) trim(ports []int) {
	for n, off := range v.fw {
		if !slices.Contains(ports, n) {
			off()
			delete(v.fw, n)
		}
	}
}
func (v *livePorts) open(ctx context.Context, p pair, n int) error {
	f, ok := ctx.Value(fwKey{}).(firewall)
	if !ok || f.backend == "" || !publicIran(p.Iran) || v.fw[n] != nil {
		return nil
	}
	if v.fw == nil {
		v.fw = map[int]func(){}
	}
	var err error
	off := permitLink(context.WithValue(ctx, targetErrorKey{}, &err), p.Iran, n, "xray-customer", "", false)
	if err != nil {
		return fmt.Errorf("Kharej firewall TCP %d: %w", n, err)
	}
	v.fw[n] = off
	return nil
}

type targetErrorKey struct{}

func restoreTargets(ctx context.Context, p pair, ports []int) func() {
	v, ok := ctx.Value(livePortsKey{}).(*livePorts)
	if !ok {
		return func() {}
	}
	for _, n := range ports {
		if customerTarget(n) {
			if err := v.open(ctx, p, n); err != nil {
				log.Print(err)
			}
		}
	}
	return func() { v.trim(nil) }
}

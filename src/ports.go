package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Frozen wire layout. Never derive IDs from display order.
var portModes = []string{"tcp", "game", "ws", "wss", "http", "https", "h2c", "grpc", "reality", "udp", "bound", "gre", "ipip", "udp-hop"}

const stride = 16

// Compact layout (RV46): one block of five ports per tunnel.
// Base = control TCP, Base+1..Base+3 = route lanes (balancer member 1..3),
// Base+2..Base+4 = UDP-hop. Direct routes listen on Kharej and reverse routes
// on Iran, so both directions reuse the same numbers.
const compactSpan = 5
const compactMaxBase = 65535 - compactSpan + 1

func (p pair) port(m string, rev bool) int {
	if m == "ssh22" {
		return 22
	}
	if m == "control" {
		return p.Base
	}
	if m == "icmp" {
		return 0
	}
	if !p.Split {
		return p.Base + 1
	}
	if p.Compact {
		if m == "udp-hop" {
			return p.Base + 2
		}
		return p.Base + 1 + p.lane
	}
	for i, k := range portModes {
		if m == k {
			n := p.Base + 1 + i
			if rev {
				n += stride
			}
			return n
		}
	}
	return p.Base
}
func (p pair) validSplit() bool {
	limit := 65535 - 2*stride
	if p.Compact {
		limit = compactMaxBase
	}
	return p.Split && publicIran(p.Iran) && goodIP(p.IP) && p.IP != p.Iran && p.Base >= 10000 && p.Base <= limit
}

// freshCompact finds a free block of five TCP+UDP ports.
func freshCompact() (int, error) {
	for range 96 {
		b, e := freshBase()
		if e != nil {
			return 0, e
		}
		if b > compactMaxBase {
			continue
		}
		ok := true
		for i := 0; i < compactSpan; i++ {
			a := ":" + strconv.Itoa(b+i)
			t, e := net.Listen("tcp4", a)
			if e != nil {
				ok = false
				break
			}
			t.Close()
			u, e := net.ListenPacket("udp4", a)
			if e != nil {
				ok = false
				break
			}
			u.Close()
		}
		if ok {
			return b, nil
		}
	}
	return 0, errors.New("no available 5-port tunnel block")
}
func freshSplit() (int, error) {
	for range 96 {
		b, e := freshBase()
		if e != nil {
			return 0, e
		}
		if b > 65535-2*stride {
			continue
		}
		ok := true
		for i := 0; i <= 2*stride; i++ {
			a := ":" + strconv.Itoa(b+i)
			t, e := net.Listen("tcp4", a)
			if e != nil {
				ok = false
				break
			}
			t.Close()
			u, e := net.ListenPacket("udp4", a)
			if e != nil {
				ok = false
				break
			}
			u.Close()
		}
		if ok {
			return b, nil
		}
	}
	return 0, errors.New("no available tunnel ports")
}
func (p pair) portSummary() string {
	if p.Compact {
		return fmt.Sprintf("  Control      %5d\n  Routes       %5d-%d   (TCP+UDP, both directions)\n  UDP-hop      %5d-%d\n  Total        5 ports  %d-%d", p.Base, p.Base+1, p.Base+3, p.Base+2, p.Base+4, p.Base, p.Base+4)
	}
	var out []string
	for _, m := range portModes {
		extra := ""
		if m == "udp-hop" {
			extra = " (+2)"
		}
		out = append(out, fmt.Sprintf("  %-12s %5d     %5d%s", label(m), p.port(m, false), p.port(m, true), extra))
	}
	out = append(out, fmt.Sprintf("  %-12s %5s     %5s", label("icmp"), "-", "-"))
	return strings.Join(out, "\n")
}

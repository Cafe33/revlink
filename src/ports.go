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

func (p pair) port(m string, rev bool) int {
	if m == "icmp" {
		return 0
	}
	if !p.Split {
		return p.Base + 1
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
	return p.Split && publicIran(p.Iran) && goodIP(p.IP) && p.IP != p.Iran && p.Base >= 10000 && p.Base <= 65535-2*stride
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

package main

import (
	"strings"
	"testing"
	"time"
)

func TestCompactLayout(t *testing.T) {
	p := pair{IP: "192.0.2.2", Iran: "198.51.100.1", Base: 30000, Split: true, Compact: true, Pin: strings.Repeat("a", 64), Token: strings.Repeat("a", 43), Until: time.Now().Unix() + 80}
	code := p.encode()
	if !strings.HasPrefix(code, "RV46.") {
		t.Fatal(code)
	}
	q, e := decodePair(code)
	if e != nil || !q.Compact {
		t.Fatal(q, e)
	}
	used := map[int]bool{p.Base: true}
	for i := 0; i < 3; i++ {
		for _, v := range plan(false, "auto") {
			if v.m == "icmp" {
				continue
			}
			n := p.slot(i).port(v.m, v.rev)
			count := 1
			if v.m == "udp-hop" {
				count = 3
			}
			for j := n; j < n+count; j++ {
				if !p.reserved(j) {
					t.Fatal(v, i, j)
				}
				used[j] = true
			}
		}
	}
	if len(used) != compactSpan {
		t.Fatal("ports in use:", len(used))
	}
	if !compactGroupOK([]sample{{Mode: "udp-hop"}, {Mode: "tcp"}}) || compactGroupOK([]sample{{Mode: "udp-hop"}, {Mode: "udp"}}) {
		t.Fatal("group check")
	}
	p.Base = compactMaxBase + 1
	if _, e := decodePair(p.encode()); e == nil {
		t.Fatal("overflow")
	}
}

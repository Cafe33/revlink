package main

import (
	"bufio"
	"strconv"
	"strings"
	"testing"
)

func TestGroupedRouteIDs(t *testing.T) {
	r := []sample{{Mode: "udp", Reverse: true}, {Mode: "cf-ws", Edge: 8443}, {Mode: "wss"}, {Mode: "tcp"}, {Mode: "icmp", Reverse: true}, {Mode: "cf-grpc", Edge: 443}}
	group := []sample{r[0], r[2], r[3]}
	for j, k := range []int{2, 3, 0, 4, 1, 5, 6} {
		m := menuReader{input: bufio.NewScanner(strings.NewReader(strconv.Itoa(j+1) + "\n"))}
		v, ok, e := m.chooseRank(r, group, nil, false)
		if !ok || e != nil {
			t.Fatal(j, e)
		}
		if k == 6 {
			if len(v.Picks) != 3 || v.Picks[0].Mode != "udp" {
				t.Fatal(v)
			}
			continue
		}
		if v.Mode != r[k].Mode || v.Reverse != r[k].Reverse || v.Edge != r[k].Edge || id45(grouped45(r), v) != j+1 {
			t.Fatal(j, v)
		}
	}
	if r[0].Mode != "udp" || r[1].Mode != "cf-ws" {
		t.Fatal("ranking changed")
	}
}

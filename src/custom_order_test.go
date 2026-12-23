package main

import (
	"bufio"
	"strings"
	"testing"
)

func TestCustomOrder(t *testing.T) {
	r := []sample{{Mode: "tcp"}, {Mode: "ws", Reverse: true}, {Mode: "grpc"}, {Mode: "gre"}, {Mode: "ipip"}, {Mode: "cf-grpc", Edge: 443}, {Mode: "cf-ws", Edge: 443}}
	for _, x := range []string{"1", "1,1", "1,2,3,4", "0,3", "8,2", "4,5", "6,7", "2,,3"} {
		if _, e := orderedPicks(r, x); e == nil {
			t.Fatal(x)
		}
	}
	m := menuReader{input: bufio.NewScanner(strings.NewReader("9\n3,1\n2\n۵،۲،۱\n1\n"))}
	s, ok, e := m.chooseRank(r, groupOptions(r), nil, false)
	if e != nil || !ok || len(s.Picks) != 3 || s.Picks[0].Mode != "ws" || !s.Picks[0].Reverse || s.Picks[1].Mode != "grpc" || s.Picks[2].Mode != "tcp" {
		t.Fatal(s, e)
	}
}

package main

import (
	"strings"
	"testing"
)

func TestLiveTable(t *testing.T) {
	a, b, c, d := probe{"tcp", false}, probe{"tcp", true}, probe{"udp", true}, probe{"cf-ws", false}
	list := []probe{a, b, c, d}
	got := map[probe]sample{a: {Mode: "tcp", RTT: 40, Down: 123.4, Up: 321.5}, b: {}}
	s := liveTable(list, got, c, 3, 7, "Reverse / udp")
	for _, text := range []string{"DIRECT", "REVERSE", "123.4", "321.5", "40.0", "unavailable", "testing ...", "CDN WSS", "n/a", "1 passed", "1 failed"} {
		if !strings.Contains(s, text) {
			t.Fatal(s)
		}
	}
	if strings.Count(s, "TCP/TLS") != 1 {
		t.Fatal(s)
	}
	if !strings.Contains(liveTable(list, got, a, 5, 7, "Retest"), "retesting ...") {
		t.Fatal("missing retest")
	}
}

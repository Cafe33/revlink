package main

import (
	"strings"
	"testing"
)

func TestSSH22List(t *testing.T) {
	p := pair{IP: "192.0.2.1", Base: 22000, Compact: true, Split: true}
	todo := p.probes("")
	if !validMode("ssh22") || p.addr("ssh22") != "192.0.2.1:22" || p.addr("ssh32") == "192.0.2.1:22" || !strings.Contains(liveTable(todo, map[probe]sample{}, probe{"ssh22", false}, 1, len(todo), ""), "SSH :22") {
		t.Fatal("SSH row or port missing")
	}
}

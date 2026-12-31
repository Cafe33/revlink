package main

import (
	"bufio"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLayout18(t *testing.T) {
	p := pair{Split: true, Compact: true, Base: 42924, IP: "192.0.2.1", Iran: "198.51.100.2", IranCF: "ir.example.org", FallbackHost: "de.example.org", FallbackPort: 8443, Until: 1798277110}
	list := p.probes(p.FallbackHost)
	if len(list) != 35 {
		t.Fatal(len(list))
	}
	var rank []sample
	for _, v := range list {
		x := sample{Mode: v.m, Reverse: v.rev, RTT: 42.6, Jitter: 1.3, Down: 1120.4, Up: 584.7}
		if cloudMode(v.m) {
			x.Edge = 8443
			x.Name = p.FallbackHost
			if v.rev {
				x.Name = p.IranCF
			}
		}
		rank = append(rank, x)
	}
	for _, name := range strings.Fields("tcp game ws wss http https h2c grpc reality udp udp-hop icmp bound gre ipip cf-ws cf-grpc") {
		for _, rev := range []bool{false, true} {
			want := sample{Mode: name, Reverse: rev}
			if cloudMode(name) {
				want.Edge, want.Name = 8443, "de.example.org"
				if rev {
					want.Name = "ir.example.org"
				}
			}
			if id45(rank, want) == 0 {
				t.Fatal(name, rev)
			}
		}
	}
	rank[0], rank[33] = rank[33], rank[0]
	f, e := os.CreateTemp(t.TempDir(), "layout")
	if e != nil {
		t.Fatal(e)
	}
	old, term := os.Stdout, tty
	defer func() { os.Stdout = old; tty = term; f.Close() }()
	os.Stdout = f
	tty = false
	pairCard(p)
	draw45(grouped45(rank), rank, groupOptions(rank), false)
	customerCard(rank[0])
	connectedCard(p, rank[0], []int{6001, 5050, 6036}, "active")
	field18("Host", strings.Repeat("a", 190))
	m := menuReader{input: bufio.NewScanner(strings.NewReader("\n"))}
	if m.finish18("demo.service") != nil || !m.finished {
		t.Fatal("dashboard return")
	}
	os.Stdout = old
	f.Close()
	b, e := os.ReadFile(f.Name())
	if e != nil {
		t.Fatal(e)
	}
	out := string(b)
	for _, line := range strings.Split(out, "\n") {
		if line != p.encode() && utf8.RuneCountInString(line) > 79 {
			t.Errorf("%d: %s", utf8.RuneCountInString(line), line)
		}
	}
	for _, want := range []string{"\n" + p.encode() + "\n", "TOP 3", "BEST", "Reverse CDN WSS :8443", "[36]", "[37]", "ICMP + TLS", "6001,5050,6036", "CONNECTED", " > ", "[L] Logs"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out, "â†") {
		t.Fatal("bad arrow")
	}
}

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"strings"

	"path/filepath"
	"testing"
	"time"
)

func TestSNI522(t *testing.T) {
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	if e := initKeys([]string{"--dir", keys}); e != nil {
		t.Fatal(e)
	}
	base, e := freshBase()
	if e != nil {
		t.Fatal(e)
	}
	p := pair{"127.0.0.1", "127.0.0.1", readText(filepath.Join(keys, "pin.txt")), readText(filepath.Join(keys, "token")), base, time.Now().Unix() + 160, "", false, false, false, 0, "", "", "", false, 0, "", 0, false, "", nil}
	pub := p
	pub.IP = "192.0.2.1"
	pub.GRE = ""
	if _, e := decodePair(pub.encode()); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- servePair(ctx, p, dir, p.IP) }()
	time.Sleep(130 * time.Millisecond)
	for _, rev := range []bool{false, true} {
		for _, mode := range []string{"tcp", "ws", "wss", "http", "https", "h2c", "grpc", "bound", "udp", "udp-hop", "game", "reality"} {
			names := []string{"test.example.org"}
			ticks := byte(0)
			if mode == "https" {
				names = append(names, "")
				ticks = 4
			}
			for _, name := range names {
				x, e := testSNI(p, mode, name, dir, rev, ticks)
				if e != nil || x.Reverse != rev || x.Mode != mode || ticks > 0 && (x.Down <= 0 || x.Up <= 0) {
					t.Errorf("%v %s %s: %v %v", rev, mode, name, x, e)
				}
			}
		}
	}
}

func TestSNIMenu522(t *testing.T) {
	r := record{Entry: true, Name: "revlink-v42-bridge-123456abcdef", Kind: "Iran 6001,6002", Wire: "https"}
	ports, e := replacementPorts(r)
	if e != nil || formatPorts(ports) != "6001,6002" {
		t.Fatal(e, ports)
	}
	m := menuReader{input: bufio.NewScanner(strings.NewReader("0\n0\n"))}
	if e = m.sniMenu(r, false); e != nil {
		t.Fatal(e)
	}
	if ok, e := m.confirmRoute(r, sample{Mode: "https"}); ok || e != nil {
		t.Fatal(e)
	}
	a := []sniResult{{host: "a", s: sample{RTT: 1, Down: 1, Up: 1}}, {host: "b", s: sample{RTT: 2, Down: 10, Up: 10}}}
	sortSNI(a, true)
	if a[0].host != "b" {
		t.Fatal(a)
	}
	sortSNI(a, false)
	if a[0].host != "a" {
		t.Fatal(a)
	}
	dir := t.TempDir()
	if e = initKeys([]string{"--dir", filepath.Join(dir, "k1"), "--sni", "b.example.org"}); e != nil {
		t.Fatal(e)
	}
	cfg := groupConfig{Entries: []startData{{Mode: "tcp", Args: []string{"direct-client", "--sni", "a.example.org"}}, {Mode: "https", Args: []string{"portal", "--link", ":12345"}}, {Mode: "cf-ws", Args: []string{"direct-client", "--connect", "c.example.org:8443", "--sni", "c.example.org"}}}}
	b, _ := json.Marshal(cfg)
	if e = os.WriteFile(filepath.Join(dir, "routes.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	x, e := sniMembers(dir)
	if e != nil || len(x) != 3 || x[0].Name != "a.example.org" || !x[1].Reverse || x[1].Name != "b.example.org" || x[2].Edge != 8443 {
		t.Fatal(x, e)
	}
}

func TestCustomOnly524(t *testing.T) {
	m := menuReader{input: bufio.NewScanner(strings.NewReader("2\ntest.example.org\n0\n"))}
	if e := m.sniMenu(record{Entry: true, Wire: "https"}, true); e != nil {
		t.Fatal(e)
	}
}

func TestPanelReadsSavedBalancerSNI(t *testing.T) {
	root := t.TempDir()
	r := record{Name: "test-balancer", Wire: "balance"}
	dir := filepath.Join(root, r.Name)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := groupConfig{Entries: []startData{
		{Mode: "https", Args: []string{"direct-client", "--sni", ""}},
		{Mode: "tcp", Args: []string{"direct-client", "--sni", ""}},
	}}
	if err := persist(filepath.Join(dir, "routes.json"), cfg); err != nil {
		t.Fatal(err)
	}
	if got := panelSNI(root, r); got != "No SNI" {
		t.Fatalf("before save: %q", got)
	}
	if err := saveMemberName(filepath.Join(dir, "k1"), "tcp", "example.org"); err != nil {
		t.Fatal(err)
	}
	if got := panelSNI(root, r); got != "2: example.org" {
		t.Fatalf("after save: %q", got)
	}
}

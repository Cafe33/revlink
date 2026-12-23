package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTogglePing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "flag")
	if err := os.WriteFile(file, []byte("0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"OFF", "ON"} {
		if err := togglePing(file); err != nil || pingStatus(file) != want {
			t.Fatal(err)
		}
	}
}
func TestSplit(t *testing.T) {
	p := pair{IP: "192.0.2.2", Iran: "198.51.100.1", Base: 65503, Split: true, Pin: strings.Repeat("a", 64), Token: strings.Repeat("a", 43), Until: time.Now().Unix() + 80}
	if _, e := decodePair(p.encode()); e != nil {
		t.Fatal(e)
	}
	seen := map[int]bool{p.Base: true}
	for _, v := range plan(false, "auto") {
		port := p.port(v.m, v.rev)
		if p.slot(2).port(v.m, v.rev) != port {
			t.Fatal("group port changed")
		}
		a := p.addr(v.m)
		if v.rev {
			a = p.reverseAddr(v.m)
		}
		if !strings.HasSuffix(a, ":"+strconv.Itoa(port)) {
			t.Fatal(a)
		}
		if v.m == "icmp" {
			if port != 0 || p.addr("icmp") != "192.0.2.2:0" || p.reverseAddr("icmp") != "0.0.0.0:0" {
				t.Fatal("icmp port layout", a)
			}
			continue
		}
		count := 1
		if v.m == "udp-hop" {
			count = 3
		}
		for j := port; j < port+count; j++ {
			if j > 65535 || j < 10000 || seen[j] || !p.reserved(j) {
				t.Fatal(v, j)
			}
			seen[j] = true
		}
	}
	if len(seen) != 33 {
		t.Fatal(seen)
	}
	p.Base++
	if _, e := decodePair(p.encode()); e == nil {
		t.Fatal("overflow")
	}
	p.Split = false
	if p.slot(2).port("ws", true) != p.Base+9 {
		t.Fatal("legacy")
	}
}
func TestScopedRules(t *testing.T) {
	for _, backend := range []string{"iptables", "firewalld", "nft"} {
		root := filepath.Join(t.TempDir(), "revlink-v42-portal-0123456789ab")
		if e := os.Mkdir(root, 0700); e != nil {
			t.Fatal(e)
		}
		active := false
		ops := 0
		f := firewall{root, backend, func(bin string, args ...string) (string, error) {
			s := strings.Join(args, " ")
			switch {
			case strings.Contains(s, "--query"):
				if active {
					return "yes", nil
				}
				return "no", errors.New("absent")
			case strings.Contains(s, "-C INPUT"):
				if active {
					return "", nil
				}
				return "Bad rule", errors.New("absent")
			case strings.Contains(s, "list chain"):
				if active {
					return "comment \"revlink-v42-portal-0123456789ab-udp-21014\" # handle 90", nil
				}
				return "", nil
			}
			if !strings.Contains(s, "delete rule") && (!strings.Contains(s, "198.51.100.1") || !strings.Contains(s, "21014") || !strings.Contains(s, "21016")) {
				t.Fatal(s)
			}
			ops++
			active = !active
			return "", nil
		}}
		p := pair{IP: "192.0.2.2", Iran: "198.51.100.1", Base: 21000, Split: true}
		ctx := context.WithValue(context.Background(), fwKey{}, f)
		off := permit(ctx, p, "udp-hop")
		if !active {
			t.Fatal(backend)
		}
		permit(ctx, p, "udp-hop")()
		if !active {
			t.Fatal("removed existing rule")
		}
		off()
		off()
		if active || ops != 2 {
			t.Fatal(backend, ops)
		}
	}
}
func TestLight(t *testing.T) {
	p := pair{light: true}
	if p.ticks(20) != liteTick || batchLimit(liteTick)*batchBytes(liteTick) != 131072 {
		t.Fatal("lite budget")
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	go serveSampleBody(a, "tcp")
	v, e := exchange(b, sample{}, liteTick)
	if e != nil || v.Up <= 0 || v.Down <= 0 || v.Up > 2.1 || v.Down > 2.1 {
		t.Fatal(v, e)
	}
}

package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestUnified(t *testing.T) {
	if !allowedEdge("cf-ws", "8443") || !allowedEdge("cf-grpc", "8443") || allowedEdge("cf-ws", "1234") {
		t.Fatal("port restriction")
	}
	calls := map[string]int{}
	todo := []probe{{"tcp", false}, {"wss", false}, {"grpc", false}, {"udp", true}}
	ranked, _ := rankedTwice(todo, func(x probe, old *sample) (sample, error) {
		calls[x.m]++
		v := map[string]float64{"tcp": 100, "wss": 90, "grpc": 80, "udp": 70}[x.m]
		if old != nil && x.m == "tcp" {
			v = 10
		}
		return sample{Mode: x.m, Down: v, Up: v}, nil
	}, func(int, int, string) {})
	if calls["udp"] != 1 || calls["tcp"] != 2 || calls["wss"] != 2 || calls["grpc"] != 2 || ranked[0].Mode != "wss" || ranked[3].Mode != "tcp" {
		t.Fatal(calls, ranked)
	}
	for i, r := range ranked {
		if !strings.HasPrefix(strings.TrimSpace(row45(i, r)), strconv.Itoa(i+1)) {
			t.Fatal("numbering")
		}
	}
}
func TestUnifiedCallback(t *testing.T) {
	root := t.TempDir()
	k := filepath.Join(root, "keys")
	if e := initKeys([]string{"--dir", k}); e != nil {
		t.Fatal(e)
	}
	b, e := freshBlock()
	if e != nil {
		t.Fatal(e)
	}
	p := pair{IP: "127.0.0.1", Iran: "127.0.0.2", Pin: readText(filepath.Join(k, "pin.txt")), Token: readText(filepath.Join(k, "token")), Base: b, Until: time.Now().Unix() + 60, back: true}
	ctx, stop := context.WithCancel(context.WithValue(context.Background(), bindKey{}, p.IP))
	defer stop()
	go servePair(ctx, p, root, p.IP)
	if e = p.call(selection{Mode: "pause"}); e != nil {
		t.Fatal(e)
	}
	temp := t.TempDir()
	if e = initKeys([]string{"--dir", filepath.Join(temp, "keys")}); e != nil {
		t.Fatal(e)
	}
	if s, e := p.reverseTest(ctx, "game", "", temp, 1); e != nil || s.Down <= 0 {
		t.Fatal(s, e)
	}
}
func TestBalance(t *testing.T) {
	root := t.TempDir()
	k := filepath.Join(root, "keys")
	if e := initKeys([]string{"--dir", k}); e != nil {
		t.Fatal(e)
	}
	b, e := freshBlock()
	if e != nil {
		t.Fatal(e)
	}
	p := pair{IP: "127.0.0.1", Iran: "127.0.0.2", Pin: readText(filepath.Join(k, "pin.txt")), Token: readText(filepath.Join(k, "token")), Base: b, Until: time.Now().Unix() + 60}
	var port int
	for range 32 {
		l, err := net.Listen("tcp4", "0.0.0.0:0")
		if err != nil {
			t.Fatal(err)
		}
		candidate := l.Addr().(*net.TCPAddr).Port
		l.Close()
		if !p.reserved(candidate) {
			port = candidate
			break
		}
	}
	if port == 0 {
		t.Fatal("no free non-reserved test port")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := groupConfig{Ports: []int{port}}
	var ss []selection
	for i := range 2 {
		keys := filepath.Join(root, fmt.Sprintf("k%d", i))
		if e = initKeys([]string{"--dir", keys}); e != nil {
			t.Fatal(e)
		}
		os.WriteFile(filepath.Join(keys, "pin.txt"), []byte(p.Pin), 0600)
		ss = append(ss, selection{Mode: "tcp", Session: readText(filepath.Join(keys, "token")), Ports: []int{port}})
		g.Entries = append(g.Entries, startData{Mode: "tcp", Args: []string{"direct-client", "--dir", keys, "--connect", p.slot(i).addr("tcp"), "--ports", strconv.Itoa(port), "--warm", "0", "--control", "internal"}})
	}
	if e = persist(filepath.Join(root, "routes.json"), g); e != nil {
		t.Fatal(e)
	}
	group := selection{Mode: "balance", Group: ss, Ports: g.Ports, Peer: "127.0.0.2"}
	runs, e := p.launch(ctx, group, root, p.IP)
	if e != nil {
		t.Fatal(e)
	}
	runs.close()
	second, e := p.slot(1).launch(ctx, ss[1], root, p.IP)
	if e != nil {
		t.Fatal(e)
	}
	defer second.close()
	go groupEntry(ctx, root)
	time.Sleep(350 * time.Millisecond)
	if _, e = socketMeasure(filepath.Join(root, "speed.sock"), "tcp", 1); e != nil {
		t.Fatal(e)
	}
	a, b2 := net.Pipe()
	defer a.Close()
	defer b2.Close()
	req := &attempt45{Conn: a, signal: make(chan bool, 1)}
	req.Close()
	if claim(req) {
		t.Fatal("late claim")
	}
	go func() { b2.Write([]byte("x")) }()
	a.SetDeadline(time.Now().Add(time.Second))
	if _, e = io.ReadFull(a, make([]byte, 1)); e != nil {
		t.Fatal(e)
	}
}

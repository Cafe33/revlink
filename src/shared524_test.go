package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkerWidth524(t *testing.T) {
	for _, x := range [][3]int{{2, 12, 1}, {2, 1, 2}, {8, 4, 4}, {1, 12, 1}, {4, 2, 4}} {
		if workerWidth(x[0], x[1]) != x[2] {
			t.Fatal(x)
		}
	}
}
func TestSaturation524(t *testing.T) {
	a, b, c := &lane{}, &lane{}, &lane{}
	ls := []*lane{a, b, c}
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	att := &attempt45{Conn: left}
	saturated(att, context.WithValue(context.Background(), dispatchKey{}, a))
	if !att.backend.Load() || a.retry.Load() != 0 {
		t.Fatal("busy treated as broken")
	}
	orderLoaded(ls, time.Now().UnixNano())
	if ls[0] != b || ls[1] != c || ls[2] != a {
		t.Fatal("wrong priority")
	}
	a.capacityUntil.Store(0)
	b.pending.Store(64)
	ls = []*lane{a, b, c}
	orderLoaded(ls, time.Now().UnixNano())
	if ls[0] != a || ls[1] != c || ls[2] != b {
		t.Fatal("pending lane preferred")
	}
}

func TestSharedOrigin524(t *testing.T) {
	cf := selection{Mode: "cf-grpc", Edge: 443}
	old := selection{Group: []selection{{Mode: "https"}, cf}}
	next := selection{Ports: []int{6004}, Group: []selection{{Mode: "https"}, {Mode: "gre"}, cf}}
	if !sharedOrigin(old, next) {
		t.Fatal("missing CF handoff")
	}
	next.Group[2].Reverse = true
	if sharedOrigin(old, next) {
		t.Fatal("reverse is not a local listener")
	}
	next.Group[2].Reverse = false
	next.Ports = nil
	if sharedOrigin(old, next) {
		t.Fatal("probe must not stop production")
	}
}

func TestSingleMember524(t *testing.T) {
	root, err := os.MkdirTemp(".", "rt")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	dir := filepath.Join(root, "k0")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := groupConfig{Ports: []int{6004}, Entries: []startData{
		{Mode: "https", Args: []string{"direct-client", "--sni", ""}},
		{Mode: "gre", Args: []string{"direct-client", "--sni", ""}},
		{Mode: "cf-grpc", Args: []string{"direct-client", "--connect", "example.org:443", "--sni", "example.org"}},
	}}
	file := filepath.Join(root, "routes.json")
	if e := persist(file, cfg); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ch := make(chan string, 1)
	go serveMemberName(ctx, dir, "https", func(n string) (func(), error) { return func() { ch <- n }, nil })
	for i := 0; i < 100; i++ {
		if _, e := os.Stat(filepath.Join(dir, "name.sock")); e == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if e := requestMemberName(dir, "https", "www.aparat.com"); e != nil {
		t.Fatal(e)
	}
	select {
	case n := <-ch:
		if n != "www.aparat.com" {
			t.Fatal(n)
		}
	default:
		t.Fatal("not applied")
	}
	var got groupConfig
	if e := json.Unmarshal([]byte(readText(file)), &got); e != nil {
		t.Fatal(e)
	}
	cfg.Entries[0].Args[2] = "www.aparat.com"
	a, _ := json.Marshal(cfg)
	b, _ := json.Marshal(got)
	if string(a) != string(b) {
		t.Fatal(string(b))
	}
}

func TestSavedDirectMemberSelection(t *testing.T) {
	root := t.TempDir()
	group := groupConfig{Entries: []startData{
		{Mode: "https", Args: []string{"direct-client", "--connect", "127.0.0.1:10001"}},
		{Mode: "https", Args: []string{"direct-client", "--connect", "127.0.0.1:10002"}},
		{Mode: "https", Args: []string{"portal", "--link", "127.0.0.1:10003"}},
	}}
	if err := persist(filepath.Join(root, "routes.json"), group); err != nil {
		t.Fatal(err)
	}
	member, err := savedDirectMember(root, 1, "https")
	if err != nil || memberFlag(member, "--connect") != "127.0.0.1:10002" {
		t.Fatalf("member=%v err=%v", member, err)
	}
	if _, err = savedDirectMember(root, 2, "https"); err == nil {
		t.Fatal("reverse entry accepted")
	}
}

package main

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"
	"time"
)

func TestLocalThroughput(t *testing.T) {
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
	go func() { done <- servePair(context.WithValue(ctx, trialKey{}, true), p, dir, p.IP) }()
	time.Sleep(130 * time.Millisecond)
	wrong := p
	wrong.Token = "bad"
	if wrong.call(selection{Mode: "pause"}) == nil {
		t.Fatal("bad key accepted")
	}
	if e := p.call(selection{Mode: "tcp", Ports: []int{6009}}); e == nil || e.Error() != "benchmark only" {
		t.Fatal(e)
	}
	key, _ := base64.RawURLEncoding.DecodeString(p.Token)
	for _, m := range []string{"udp", "udp-hop", "tcp"} {
		if e := p.call(selection{Mode: m}); e != nil {
			t.Fatal(m, e)
		}
		r, e := measure(ctx, m, p.addr(m), "test.example.org", p.Pin, key, 10)
		if e != nil || r.score() <= 0 {
			t.Fatal(m, e, r)
		}
		t.Logf("local %s %.1f %.1f", m, r.Down, r.Up)
	}
	r, e := measure(ctx, "tcp", p.addr("tcp"), "test.example.org", p.Pin, key, 60)
	if e != nil || r.score() <= 0 {
		t.Fatal("sustained", e, r)
	}
	if e := p.call(selection{Mode: "pause"}); e != nil {
		t.Fatal(e)
	}
	cancel()
	<-done
}
func TestLocalWebPerformance(t *testing.T) {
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
	wrong := p
	wrong.Token = "bad"
	if wrong.call(selection{Mode: "pause"}) == nil {
		t.Fatal("bad key accepted")
	}
	key, _ := base64.RawURLEncoding.DecodeString(p.Token)
	for _, m := range []string{"http", "ws", "wss", "https", "h2c", "grpc"} {
		if e := p.call(selection{Mode: m}); e != nil {
			t.Fatal(m, e)
		}
		r, e := measure(ctx, m, p.addr(m), "test.example.org", p.Pin, key, 10)
		if e != nil || r.score() <= 0 {
			t.Fatal(m, e, r)
		}
		t.Logf("local %s %.1f %.1f", m, r.Down, r.Up)
	}
	if e := p.call(selection{Mode: "pause"}); e != nil {
		t.Fatal(e)
	}
	cancel()
	<-done
}
func TestH2Capacity521(t *testing.T) {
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
	wrong := p
	wrong.Token = "bad"
	if wrong.call(selection{Mode: "pause"}) == nil {
		t.Fatal("bad key accepted")
	}
	key, _ := base64.RawURLEncoding.DecodeString(p.Token)
	for _, name := range []string{"", "bench.example.org"} {
		if e := p.call(selection{Mode: "https", SNI: name}); e != nil {
			t.Fatal(e)
		}
		r, e := measure(ctx, "https", p.addr("https"), name, p.Pin, key, 71)
		if e != nil || r.score() <= 0 {
			t.Fatal(e)
		}
		t.Log(r.detail(name))
	}
	p.call(selection{Mode: "pause"})
	cancel()
	<-done
}
func TestReverseCapacity521(t *testing.T) {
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
	wrong := p
	wrong.Token = "bad"
	if wrong.call(selection{Mode: "pause"}) == nil {
		t.Fatal("bad key accepted")
	}
	r, e := p.reverseTest(ctx, "tcp", "", dir, 71)
	if e != nil || r.score() <= 0 {
		t.Fatal(e)
	}
	t.Log(r.detail("loopback"))
	p.call(selection{Mode: "pause"})
	cancel()
	<-done
}

func TestSSH22Capacity(t *testing.T) {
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
	wrong := p
	wrong.Token = "bad"
	if wrong.call(selection{Mode: "pause"}) == nil {
		t.Fatal("bad key accepted")
	}
	key, _ := base64.RawURLEncoding.DecodeString(p.Token)
	for _, name := range []string{""} {
		if e := p.call(selection{Mode: "ssh22", SNI: name}); e != nil {
			t.Fatal(e)
		}
		r, e := measure(ctx, "ssh22", p.addr("ssh22"), name, p.Pin, key, 71)
		if e != nil || r.score() <= 0 {
			t.Fatal(e)
		}
		t.Log(r.detail(name))
	}
	p.call(selection{Mode: "pause"})
	cancel()
	<-done
}

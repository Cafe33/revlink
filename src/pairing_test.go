package main

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestPairing(t *testing.T) {
	dir := t.TempDir()
	keys := filepath.Join(dir, "keys")
	if e := initKeys([]string{"--dir", keys}); e != nil {
		t.Fatal(e)
	}
	base, e := freshSplit()
	if e != nil {
		t.Fatal(e)
	}
	p := pair{"127.0.0.1", "127.0.0.1", readText(filepath.Join(keys, "pin.txt")), readText(filepath.Join(keys, "token")), base, time.Now().Unix() + 160, "", false, false, false, 0, "", "", "", false, 0, "", 0, false, "", nil}
	p.Split = true
	pub := p
	pub.Iran = "198.51.100.1"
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
	for _, m := range append(append([]string{}, modes...), "bound") {
		if m == "icmp" {
			if err := icmpLoopbackReady(); err != nil {
				t.Log("skip icmp:", err)
				continue
			}
		}
		if e := p.call(selection{Mode: m, SNI: "test.example.org"}); e != nil {
			t.Fatal(m, e)
		}
		r, e := measure(ctx, m, p.addr(m), "test.example.org", p.Pin, key, 1)
		if e != nil || r.score() <= 0 {
			t.Fatal(m, e, r)
		}
		t.Log(m, "ok")
	}
	if e := p.call(selection{Mode: "pause"}); e != nil {
		t.Fatal(e)
	}
	stage, err := os.MkdirTemp(".", "pair-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(stage)
	if e = initKeys([]string{"--dir", filepath.Join(stage, "keys"), "--sni", "test.example.org"}); e != nil {
		t.Fatal(e)
	}
	for _, mode := range append(append([]string{}, modes...), "bound") {
		if mode == "icmp" {
			if err := icmpLoopbackReady(); err != nil {
				t.Log("skip reverse icmp:", err)
				continue
			}
		}
		r, e := p.reverseTest(ctx, mode, "test.example.org", stage, 1)
		if e != nil || !r.Reverse || r.score() <= 0 {
			t.Fatal("reverse", mode, e, r)
		}
		t.Log("reverse", mode, "ok")
	}
	if e = p.call(selection{Mode: "pause"}); e != nil {
		t.Fatal(e)
	}
	backend, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer backend.Close()
	go func() {
		c, e := backend.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	port := backend.Addr().(*net.TCPAddr).Port
	final := make([]byte, 32)
	final[0] = 33
	if e := p.call(selection{Mode: "bound", Ports: []int{port}, Session: base64.RawURLEncoding.EncodeToString(final)}); e != nil {
		t.Fatal(e)
	}
	time.Sleep(50 * time.Millisecond)
	if p.call(selection{Mode: "pause"}) == nil {
		t.Fatal("code replay accepted")
	}
	if _, e := measure(ctx, "bound", p.addr("bound"), "", p.Pin, key, 0); e == nil {
		t.Fatal("old data key accepted")
	}
	if _, e := measure(ctx, "bound", p.addr("bound"), "test.example.org", p.Pin, final, 0); e != nil {
		t.Fatal(e)
	}
	ck := t.TempDir()
	os.WriteFile(filepath.Join(ck, "pin.txt"), []byte(p.Pin), 0600)
	os.WriteFile(filepath.Join(ck, "token"), []byte(base64.RawURLEncoding.EncodeToString(final)), 0600)
	go dialDirect(ctx, []string{"--bind", "127.0.0.2", "--dir", ck, "--paired", "--connect", p.addr("bound"), "--transport", "bound", "--sni", "test.example.org", "--ports", strconv.Itoa(port)})
	time.Sleep(300 * time.Millisecond)
	c, e := net.DialTimeout("tcp4", "127.0.0.2:"+strconv.Itoa(port), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte("ready"))
	b := make([]byte, 5)
	if _, e = io.ReadFull(c, b); e != nil || string(b) != "ready" {
		t.Fatal(e, string(b))
	}
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown")
	}
}

func TestReverseCommit(t *testing.T) {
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
	backend, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer backend.Close()
	go func() {
		c, e := backend.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	port := backend.Addr().(*net.TCPAddr).Port

	iran := filepath.Join(dir, "iran")
	if e = initKeys([]string{"--dir", iran}); e != nil {
		t.Fatal(e)
	}
	go func() {
		if e := portal(ctx, []string{"--dir", iran, "--link", p.addr("tcp"), "--bind", "127.0.0.2", "--ports", strconv.Itoa(port), "--transport", "tcp"}); e != nil {
			t.Log(e)
		}
	}()
	time.Sleep(150 * time.Millisecond)
	if e = p.call(selection{Mode: "tcp", Reverse: true, Ports: []int{port}, Pin: readText(filepath.Join(iran, "pin.txt")), Session: readText(filepath.Join(iran, "token"))}); e != nil {
		t.Fatal(e)
	}
	time.Sleep(300 * time.Millisecond)
	c, e := net.DialTimeout("tcp4", "127.0.0.2:"+strconv.Itoa(port), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte("ready"))
	b := make([]byte, 5)
	if _, e = io.ReadFull(c, b); e != nil || string(b) != "ready" {
		t.Fatal(e, string(b))
	}
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown")
	}
}

func TestRealityDirectCommit(t *testing.T) {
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
	backend, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer backend.Close()
	go func() {
		c, e := backend.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	port := backend.Addr().(*net.TCPAddr).Port
	final := make([]byte, 32)
	final[0] = 33
	if e := p.call(selection{Mode: "reality", SNI: "test.example.org", Ports: []int{port}, Session: base64.RawURLEncoding.EncodeToString(final)}); e != nil {
		t.Fatal(e)
	}
	time.Sleep(50 * time.Millisecond)
	if p.call(selection{Mode: "pause"}) == nil {
		t.Fatal("code replay accepted")
	}
	if _, e := measure(ctx, "reality", p.addr("reality"), "test.example.org", p.Pin, key, 0); e == nil {
		t.Fatal("old data key accepted")
	}
	if _, e := measure(ctx, "reality", p.addr("reality"), "wrong.example.org", p.Pin, final, 0); e == nil {
		t.Fatal("mismatched name accepted")
	}
	if _, e := measure(ctx, "reality", p.addr("reality"), "test.example.org", p.Pin, final, 0); e != nil {
		t.Fatal(e)
	}
	ck := t.TempDir()
	os.WriteFile(filepath.Join(ck, "pin.txt"), []byte(p.Pin), 0600)
	os.WriteFile(filepath.Join(ck, "token"), []byte(base64.RawURLEncoding.EncodeToString(final)), 0600)
	go dialDirect(ctx, []string{"--bind", "127.0.0.2", "--dir", ck, "--paired", "--connect", p.addr("reality"), "--transport", "reality", "--sni", "test.example.org", "--ports", strconv.Itoa(port)})
	time.Sleep(300 * time.Millisecond)
	c, e := net.DialTimeout("tcp4", "127.0.0.2:"+strconv.Itoa(port), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte("ready"))
	b := make([]byte, 5)
	if _, e = io.ReadFull(c, b); e != nil || string(b) != "ready" {
		t.Fatal(e, string(b))
	}
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown")
	}
}

func TestRealityReverseCommit(t *testing.T) {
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
	backend, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer backend.Close()
	go func() {
		c, e := backend.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	port := backend.Addr().(*net.TCPAddr).Port

	iran := filepath.Join(dir, "iran")
	if e = initKeys([]string{"--dir", iran}); e != nil {
		t.Fatal(e)
	}
	go func() {
		if e := portal(ctx, []string{"--dir", iran, "--reality-sni", "test.example.org", "--link", p.addr("reality"), "--bind", "127.0.0.2", "--ports", strconv.Itoa(port), "--transport", "reality"}); e != nil {
			t.Log(e)
		}
	}()
	time.Sleep(150 * time.Millisecond)
	if e = p.call(selection{Mode: "reality", SNI: "test.example.org", Reverse: true, Ports: []int{port}, Pin: readText(filepath.Join(iran, "pin.txt")), Session: readText(filepath.Join(iran, "token"))}); e != nil {
		t.Fatal(e)
	}
	time.Sleep(300 * time.Millisecond)
	c, e := net.DialTimeout("tcp4", "127.0.0.2:"+strconv.Itoa(port), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte("ready"))
	b := make([]byte, 5)
	if _, e = io.ReadFull(c, b); e != nil || string(b) != "ready" {
		t.Fatal(e, string(b))
	}
	cancel()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("shutdown")
	}
}

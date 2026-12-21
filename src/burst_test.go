package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestAdaptive453(t *testing.T) {
	s := poolFor(8, true)
	for range 100 {
		s.adjust(0, 200, 40)
	}
	if s.goal != 48 {
		t.Fatal(s)
	}
	for range 500 {
		s.adjust(48, 0, 0)
	}
	if s.goal != 8 {
		t.Fatal(s)
	}
}
func TestBurst453(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	k := filepath.Join(root, "keys")
	if e := initKeys([]string{"--dir", k}); e != nil {
		t.Fatal(e)
	}
	b, e := freshSplit()
	if e != nil {
		t.Fatal(e)
	}
	addr := func(n int) string { return "127.0.0.1:" + strconv.Itoa(n) }
	target, e := net.Listen("tcp4", addr(0))
	if e != nil {
		t.Fatal(e)
	}
	defer target.Close()
	dest := target.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, e := target.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	p := pair{IP: "127.0.0.1", Base: b, Pin: readText(filepath.Join(k, "pin.txt")), Token: readText(filepath.Join(k, "token")), Until: time.Now().Unix() + 160}
	input := b + 5
	g := groupConfig{Ports: []int{input}}
	for i := 2; i <= 3; i++ {
		bad, e := net.Listen("tcp4", addr(b+i))
		if e != nil {
			t.Fatal(e)
		}
		defer bad.Close()
		go func() {
			for {
				c, e := bad.Accept()
				if e != nil {
					return
				}
				c.Close()
			}
		}()
		g.Entries = append(g.Entries, startData{Mode: "tcp", Args: []string{"direct-client", "--dir", k, "--connect", addr(b + i), "--ports", strconv.Itoa(input), "--warm", "0", "--control", "internal"}})
	}
	g.Entries = append(g.Entries, startData{Mode: "tcp", Args: []string{"portal", "--link", addr(p.port("tcp", true)), "--ports", fmt.Sprintf("%d:%d", input, dest), "--dir", k, "--control", "internal"}})
	if e := persist(filepath.Join(root, "routes.json"), g); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- groupEntry(ctx, root) }()
	select {
	case e := <-done:
		t.Fatal(e)
	case <-time.After(200 * time.Millisecond):
	}
	l, e := p.runReverse(ctx, selection{Mode: "tcp", Reverse: true, Pin: p.Pin, Peer: "127.0.0.1", Session: p.Token, Ports: []int{dest}}, root, "127.0.0.1")
	if e != nil {
		t.Fatal(e)
	}
	defer l.close()
	const total = 256
	release := make(chan struct{})
	wave := make(chan struct{})
	check := make(chan error, total)
	defer close(release)
	results := make(chan error, total)
	start := time.Now()
	for i := range total {
		if i%8 == 0 {
			time.Sleep(5 * time.Millisecond)
		}
		go func() {
			c, e := net.DialTimeout("tcp4", addr(input), 3*time.Second)
			if e != nil {
				results <- e
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(12 * time.Second))
			data := bytes.Repeat([]byte{byte(i)}, 8192)
			got := make([]byte, len(data))
			if _, e = c.Write(data); e == nil {
				_, e = io.ReadFull(c, got)
			}
			if e == nil && !bytes.Equal(data, got) {
				e = fmt.Errorf("wrong stream")
			}
			results <- e
			<-wave
			if e == nil {
				clear(got)
				if _, e = c.Write(data); e == nil {
					_, e = io.ReadFull(c, got)
				}
				if e == nil && !bytes.Equal(data, got) {
					e = fmt.Errorf("second wave mismatch")
				}
			}
			check <- e
			<-release
		}()
	}
	failures := 0
	for range total {
		if e := <-results; e != nil {
			failures++
			if failures == 1 {
				t.Error(e)
			}
		}
	}
	close(wave)
	for range total {
		if e := <-check; e != nil {
			t.Error(e)
			break
		}
	}
	t.Logf("verified %d/%d in %v", total-failures, total, time.Since(start))
}
